package update

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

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
func randomBytes(n int) []byte {
	r := rand.New(rand.NewPCG(1, 2))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}
func TestDeltaSynthetic(t *testing.T) {
	for _, params := range [][3]int{{2, 2, 4}, {1, 4, 16}} {
		for _, size := range []int{1 << 20, (1 << 20) - 123} {
			t.Run(fmt.Sprint(params, size), func(t *testing.T) {
				target := randomBytes(size)
				control := makeZsync(target, 2048, params[0], params[1], params[2], "target")
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/f.zsync" {
						w.Write(control)
						return
					}
					http.ServeContent(w, r, "target", time.Time{}, bytes.NewReader(target))
				}))
				defer server.Close()
				changed := append([]byte(nil), target...)
				for _, off := range []int{50000, 450000, 800000} {
					copy(changed[off:off+10000], randomBytes(10000))
				}
				changed = append(changed[:300000], append(randomBytes(5000), changed[300000:]...)...)
				for _, tc := range []struct {
					name string
					seed []byte
					max  int64
				}{{"identical", target, 2048}, {"changed", changed, int64(size)*15/100 - 1}, {"empty", nil, int64(size)}} {
					t.Run(tc.name, func(t *testing.T) {
						dir := t.TempDir()
						seed := filepath.Join(dir, "seed")
						if err := os.WriteFile(seed, tc.seed, 0600); err != nil {
							t.Fatal(err)
						}
						p, stats, err := DeltaDownload(context.Background(), server.Client(), server.URL+"/f.zsync", seed, dir, nil)
						if err != nil {
							t.Fatal(err)
						}
						actual, err := os.ReadFile(p)
						if err != nil || !bytes.Equal(actual, target) {
							t.Fatal("output mismatch", err)
						}
						if stats.Downloaded > tc.max || (tc.name == "empty" && stats.Downloaded != int64(size)) {
							t.Fatalf("stats: %+v", stats)
						}
					})
				}
			})
		}
	}
}
func TestDeltaErrors(t *testing.T) {
	target := randomBytes(10000)
	for _, tc := range []struct {
		name          string
		ignore, wrong bool
		want          error
	}{{"range", true, false, ErrRangeUnsupported}, {"hash", false, true, ErrDeltaMismatch}} {
		t.Run(tc.name, func(t *testing.T) {
			control := makeZsync(target, 512, 1, 4, 16, "target")
			if tc.wrong {
				sum := fmt.Sprintf("%x", sha1.Sum(target))
				control = bytes.Replace(control, []byte(sum), []byte(strings.Repeat("0", 40)), 1)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/f.zsync" {
					w.Write(control)
				} else if tc.ignore {
					w.Write(target)
				} else {
					http.ServeContent(w, r, "target", time.Time{}, bytes.NewReader(target))
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			seed := filepath.Join(dir, "seed")
			os.WriteFile(seed, nil, 0600)
			_, _, err := DeltaDownload(context.Background(), server.Client(), server.URL+"/f.zsync", seed, dir, nil)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v", err)
			}
			parts, _ := filepath.Glob(filepath.Join(dir, ".download-*.part"))
			if len(parts) != 0 {
				t.Fatal(parts)
			}
		})
	}
}
func TestDeltaRealFixture(t *testing.T) {
	file, controlPath := os.Getenv("APMAN_ZSYNC_FILE"), os.Getenv("APMAN_ZSYNC_CONTROL")
	if file == "" || controlPath == "" {
		t.Skip("fixture not configured")
	}
	control, err := os.ReadFile(controlPath)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/f.zsync" {
			w.Write(control)
			return
		}
		http.ServeFile(w, r, file)
	}))
	defer server.Close()
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprint(changed), func(t *testing.T) {
			seed := file
			if changed {
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				copy(data[3000000:3100000], randomBytes(100000))
				seed = filepath.Join(t.TempDir(), "seed")
				if err = os.WriteFile(seed, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			p, stats, err := DeltaDownload(context.Background(), server.Client(), server.URL+"/f.zsync", seed, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			hash, _, err := FileHashes(p)
			if err != nil || hash != "ac83a66b008b2b961abdeeef87578d112e476617" {
				t.Fatalf("hash %s: %v", hash, err)
			}
			max := int64(4096)
			if changed {
				max = 299999
			}
			if stats.Downloaded > max {
				t.Fatalf("stats %+v", stats)
			}
		})
	}
}

