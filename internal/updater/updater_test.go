package updater

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"apman.naz.ovh/internal/integrate"
	"apman.naz.ovh/internal/store"
)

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
func md4Sum(data []byte) [16]byte {
	n := len(data)
	padded := make([]byte, ((n+9+63)/64)*64)
	copy(padded, data)
	padded[n] = 0x80
	binary.LittleEndian.PutUint64(padded[len(padded)-8:], uint64(n)*8)
	a0, b0, c0, d0 := uint32(0x67452301), uint32(0xefcdab89), uint32(0x98badcfe), uint32(0x10325476)
	for off := 0; off < len(padded); off += 64 {
		var x [16]uint32
		for i := range x {
			x[i] = binary.LittleEndian.Uint32(padded[off+i*4:])
		}
		a, b, c, d := a0, b0, c0, d0
		f := func(x, y, z uint32) uint32 { return x&y | ^x&z }
		g := func(x, y, z uint32) uint32 { return x&y | x&z | y&z }
		h := func(x, y, z uint32) uint32 { return x ^ y ^ z }
		for i := 0; i < 16; i++ {
			s := []int{3, 7, 11, 19}[i%4]
			a = bits.RotateLeft32(a+f(b, c, d)+x[i], s)
			a, b, c, d = d, a, b, c
		}
		for i := 0; i < 16; i++ {
			k := (i%4)*4 + i/4
			s := []int{3, 5, 9, 13}[i%4]
			a = bits.RotateLeft32(a+g(b, c, d)+x[k]+0x5a827999, s)
			a, b, c, d = d, a, b, c
		}
		order := [16]int{0, 8, 4, 12, 2, 10, 6, 14, 1, 9, 5, 13, 3, 11, 7, 15}
		for i := 0; i < 16; i++ {
			s := []int{3, 9, 11, 15}[i%4]
			a = bits.RotateLeft32(a+h(b, c, d)+x[order[i]]+0x6ed9eba1, s)
			a, b, c, d = d, a, b, c
		}
		a0 += a
		b0 += b
		c0 += c
		d0 += d
	}
	var out [16]byte
	binary.LittleEndian.PutUint32(out[0:], a0)
	binary.LittleEndian.PutUint32(out[4:], b0)
	binary.LittleEndian.PutUint32(out[8:], c0)
	binary.LittleEndian.PutUint32(out[12:], d0)
	return out
}
func makeZsync(data []byte, blocksize int, seq, rsumBytes, csBytes int, url string) []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "zsync: 0.6.2\nFilename: target\nBlocksize: %d\nLength: %d\nHash-Lengths: %d,%d,%d\nURL: %s\nSHA-1: %x\n\n", blocksize, len(data), seq, rsumBytes, csBytes, url, sha1.Sum(data))
	for off := 0; off < len(data); off += blocksize {
		block := make([]byte, blocksize)
		copy(block, data[off:])
		a, b := deltaSum(block)
		raw := []byte{byte(a >> 8), byte(a), byte(b >> 8), byte(b)}
		out.Write(raw[4-rsumBytes:])
		sum := md4Sum(block)
		out.Write(sum[:csBytes])
	}
	return out.Bytes()
}

const embedded = "zsync|https://example.com/foo.zsync"

