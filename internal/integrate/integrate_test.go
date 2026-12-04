package integrate

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"apman.naz.ovh/internal/store"
)

const embedded = "zsync|https://example.com/foo.zsync"

func fixture(t *testing.T, version string) string {
	t.Helper()
	for _, tool := range []string{"objcopy", "mksquashfs", "/usr/bin/true"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	dir := t.TempDir()
	appdir := filepath.Join(dir, "appdir")
	if err := os.Mkdir(appdir, 0755); err != nil {
		t.Fatal(err)
	}
	desktop := "[Desktop Entry]\nType=Application\nName=Foo App\nExec=foo %U\nIcon=foo\nX-AppImage-Version=" + version + "\nDBusActivatable=true\n[Desktop Action new]\nExec=foo --new\n"
	for name, data := range map[string][]byte{"foo.desktop": []byte(desktop), "foo.png": []byte("\x89PNG\r\n\x1a\nrest")} {
		if err := os.WriteFile(filepath.Join(appdir, name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	upd := filepath.Join(dir, "upd")
	if err := os.WriteFile(upd, append([]byte(embedded), make([]byte, 100)...), 0600); err != nil {
		t.Fatal(err)
	}
	rt := filepath.Join(dir, "rt")
	cmd := exec.Command("objcopy", "--add-section", ".upd_info="+upd, "--set-section-flags", ".upd_info=noload,readonly", "/usr/bin/true", rt)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("objcopy: %v: %s", err, b)
	}
	data, err := os.ReadFile(rt)
	if err != nil {
		t.Fatal(err)
	}
	copy(data[8:11], "AI\x02")
	if err = os.WriteFile(rt, data, 0600); err != nil {
		t.Fatal(err)
	}
	sq := filepath.Join(dir, "fs.sqfs")
	cmd = exec.Command("mksquashfs", appdir, sq, "-noappend", "-quiet", "-all-root", "-comp", "gzip", "-processors", "1")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mksquashfs: %v: %s", err, b)
	}
	payload, err := os.ReadFile(sq)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "Foo.AppImage")
	if err = os.WriteFile(out, append(data, payload...), 0600); err != nil {
		t.Fatal(err)
	}
	return out
}
func manager(t *testing.T) (*Manager, *int) {
	t.Helper()
	d := t.TempDir()
	p := store.Paths{AppsDir: filepath.Join(d, "apps"), DataDir: d, IconsDir: filepath.Join(d, "icons"), DesktopDir: filepath.Join(d, "desktop"), DBFile: filepath.Join(d, "apps.json"), ConfigFile: filepath.Join(d, "config.json"), CacheDir: filepath.Join(d, "cache")}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	n := 0
	return &Manager{Paths: p, DB: &store.DB{Path: p.DBFile}, Now: func() time.Time { return time.Unix(123, 0) }, RefreshMenu: func(string) { n++ }}, &n
}
func TestInstall(t *testing.T) {
	m, n := manager(t)
	src := fixture(t, "1.2.3")
	a, err := m.Install(src, InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "foo-app" || a.Path != filepath.Join(m.Paths.AppsDir, "foo-app.AppImage") {
		t.Fatal(a)
	}
	st, err := os.Stat(a.Path)
	if err != nil || st.Mode().Perm() != 0755 {
		t.Fatalf("stat %v %v", st, err)
	}
	if _, err = os.Stat(src); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(a.IconFile); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(a.DesktopFile)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"Exec=" + a.Path + " %U", "Exec=" + a.Path + " --new", "TryExec=" + a.Path, "Icon=" + a.IconFile, "X-Apman-ID=foo-app"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in %s", want, s)
		}
	}
	if strings.Contains(s, "DBusActivatable") {
		t.Fatal(s)
	}
	db, err := store.Load(m.Paths.DBFile)
	if err != nil || len(db.List()) != 1 || *n != 1 {
		t.Fatalf("db=%v err=%v refresh=%d", db, err, *n)
	}
	_, err = m.Install(fixture(t, "1.2.3"), InstallOptions{})
	var already *AlreadyInstalledError
	if !errors.As(err, &already) || already.ID != "foo-app" {
		t.Fatal(err)
	}
}