func scanFixture(t testing.TB, control []byte) (ZsyncHeader, []deltaBlock, map[uint32][]int32, uint16, uint16) {
	t.Helper()
	br := bufio.NewReader(bytes.NewReader(control))
	h, err := parseZsyncHeader(br)
	if err != nil {
		t.Fatal(err)
	}
	count := int((h.Length-1)/h.Blocksize + 1)
	width := h.RsumBytes + h.ChecksumBytes
	sums := make([]byte, count*width)
	if _, err := io.ReadFull(br, sums); err != nil {
		t.Fatal(err)
	}
	blocks := make([]deltaBlock, count)
	index := make(map[uint32][]int32)
	for i := range blocks {
		p := sums[i*width:]
		var key uint32
		for _, v := range p[:h.RsumBytes] {
			key = key<<8 | uint32(v)
		}
		blocks[i] = deltaBlock{key, p[h.RsumBytes:width]}
		index[key] = append(index[key], int32(i))
	}
	var amask uint16
	if h.RsumBytes == 3 {
		amask = 0xff
	} else if h.RsumBytes == 4 {
		amask = 0xffff
	}
	bmask := uint16(0xffff)
	if h.RsumBytes == 1 {
		bmask = 0xff
	}
	return h, blocks, index, amask, bmask
}

func scanSeeds(target []byte) map[string][]byte {
	shifted := make([]byte, 0, len(target)+1000)
	shifted = append(shifted, target[:100000]...)
	shifted = append(shifted, randomBytes(1000)...)
	shifted = append(shifted, target[100000:]...)
	return map[string][]byte{"identical": target, "random": randomBytes(len(target)), "shifted": shifted}
}

