package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const embedded = ""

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
func setup(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	for _, v := range []string{"HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(v, filepath.Join(d, v))
	}
}
func invoke(t *testing.T, want int, args ...string) (string, string) {
	t.Helper()
	var out, err bytes.Buffer
	if code := run(args, &out, &err); code != want {
		t.Fatalf("%v: exit %d want %d; stdout=%s stderr=%s", args, code, want, out.String(), err.String())
	}
	return out.String(), err.String()
}
func contains(t *testing.T, s, w string) {
	t.Helper()
	if !strings.Contains(s, w) {
		t.Fatalf("%q missing %q", s, w)
	}
}
func TestHelpAndUnknown(t *testing.T) {
	setup(t)
	out, _ := invoke(t, 0, "--help")
	contains(t, out, "install")
	invoke(t, 2, "unknown")
	invoke(t, 2, "update")
}
func TestLifecycle(t *testing.T) {
	setup(t)
	src := fixture(t, "1.0")
	out, _ := invoke(t, 0, "install", src)
	contains(t, out, "Installed Foo App 1.0 as foo-app")
	_, err := invoke(t, 1, "install", src)
	contains(t, err, "already installed")
	path := filepath.Join(os.Getenv("XDG_DATA_HOME"), "apman", "apps", "foo-app.AppImage")
	if _, e := os.Stat(path); e != nil {
		t.Fatal(e)
	}
	out, _ = invoke(t, 0, "list", "--json")
	var data struct {
		Apps []struct {
			ID string `json:"id"`
		} `json:"apps"`
	}
	if e := json.Unmarshal([]byte(out), &data); e != nil || len(data.Apps) != 1 {
		t.Fatalf("%s: %v", out, e)
	}
	out, _ = invoke(t, 0, "list")
	contains(t, out, "ID")
	contains(t, out, "NAME")
	out, _ = invoke(t, 0, "info", "foo-app")
	contains(t, out, "Foo App")
	invoke(t, 1, "info", "missing")
	_, err = invoke(t, 2, "set-source", "foo-app", "bogus|x")
	contains(t, err, "static|<url>")
	v2 := fixture(t, "2.0")
	body, e := os.ReadFile(v2)
	if e != nil {
		t.Fatal(e)
	}
	etag := "one"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", etag)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	}))
	defer server.Close()
	invoke(t, 0, "set-source", "foo-app", "static|"+server.URL+"/a.AppImage")
	out, _ = invoke(t, 0, "check", "--json")
	contains(t, out, `"status": "up-to-date"`)
	etag = "two"
	out, _ = invoke(t, 0, "check")
	contains(t, out, "available")
	invoke(t, 0, "update", "foo-app")
	got, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(got, body) {
		t.Fatalf("updated file: %v", e)
	}
	invoke(t, 0, "config", "set", "keep-old-versions", "true")
	out, _ = invoke(t, 0, "config")
	contains(t, out, "keep-old-versions: true")
	invoke(t, 0, "remove", "foo-app")
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	out, _ = invoke(t, 0, "list")
	contains(t, out, "No AppImages installed.")
}
func TestMoveFlagAfterFile(t *testing.T) {
	setup(t)
	src := fixture(t, "1.0")
	invoke(t, 0, "install", src, "--move")
	if _, e := os.Stat(src); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}

func TestExtractOpenFiles(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "plainbinary")
	if err := os.WriteFile(tmp, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	files, ok := extractOpenFiles([]string{"/tmp/foo.AppImage", "file:///tmp/my%20app.AppImage"})
	if !ok || len(files) != 2 || files[0] != "/tmp/foo.AppImage" || files[1] != "/tmp/my app.AppImage" {
		t.Fatalf("unexpected extracted files: ok=%v files=%v", ok, files)
	}
	files, ok = extractOpenFiles([]string{tmp})
	if !ok || len(files) != 1 || files[0] != tmp {
		t.Fatalf("expected existing file without extension to match: ok=%v files=%v", ok, files)
	}
	for _, args := range [][]string{
		{"--help"},
		{"help"},
		{"install", "/tmp/foo.AppImage"},
		{"list"},
		{"unknown"},
	} {
		if _, ok := extractOpenFiles(args); ok {
			t.Fatalf("did not expect %v to route to open-files preview", args)
		}
	}
}