func TestInstallWithStaleTemps(t *testing.T) {
	m, _ := manager(t)
	for _, path := range []string{
		filepath.Join(m.Paths.AppsDir, "foo-app.AppImage.tmp"),
		filepath.Join(m.Paths.IconsDir, "foo-app.png.tmp"),
		filepath.Join(m.Paths.DesktopDir, "apman-foo-app.desktop.tmp"),
	} {
		if err := os.WriteFile(path, []byte("stale"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Install(fixture(t, "1.2.3"), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
}
func TestMoveAndRemove(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run(map[bool]string{false: "delete", true: "keep"}[keep], func(t *testing.T) {
			m, n := manager(t)
			src := fixture(t, "1.2.3")
			a, err := m.Install(src, InstallOptions{Move: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = os.Stat(src); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err = m.Remove(a.ID, keep); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{a.IconFile, a.DesktopFile} {
				if _, err = os.Stat(p); !os.IsNotExist(err) {
					t.Fatal(p, err)
				}
			}
			_, err = os.Stat(a.Path)
			if keep && err != nil || !keep && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if len(m.DB.List()) != 0 || *n != 2 {
				t.Fatal(m.DB.List(), *n)
			}
		})
	}
}
func TestUnsupportedAndInvalid(t *testing.T) {
	m, _ := manager(t)
	p := fixture(t, "1.2.3")
	rt, err := os.ReadFile(filepath.Join(filepath.Dir(p), "rt"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(p, append(rt, []byte("DWARFS")...), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := m.Install(p, InstallOptions{})
	if err != nil || a.Name != "Foo" || a.IconFile != "" {
		t.Fatal(a, err)
	}
	b, err := os.ReadFile(a.DesktopFile)
	if err != nil || !strings.Contains(string(b), "Name=Foo") {
		t.Fatal(string(b), err)
	}
	m, _ = manager(t)
	bad := filepath.Join(t.TempDir(), "bad")
	if err = os.WriteFile(bad, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Install(bad, InstallOptions{}); err == nil {
		t.Fatal("expected error")
	}
	for _, d := range []string{m.Paths.AppsDir, m.Paths.IconsDir, m.Paths.DesktopDir} {
		entries, err := os.ReadDir(d)
		if err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
}
func TestReplaceAndUpdate(t *testing.T) {
	m, _ := manager(t)
	m.Config.KeepOldVersions = true
	a, err := m.Install(fixture(t, "1.2.3"), InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(a.Path)
	if err != nil {
		t.Fatal(err)
	}
	next := fixture(t, "1.3.0")
	a, err = m.Replace(a.ID, next)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(a.Path + ".old")
	if err != nil || !bytes.Equal(b, old) {
		t.Fatal(err)
	}
	b, err = os.ReadFile(a.Path)
	if err != nil || bytes.Equal(b, old) || a.Version != "1.3.0" {
		t.Fatal(a, err)
	}
	if _, err = os.Stat(next); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	b, err = os.ReadFile(a.DesktopFile)
	if err != nil || !strings.Contains(string(b), "X-AppImage-Version=1.3.0") {
		t.Fatal(err)
	}
	if err = m.SetMarker(a.ID, "marker"); err != nil {
		t.Fatal(err)
	}
	a, err = m.SetUpdateInfo(a.ID, "custom")
	if err != nil || a.UpdateInfo != "custom" || !a.UpdateInfoUser || a.UpdateMarker != "" {
		t.Fatal(a, err)
	}
	a, err = m.SetUpdateInfo(a.ID, "")
	if err != nil || a.UpdateInfo != embedded || a.UpdateInfoUser {
		t.Fatal(a, err)
	}
}
func TestUnknown(t *testing.T) {
	m, _ := manager(t)
	_, e1 := m.Replace("missing", "")
	_, e2 := m.SetUpdateInfo("missing", "")
	for _, err := range []error{m.Remove("missing", false), e1, e2, m.SetMarker("missing", "")} {
		if !errors.Is(err, ErrNotInstalled) {
			t.Fatal(err)
		}
	}
}