func BenchmarkDeltaScan(b *testing.B) {
	file, controlPath := os.Getenv("APMAN_ZSYNC_FILE"), os.Getenv("APMAN_ZSYNC_CONTROL")
	if file == "" || controlPath == "" {
		b.Skip("fixture not configured")
	}
	target, err := os.ReadFile(file)
	if err != nil {
		b.Fatal(err)
	}
	control, err := os.ReadFile(controlPath)
	if err != nil {
		b.Fatal(err)
	}
	h, blocks, index, amask, bmask := scanFixture(b, control)
	dir := b.TempDir()
	for name, data := range scanSeeds(target) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			b.Fatal(err)
		}
		b.Run(name, func(b *testing.B) {
			seed, err := os.Open(path)
			if err != nil {
				b.Fatal(err)
			}
			defer seed.Close()
			out, err := os.CreateTemp(dir, "output")
			if err != nil {
				b.Fatal(err)
			}
			defer out.Close()
			if err := out.Truncate(h.Length); err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			for range b.N {
				if _, _, err := scanSeed(context.Background(), h, blocks, index, seed, int64(len(data)), out, amask, bmask); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func referenceScan(h ZsyncHeader, blocks []deltaBlock, seed []byte, amask, bmask uint16) ([]bool, []byte, int64) {
	bs := int(h.Blocksize)
	padded := make([]byte, len(seed)+2*bs)
	copy(padded, seed)
	out := make([]byte, int(h.Length))
	known := make([]bool, len(blocks))
	var reused int64
	matches := func(i int, p []byte) bool {
		a, b := deltaSum(p)
		if uint32(a&amask)<<16|uint32(b&bmask) != blocks[i].sum {
			return false
		}
		digest := md4Sum(p)
		return bytes.Equal(digest[:h.ChecksumBytes], blocks[i].digest)
	}
	write := func(i int, p []byte) {
		start := i * bs
		end := min(start+bs, len(out))
		copy(out[start:end], p[:end-start])
		if !known[i] {
			known[i] = true
			reused += int64(end - start)
		}
	}
	for off := 0; off < len(seed); {
		a, b := deltaSum(padded[off : off+bs])
		key := uint32(a&amask)<<16 | uint32(b&bmask)
		accepted := false
		for i := range blocks {
			if known[i] || key != blocks[i].sum || !matches(i, padded[off:off+bs]) {
				continue
			}
			if h.SeqMatches == 2 && i+1 < len(blocks) && (off+bs > len(seed) || !matches(i+1, padded[off+bs:off+2*bs])) {
				continue
			}
			write(i, padded[off:off+bs])
			if h.SeqMatches == 2 && i+1 < len(blocks) && !known[i+1] {
				write(i+1, padded[off+bs:off+2*bs])
			}
			accepted = true
			break
		}
		if accepted {
			off += bs
		} else {
			off++
		}
	}
	return known, out, reused
}

func TestScanEquivalence(t *testing.T) {
	for _, params := range [][3]int{{2, 2, 4}, {1, 4, 16}} {
		for _, size := range []int{1 << 20, (1 << 20) - 123} {
			target := randomBytes(size)
			h, blocks, index, amask, bmask := scanFixture(t, makeZsync(target, 2048, params[0], params[1], params[2], "target"))
			for name, data := range scanSeeds(target) {
				t.Run(fmt.Sprint(params, size, "/", name), func(t *testing.T) {
					dir := t.TempDir()
					path := filepath.Join(dir, "seed")
					if err := os.WriteFile(path, data, 0600); err != nil {
						t.Fatal(err)
					}
					seed, err := os.Open(path)
					if err != nil {
						t.Fatal(err)
					}
					defer seed.Close()
					out, err := os.CreateTemp(dir, "output")
					if err != nil {
						t.Fatal(err)
					}
					defer out.Close()
					if err := out.Truncate(h.Length); err != nil {
						t.Fatal(err)
					}
					known, reused, err := scanSeed(context.Background(), h, blocks, index, seed, int64(len(data)), out, amask, bmask)
					if err != nil {
						t.Fatal(err)
					}
					actual, err := os.ReadFile(out.Name())
					if err != nil {
						t.Fatal(err)
					}
					wantKnown, want, wantReused := referenceScan(h, blocks, data, amask, bmask)
					if !slices.Equal(known, wantKnown) || !bytes.Equal(actual, want) || reused != wantReused {
						t.Fatalf("scan differs from reference: reused %d, want %d", reused, wantReused)
					}
				})
			}
		}
	}
}

func TestDeltaRedirectRelativeURL(t *testing.T) {
	target := randomBytes(12000)
	control := makeZsync(target, 512, 2, 2, 4, "app")
	var wrong atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dl/f.zsync":
			http.Redirect(w, r, "/storage/blob1?sig=abc", http.StatusFound)
		case "/storage/blob1":
			w.Write(control)
		case "/dl/app":
			http.Redirect(w, r, "/storage/blob2?sig=def", http.StatusFound)
		case "/storage/blob2":
			http.ServeContent(w, r, "app", time.Time{}, bytes.NewReader(target))
		case "/storage/app":
			wrong.Add(1)
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	seed := filepath.Join(dir, "seed")
	if err := os.WriteFile(seed, nil, 0600); err != nil {
		t.Fatal(err)
	}
	path, _, err := DeltaDownload(context.Background(), server.Client(), server.URL+"/dl/f.zsync", seed, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := FileHashes(path)
	want := fmt.Sprintf("%x", sha1.Sum(target))
	if err != nil || got != want {
		t.Fatalf("hash %s, want %s: %v", got, want, err)
	}
	if n := wrong.Load(); n != 0 {
		t.Fatalf("unexpected storage-relative requests: %d", n)
	}
}