func TestRegisterCommand(t *testing.T) {
	setup(t)

	// Declined prompt does not register handler.
	var out, errBuf bytes.Buffer
	if code := runWithInput([]string{"register"}, strings.NewReader("n\n"), &out, &errBuf); code != 0 {
		t.Fatalf("decline exit %d stderr=%s", code, errBuf.String())
	}
	contains(t, out.String(), "Canceled.")
	if m2 := open(&bytes.Buffer{}); m2.IsFileHandlerRegistered() {
		t.Fatal("expected handler not to be registered when declined")
	}

	// Accepted interactive prompt registers handler.
	out.Reset()
	errBuf.Reset()
	if code := runWithInput([]string{"register"}, strings.NewReader("y\n"), &out, &errBuf); code != 0 {
		t.Fatalf("accept exit %d stderr=%s", code, errBuf.String())
	}
	contains(t, out.String(), "Registered apman")
	if m2 := open(&bytes.Buffer{}); !m2.IsFileHandlerRegistered() {
		t.Fatal("expected handler to be registered after accepting prompt")
	}

	out.Reset()
	errBuf.Reset()
	if code := runWithInput([]string{"register", "--unregister"}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("unregister exit %d stderr=%s", code, errBuf.String())
	}
	contains(t, out.String(), "Removed apman")
	if m2 := open(&bytes.Buffer{}); m2.IsFileHandlerRegistered() {
		t.Fatal("expected handler to be unregistered")
	}

	// --yes skips interactive prompt.
	out.Reset()
	errBuf.Reset()
	if code := runWithInput([]string{"register", "--yes"}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("register --yes exit %d stderr=%s", code, errBuf.String())
	}
	contains(t, out.String(), "Registered apman")
	if m2 := open(&bytes.Buffer{}); !m2.IsFileHandlerRegistered() {
		t.Fatal("expected handler to be registered after --yes")
	}
}

func TestInstallBinAndLinkCommand(t *testing.T) {
	setup(t)
	src := fixture(t, "1.0")
	out, _ := invoke(t, 0, "install", "--bin", "foo-cli", src)
	contains(t, out, "CLI command: foo-cli")
	linkPath := filepath.Join(os.Getenv("HOME"), ".local", "bin", "foo-cli")
	if target, err := os.Readlink(linkPath); err != nil || !strings.HasSuffix(target, "foo-app.AppImage") {
		t.Fatalf("expected symlink at %s, target=%q err=%v", linkPath, target, err)
	}

	out, _ = invoke(t, 0, "info", "foo-app")
	contains(t, out, "CLI command:")
	contains(t, out, "foo-cli")

	out, _ = invoke(t, 0, "link", "foo-app", "foo2")
	contains(t, out, "Linked foo2")
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("expected old symlink removed, err=%v", err)
	}
	linkPath2 := filepath.Join(os.Getenv("HOME"), ".local", "bin", "foo2")
	if _, err := os.Lstat(linkPath2); err != nil {
		t.Fatalf("expected new symlink %s: %v", linkPath2, err)
	}

	out, _ = invoke(t, 0, "link", "--remove", "foo-app")
	contains(t, out, "Removed CLI command")
	if _, err := os.Lstat(linkPath2); !os.IsNotExist(err) {
		t.Fatalf("expected symlink removed, err=%v", err)
	}

	v2 := fixture(t, "2.0")
	out, _ = invoke(t, 0, "install", "--replace", v2)
	contains(t, out, "Replaced Foo App 2.0 as foo-app")
	if _, err := os.Stat(v2); err != nil {
		t.Fatalf("expected source file kept on copy replace: %v", err)
	}
}
