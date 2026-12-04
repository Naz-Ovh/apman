package squashfs

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func fixture(t *testing.T) (string, map[string][]byte) {
	t.Helper()
	root := t.TempDir()
	files := map[string][]byte{"a.txt": []byte("hello\n"), "empty": {}, "dir/sub/deep.txt": []byte("deep\n")}
	rng := rand.New(rand.NewPCG(42, 99))
	big := make([]byte, 300<<10)
	for i := range big {
		big[i] = byte(rng.Uint64())
	}
	files["big.bin"] = big
	largeRNG := rand.New(rand.NewPCG(2, 2))
	large := make([]byte, 3<<20)
	for i := range large {
		large[i] = byte(largeRNG.Uint64())
	}
	files["large.bin"] = large
	sparse := make([]byte, 200<<10+10)
	copy(sparse[len(sparse)-10:], "1234567890")
	files["sparse.bin"] = sparse
	for name, b := range files {
		p := filepath.Join(root, name)
		if e := os.MkdirAll(filepath.Dir(p), 0755); e != nil {
			t.Fatal(e)
		}
		if name == "sparse.bin" {
			f, e := os.Create(p)
			if e != nil {
				t.Fatal(e)
			}
			if e = f.Truncate(int64(len(b))); e != nil {
				t.Fatal(e)
			}
			if _, e = f.WriteAt(b[len(b)-10:], int64(len(b)-10)); e != nil {
				t.Fatal(e)
			}
			f.Close()
		} else if e := os.WriteFile(p, b, 0644); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 600; i++ {
		name := fmt.Sprintf("many/f%03d", i)
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0755)
		if e := os.WriteFile(p, []byte(name), 0644); e != nil {
			t.Fatal(e)
		}
		files[name] = []byte(name)
	}
	for name, target := range map[string]string{"link": "a.txt", "abslink": "/dir/sub/deep.txt", "dirlink": "dir", "up": "../../a.txt"} {
		if e := os.Symlink(target, filepath.Join(root, name)); e != nil {
			t.Fatal(e)
		}
	}
	return root, files
}
func image(t *testing.T, root string, options ...string) string {
	t.Helper()
	if _, e := exec.LookPath("mksquashfs"); e != nil {
		t.Skip("mksquashfs unavailable")
	}
	p := filepath.Join(t.TempDir(), "image")
	args := append([]string{root, p, "-noappend", "-quiet", "-all-root", "-processors", "1"}, options...)
	if out, e := exec.Command("mksquashfs", args...).CombinedOutput(); e != nil {
		t.Fatalf("mksquashfs: %v: %s", e, out)
	}
	return p
}
func TestImages(t *testing.T) {
	root, files := fixture(t)
	cases := [][]string{{"-comp", "gzip"}, {"-comp", "xz"}, {"-comp", "zstd"}, {"-comp", "gzip", "-b", "4096"}, {"-comp", "gzip", "-noI", "-noD", "-noF"}, {"-comp", "gzip", "-no-fragments"}, {"-comp", "gzip", "-always-use-fragments"}}
	for _, opts := range cases {
		t.Run(fmt.Sprint(opts), func(t *testing.T) {
			p := image(t, root, opts...)
			file, e := os.Open(p)
			if e != nil {
				t.Fatal(e)
			}
			defer file.Close()
			f, e := Open(file, 0)
			if e != nil {
				t.Fatal(e)
			}
			if e = fstest.TestFS(f, "a.txt", "dir/sub/deep.txt", "big.bin", "many/f599"); e != nil {
				t.Error(e)
			}
			for name, want := range files {
				got, e := f.ReadFile(name)
				if e != nil || !bytes.Equal(got, want) {
					t.Fatalf("%s: %v", name, e)
				}
			}
			for name, want := range map[string]string{"link": "a.txt", "abslink": "dir/sub/deep.txt", "dirlink/sub/deep.txt": "dir/sub/deep.txt", "up": "a.txt"} {
				got, e := f.ReadFile(name)
				if e != nil || !bytes.Equal(got, files[want]) {
					t.Errorf("%s: %v", name, e)
				}
			}
			target, e := f.ReadLink("link")
			if e != nil || target != "a.txt" {
				t.Errorf("readlink: %q %v", target, e)
			}
			i, e := f.Lstat("link")
			if e != nil || i.Mode()&fs.ModeSymlink == 0 {
				t.Errorf("lstat: %v", e)
			}
			if _, e = f.ReadFile("nope"); !errors.Is(e, fs.ErrNotExist) {
				t.Errorf("missing: %v", e)
			}
			raw, e := os.ReadFile(p)
			if e != nil {
				t.Fatal(e)
			}
			raw = append(make([]byte, 1000), raw...)
			f, e = Open(bytes.NewReader(raw), 1000)
			if e != nil {
				t.Fatal(e)
			}
			got, e := f.ReadFile("a.txt")
			if e != nil || !bytes.Equal(got, files["a.txt"]) {
				t.Fatalf("offset: %v", e)
			}
		})
	}
}
func TestSymlinkLoop(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"loop1": "loop2", "loop2": "loop1"} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	p := image(t, root, "-comp", "gzip")
	r, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	f, err := Open(r, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ReadFile("loop1"); err == nil {
		t.Error("ReadFile succeeded")
	}
	if _, err := f.Stat("loop1"); err == nil {
		t.Error("Stat succeeded")
	}
	if file, err := f.Open("loop1"); err == nil {
		file.Close()
		t.Error("Open succeeded")
	}
	info, err := f.Lstat("loop1")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Error("Lstat did not report symlink")
	}
}
func TestUnsupported(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "x"), []byte("x"), 0644)
	p := image(t, root, "-comp", "lz4")
	r, e := os.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	_, e = Open(r, 0)
	if !errors.Is(e, ErrUnsupportedCompression) {
		t.Fatalf("%v", e)
	}
}
func TestCorruption(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a"), bytes.Repeat([]byte("hello"), 2000), 0644)
	os.WriteFile(filepath.Join(root, "b"), []byte("world"), 0644)
	p := image(t, root, "-comp", "gzip")
	original, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	rng := rand.New(rand.NewPCG(2, 3))
	for i := 0; i < 200; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			defer func() {
				if v := recover(); v != nil {
					t.Fatalf("panic: %v", v)
				}
			}()
			b := bytes.Clone(original)
			pos := 96 + rng.IntN(len(b)-96)
			b[pos] ^= byte(1 + rng.IntN(255))
			f, e := Open(bytes.NewReader(b), 0)
			if e == nil {
				for _, name := range []string{"a", "b"} {
					if info, err := f.Stat(name); err == nil && info.Size() <= 16<<20 {
						_, _ = f.ReadFile(name)
					}
				}
				_, _ = f.ReadDir(".")
			}
		})
	}
}

