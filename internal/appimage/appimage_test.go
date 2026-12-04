package appimage

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func buildAppImage(t *testing.T, appdir, comp string) string {
	t.Helper()
	for _, tool := range []string{"objcopy", "mksquashfs"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	dir := t.TempDir()
	upd := filepath.Join(dir, "upd")
	if err := os.WriteFile(upd, append([]byte("zsync|https://example.com/foo.zsync"), make([]byte, 100)...), 0600); err != nil {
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
	cmd = exec.Command("mksquashfs", appdir, sq, "-noappend", "-quiet", "-all-root", "-comp", comp, "-processors", "1")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mksquashfs: %v: %s", err, b)
	}
	payload, err := os.ReadFile(sq)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "Foo-x86_64.AppImage")
	if err = os.WriteFile(out, append(data, payload...), 0600); err != nil {
		t.Fatal(err)
	}
	return out
}
func put(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0644); err != nil {
		t.Fatal(err)
	}
}
func TestInspectSynthetic(t *testing.T) {
	for _, comp := range []string{"gzip", "zstd", "xz"} {
		t.Run(comp, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, "AppRun", []byte("#!/bin/sh\n"))
			put(t, dir, "foo.desktop", []byte("[Desktop Entry]\nType=Application\nName=Foo App\nExec=foo %U\nIcon=foo\nX-AppImage-Version=1.2.3\n"))
			png := []byte("\x89PNG\r\n\x1a\nrest")
			put(t, dir, "foo.png", png)
			if err := os.Symlink("foo.png", filepath.Join(dir, ".DirIcon")); err != nil {
				t.Fatal(err)
			}
			p := buildAppImage(t, dir, comp)
			info, err := Inspect(p)
			if err != nil {
				t.Fatal(err)
			}
			rt, err := os.Stat(filepath.Join(filepath.Dir(p), "rt"))
			if err != nil {
				t.Fatal(err)
			}
			arch := runtime.GOARCH
			if arch == "amd64" {
				arch = "x86_64"
			} else if arch == "arm64" {
				arch = "aarch64"
			}
			if info.Type != Type2 || info.Arch != arch || info.Offset != rt.Size() || info.PayloadKind != "squashfs" || info.UpdateInfo != "zsync|https://example.com/foo.zsync" || info.DesktopName != "foo.desktop" || info.Name != "Foo App" || info.Version != "1.2.3" || info.IconExt != ".png" || !bytes.Equal(info.Icon, png) {
				t.Fatalf("unexpected info: %+v", info)
			}
		})
	}
	t.Run("svg", func(t *testing.T) {
		dir := t.TempDir()
		put(t, dir, "foo.desktop", []byte("[Desktop Entry]\nIcon=foo\n"))
		put(t, dir, "usr/share/icons/hicolor/scalable/apps/foo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
		info, err := Inspect(buildAppImage(t, dir, "gzip"))
		if err != nil || info.IconExt != ".svg" {
			t.Fatalf("info=%+v err=%v", info, err)
		}
	})
	t.Run("no desktop", func(t *testing.T) {
		dir := t.TempDir()
		put(t, dir, "AppRun", []byte("#!/bin/sh\n"))
		info, err := Inspect(buildAppImage(t, dir, "gzip"))
		if err != nil || info.Name != "Foo-x86_64" || info.Version != "" || info.Icon != nil {
			t.Fatalf("info=%+v err=%v", info, err)
		}
	})
}
func TestInspectDwarfsLike(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "AppRun", []byte("x"))
	p := buildAppImage(t, dir, "gzip")
	rt, err := os.ReadFile(filepath.Join(filepath.Dir(p), "rt"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(p, append(append(rt, []byte("DWARFS")...), make([]byte, 64)...), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := Inspect(p)
	if !errors.Is(err, ErrUnsupportedPayload) || info == nil || info.PayloadKind != "dwarfs" || info.Name != "Foo-x86_64" || info.UpdateInfo != "zsync|https://example.com/foo.zsync" {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}
func TestInspectLz4(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "AppRun", []byte("x"))
	info, err := Inspect(buildAppImage(t, dir, "lz4"))
	if info == nil || !errors.Is(err, ErrUnsupportedPayload) {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}
func TestInspectNotAppImage(t *testing.T) {
	p := filepath.Join(t.TempDir(), "text")
	if err := os.WriteFile(p, []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Inspect(p)
	if !errors.Is(err, ErrNotAppImage) {
		t.Fatal(err)
	}
}
func TestInspectRealFixture(t *testing.T) {
	p := os.Getenv("APMAN_FIXTURE")
	if p == "" {
		t.Skip("fixture unset")
	}
	info, err := Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Type != Type2 || info.Offset != 944632 || info.Name != "appimagetool" || info.IconExt != ".png" || info.UpdateInfo != "" {
		t.Fatalf("unexpected info: %+v", info)
	}
}