func deltaSum(p []byte) (uint16, uint16) {
	var a, b uint16
	for i, c := range p {
		a += uint16(c)
		b += uint16(len(p)-i) * uint16(c)
	}
	return a, b
}
func manager(t *testing.T) *integrate.Manager {
	t.Helper()
	d := t.TempDir()
	p := store.Paths{AppsDir: filepath.Join(d, "apps"), DataDir: d, IconsDir: filepath.Join(d, "icons"), DesktopDir: filepath.Join(d, "desktop"), DBFile: filepath.Join(d, "apps.json"), ConfigFile: filepath.Join(d, "config.json"), CacheDir: filepath.Join(d, "cache")}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	return &integrate.Manager{Paths: p, DB: &store.DB{Path: p.DBFile}, RefreshMenu: func(string) {}}
}
func installed(t *testing.T, m *integrate.Manager) store.App {
	t.Helper()
	a, err := m.Install(fixture(t, "1.0"), integrate.InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func TestZsyncApply(t *testing.T) {
	for _, tc := range []struct {
		name          string
		ranges, wrong bool
	}{{"delta", true, false}, {"fallback", false, false}, {"wrong hash", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			m := manager(t)
			a := installed(t, m)
			old, _ := os.ReadFile(a.Path)
			target, err := os.ReadFile(fixture(t, "2.0"))
			if err != nil {
				t.Fatal(err)
			}
			control := makeZsync(target, 2048, 2, 2, 4, "app.AppImage")
			if tc.wrong {
				control = bytes.Replace(control, []byte(fmt.Sprintf("%x", sha1.Sum(target))), []byte(strings.Repeat("0", 40)), 1)
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/app.zsync" {
					_, _ = w.Write(control)
				} else if tc.ranges {
					http.ServeContent(w, r, "app.AppImage", time.Time{}, bytes.NewReader(target))
				} else {
					_, _ = w.Write(target)
				}
			}))
			defer s.Close()
			if _, err = m.SetUpdateInfo(a.ID, "zsync|"+s.URL+"/app.zsync"); err != nil {
				t.Fatal(err)
			}
			u := New(m)
			checks := u.CheckAll(context.Background(), nil)
			if len(checks) != 1 || checks[0].Status != StatusAvailable {
				t.Fatalf("check: %+v", checks)
			}
			phases := map[string]bool{}
			result, err := u.Apply(context.Background(), checks[0], func(p Progress) { phases[p.Phase] = true })
			if tc.wrong {
				if err == nil {
					t.Fatal("expected hash error")
				}
				got, _ := os.ReadFile(a.Path)
				if !bytes.Equal(got, old) {
					t.Fatal("installed file changed")
				}
				parts, _ := filepath.Glob(filepath.Join(m.Paths.CacheDir, "*.part"))
				if len(parts) > 0 {
					t.Fatal(parts)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(a.Path)
			if !bytes.Equal(got, target) || result.Delta != tc.ranges || result.App.Version != "2.0" || result.App.UpdateMarker != fmt.Sprintf("%x", sha1.Sum(target)) {
				t.Fatalf("result: %+v", result)
			}
			if !phases["delta"] || !phases["install"] {
				t.Fatal(phases)
			}
			if c := u.CheckAll(context.Background(), nil); c[0].Status != StatusUpToDate {
				t.Fatal(c)
			}
		})
	}
}
func TestStatic(t *testing.T) {
	m := manager(t)
	a := installed(t, m)
	orig, err := os.ReadFile(a.Path)
	if err != nil {
		t.Fatal(err)
	}
	target, err := os.ReadFile(fixture(t, "2.0"))
	if err != nil {
		t.Fatal(err)
	}
	var changed atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tag := `"one"`
		body := orig
		if changed.Load() {
			tag = `"two"`
			body = target
		}
		w.Header().Set("ETag", tag)
		http.ServeContent(w, r, "file.AppImage", time.Time{}, bytes.NewReader(body))
	}))
	defer s.Close()
	if _, err = m.SetUpdateInfo(a.ID, "static|"+s.URL+"/file.AppImage"); err != nil {
		t.Fatal(err)
	}
	u := New(m)
	c := u.CheckAll(context.Background(), nil)
	if c[0].Status != StatusUpToDate || c[0].App.UpdateMarker == "" {
		t.Fatal(c)
	}
	stored, _ := m.DB.Get(a.ID)
	if stored.UpdateMarker != c[0].App.UpdateMarker {
		t.Fatal(stored)
	}
	changed.Store(true)
	c = u.CheckAll(context.Background(), nil)
	if c[0].Status != StatusAvailable {
		t.Fatal(c)
	}
	result, err := u.Apply(context.Background(), c[0], nil)
	if err != nil || result.Delta {
		t.Fatal(result, err)
	}
}
func TestStatusesAndConcurrency(t *testing.T) {
	m := manager(t)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "error", 500) }))
	defer s.Close()
	apps := []store.App{{ID: "none"}, {ID: "unsupported", UpdateInfo: "pling-v1-zsync|x"}, {ID: "error", UpdateInfo: "static|" + s.URL}}
	for i := 0; i < 6; i++ {
		apps = append(apps, store.App{ID: fmt.Sprint(i), UpdateInfo: "static|" + s.URL})
	}
	for _, a := range apps {
		m.DB.Put(a)
	}
	u := New(m)
	ids := []string{"none", "unsupported", "error", "missing", "0", "1", "2", "3", "4", "5"}
	c := u.CheckAll(context.Background(), ids)
	want := []Status{StatusNoSource, StatusUnsupported, StatusError, StatusError, StatusError, StatusError, StatusError, StatusError, StatusError, StatusError}
	for i := range c {
		if c[i].Status != want[i] {
			t.Fatalf("%d: %+v", i, c[i])
		}
	}
	if !errors.Is(c[3].Err, integrate.ErrNotInstalled) {
		t.Fatal(c[3])
	}
}

func TestConcurrentBaselineMarkers(t *testing.T) {
	m := manager(t)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"baseline"`)
		w.WriteHeader(http.StatusOK)
	}))
	defer s.Close()
	for i := 0; i < 6; i++ {
		m.DB.Put(store.App{ID: fmt.Sprint(i), UpdateInfo: "static|" + s.URL + "/file.AppImage"})
	}
	checks := New(m).CheckAll(context.Background(), nil)
	if len(checks) != 6 {
		t.Fatal(checks)
	}
	for _, c := range checks {
		if c.Status != StatusUpToDate || c.App.UpdateMarker == "" {
			t.Fatal(c)
		}
		a, ok := m.DB.Get(c.App.ID)
		if !ok || a.UpdateMarker != c.App.UpdateMarker {
			t.Fatal(a)
		}
	}
}