func TestInvalidFileInodeBlockList(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	if err := os.WriteFile(p, []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// A hard link makes mksquashfs emit an extended inode with a 64-bit size.
	if err := os.Link(p, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	img := image(t, root, "-comp", "gzip", "-noI", "-noD", "-noF")
	data, err := os.ReadFile(img)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Open(bytes.NewReader(data), 0)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := f.inode(f.root)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := f.list(dir)
	if err != nil {
		t.Fatal(err)
	}
	var ref uint64
	found := false
	for _, entry := range entries {
		if entry.Name() == "a.txt" {
			ref = entry.ref
			found = true
			break
		}
	}
	if !found {
		t.Fatal("file inode not found")
	}
	block := f.inodes + (ref >> 16)
	if block+2 > uint64(len(data)) || le.Uint16(data[block:])&0x8000 == 0 {
		t.Fatal("inode metadata is not uncompressed")
	}
	inode := block + 2 + (ref & 0xffff)
	if inode+32 > uint64(len(data)) || le.Uint16(data[inode:]) != 9 {
		t.Fatal("expected extended file inode")
	}
	le.PutUint64(data[inode+24:], 1<<40-1)
	defer func() {
		if v := recover(); v != nil {
			t.Fatalf("panic: %v", v)
		}
	}()
	f, err = Open(bytes.NewReader(data), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.ReadFile("a.txt"); err == nil || !strings.Contains(err.Error(), "squashfs: invalid file inode") {
		t.Fatalf("ReadFile: %v", err)
	}
}

func TestCompressedBlockList(t *testing.T) {
	root := t.TempDir()
	want := bytes.Repeat([]byte{0x41}, 8<<20)
	if err := os.WriteFile(filepath.Join(root, "data"), want, 0644); err != nil {
		t.Fatal(err)
	}
	p := image(t, root, "-comp", "gzip", "-b", "4096")
	r, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	f, err := Open(r, 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.ReadFile("data")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("file contents do not match")
	}
}
