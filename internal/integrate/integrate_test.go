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
	p := store.Paths{AppsDir: filepath.Join(d, "apps"), DataDir: d, IconsDir: filepath.Join(d, "icons"), BinDir: filepath.Join(d, "bin"), DesktopDir: filepath.Join(d, "desktop"), DBFile: filepath.Join(d, "apps.json"), ConfigFile: filepath.Join(d, "config.json"), CacheDir: filepath.Join(d, "cache")}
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

func TestFileHandlerRegistration(t *testing.T) {
	m, refreshes := manager(t)
	var mimeID string
	var mimeTypes []string
	m.SetMimeDefault = func(desktopID string, types []string) {
		mimeID = desktopID
		mimeTypes = types
	}

	if m.IsFileHandlerRegistered() {
		t.Fatal("expected IsFileHandlerRegistered to be false initially")
	}

	if err := m.RegisterFileHandler("/usr/local/bin/apman"); err != nil {
		t.Fatal(err)
	}
	if !m.IsFileHandlerRegistered() {
		t.Fatal("expected IsFileHandlerRegistered to be true after registration")
	}
	if *refreshes != 1 {
		t.Fatalf("expected 1 RefreshMenu call, got %d", *refreshes)
	}
	if mimeID != ApmanDesktopFilename || len(mimeTypes) != len(AppImageMIMETypes) {
		t.Fatalf("unexpected SetMimeDefault call: id=%q types=%v", mimeID, mimeTypes)
	}

	b, err := os.ReadFile(m.HandlerDesktopPath())
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		"Exec=/usr/local/bin/apman %U",
		"Icon=" + m.HandlerIconPath(),
		"MimeType=application/vnd.appimage;application/x-iso9660-appimage;application/x-appimage;",
		"X-Apman-Handler=true",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
	if _, err := os.Stat(m.HandlerIconPath()); err != nil {
		t.Fatalf("expected apman icon at %s: %v", m.HandlerIconPath(), err)
	}

	// Re-register with a path containing spaces to ensure proper quoting.
	if err := m.RegisterFileHandler("/opt/my apps/apman"); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(m.HandlerDesktopPath())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `Exec="/opt/my apps/apman" %U`) {
		t.Fatalf("expected quoted Exec path, got:\n%s", string(b))
	}

	if err := m.UnregisterFileHandler(); err != nil {
		t.Fatal(err)
	}
	if m.IsFileHandlerRegistered() {
		t.Fatal("expected IsFileHandlerRegistered to be false after unregister")
	}
	if _, err := os.Stat(m.HandlerDesktopPath()); !os.IsNotExist(err) {
		t.Fatalf("expected handler desktop file to be removed, err=%v", err)
	}
	if _, err := os.Stat(m.HandlerIconPath()); !os.IsNotExist(err) {
		t.Fatalf("expected handler icon to be removed, err=%v", err)
	}
}

func TestBinLinkLifecycle(t *testing.T) {
	if got := SuggestBinName("Foo App", []byte("[Desktop Entry]\nExec=/usr/bin/foo-cli %U\n")); got != "foo-cli" {
		t.Fatalf("SuggestBinName Exec = %q, want foo-cli", got)
	}
	if got := SuggestBinName("Quiet App", []byte("[Desktop Entry]\nExec=env FOO=1 bar\n")); got != "quiet-app" {
		t.Fatalf("SuggestBinName fallback = %q, want quiet-app", got)
	}
	for _, bad := range []string{"", " ", ".", "..", "a/b", "a b", "bad$cmd"} {
		if _, err := ValidateBinName(bad); err == nil {
			t.Fatalf("expected ValidateBinName(%q) to fail", bad)
		}
	}

	m, _ := manager(t)
	src := fixture(t, "1.0")
	a, err := m.Install(src, InstallOptions{BinName: "foo-cli"})
	if err != nil {
		t.Fatal(err)
	}
	wantLink := filepath.Join(m.Paths.BinDir, "foo-cli")
	if a.BinLink != wantLink {
		t.Fatalf("BinLink=%q want %q", a.BinLink, wantLink)
	}
	if target, err := os.Readlink(wantLink); err != nil || target != a.Path {
		t.Fatalf("Readlink=%q err=%v want %q", target, err, a.Path)
	}

	// Colliding with an existing regular file must fail and keep the existing file intact.
	taken := filepath.Join(m.Paths.BinDir, "taken")
	if err := os.WriteFile(taken, []byte("keep-me"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetBinLink(a.ID, "taken"); err == nil {
		t.Fatal("expected collision error for taken")
	}
	if b, err := os.ReadFile(taken); err != nil || string(b) != "keep-me" {
		t.Fatalf("conflicting file was modified: %q err=%v", b, err)
	}

	// Rename removes the old symlink and creates the new one.
	a, err = m.SetBinLink(a.ID, "foo2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(wantLink); !os.IsNotExist(err) {
		t.Fatalf("expected old symlink removed, err=%v", err)
	}
	newLink := filepath.Join(m.Paths.BinDir, "foo2")
	if target, err := os.Readlink(newLink); err != nil || target != a.Path {
		t.Fatalf("renamed symlink Readlink=%q err=%v", target, err)
	}

	// Replace keeps the symlink valid because AppImage is updated in-place.
	if a, err = m.Replace(a.ID, fixture(t, "2.0")); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(newLink); err != nil || target != a.Path {
		t.Fatalf("symlink broken after Replace: %q %v", target, err)
	}

	// Remove link explicitly clears BinLink and removes symlink.
	if a, err = m.SetBinLink(a.ID, ""); err != nil || a.BinLink != "" {
		t.Fatalf("SetBinLink clear failed: %+v err=%v", a, err)
	}
	if _, err := os.Lstat(newLink); !os.IsNotExist(err) {
		t.Fatalf("expected symlink removed on clear, err=%v", err)
	}

	// Re-link then Remove deletes owned symlink cleanly.
	if a, err = m.SetBinLink(a.ID, "foo3"); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(a.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(a.BinLink); !os.IsNotExist(err) {
		t.Fatalf("expected symlink deleted on Remove, err=%v", err)
	}

	// If BinLink was replaced by a user's regular file, Remove must NOT delete it.
	a2, err := m.Install(fixture(t, "1.0"), InstallOptions{BinName: "keep-nonlink"})
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(a2.BinLink)
	if err := os.WriteFile(a2.BinLink, []byte("custom"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(a2.ID, false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(a2.BinLink); err != nil || string(b) != "custom" {
		t.Fatalf("non-owned file should not be removed: %q err=%v", b, err)
	}
}

func TestReplaceWithOptions(t *testing.T) {
	m, _ := manager(t)
	a, err := m.Install(fixture(t, "1.0.0"), InstallOptions{BinName: "foo-cli"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetMarker(a.ID, "stale-marker"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetUpdateInfo(a.ID, "static|https://custom.example.com/foo.AppImage"); err != nil {
		t.Fatal(err)
	}

	// Self-replace must be rejected cleanly.
	if _, err := m.ReplaceWithOptions(a.ID, a.Path, InstallOptions{}); err == nil {
		t.Fatal("expected self-replace error")
	}

	v2 := fixture(t, "2.0.0")
	updated, err := m.ReplaceWithOptions(a.ID, v2, InstallOptions{Move: false})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(v2); err != nil {
		t.Fatalf("expected source file kept when Move=false: %v", err)
	}
	if updated.Version != "2.0.0" || updated.UpdateMarker != "" {
		t.Fatalf("expected version 2.0.0 and cleared marker, got %+v", updated)
	}
	if updated.UpdateInfo != "static|https://custom.example.com/foo.AppImage" || !updated.UpdateInfoUser {
		t.Fatalf("expected user update info preserved, got %+v", updated)
	}
	if target, err := os.Readlink(updated.BinLink); err != nil || target != updated.Path {
		t.Fatalf("expected CLI symlink preserved, target=%q err=%v", target, err)
	}
}
