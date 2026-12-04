package update

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		input, kind string
		target      error
	}{{"", "", ErrNoSource}, {" zsync|https://example.com/a ", "zsync", nil}, {"static|http://example.com/a", "static", nil}, {"static|bad", "", ErrUnsupported}, {"zsync|https://a|b", "", ErrUnsupported}, {"static|", "", ErrUnsupported}, {"gh-releases-zsync|a|b|c|d", "gh-releases-zsync", nil}, {"github|a|b|c", "github", nil}, {"gitlab|a|b|c", "gitlab", nil}, {"forgejo|a|b|c|d", "forgejo", nil}, {"pling-v1-zsync|a", "", ErrUnsupported}, {"other|a", "", ErrUnsupported}} {
		s, err := Parse(tc.input)
		if !errors.Is(err, tc.target) {
			t.Errorf("%q: %v", tc.input, err)
		}
		if tc.kind != "" && (s == nil || s.Kind() != tc.kind) {
			t.Errorf("%q: wrong source", tc.input)
		}
	}
}
func TestZsync(t *testing.T) {
	h, err := ParseZsyncHeader(strings.NewReader("Filename: a\r\nURL: a\r\nSHA-1: ABC\r\nLength: 3\r\n\r\nbinary"))
	if err != nil || h.SHA1 != "abc" || h.Length != 3 {
		t.Fatalf("%+v %v", h, err)
	}
	if _, err = ParseZsyncHeader(strings.NewReader("URL: a\n")); err == nil {
		t.Fatal("missing hash accepted")
	}
	data := []byte("local")
	sum := sha1.Sum(data)
	hash := hex.EncodeToString(sum[:])
	file := filepath.Join(t.TempDir(), "app")
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	remote := hash
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != UserAgent {
			t.Error("user agent")
		}
		fmt.Fprintf(w, "Filename: app\nURL: app\nSHA-1: %s\nLength: 5\n\n", remote)
	}))
	defer server.Close()
	for _, available := range []bool{false, true} {
		if available {
			remote = strings.Repeat("a", 40)
		}
		result, err := CheckZsync(context.Background(), server.Client(), server.URL+"/dir/app.zsync", Current{Path: file})
		if err != nil || result.Available != available || result.URL != server.URL+"/dir/app" || result.ZsyncURL != server.URL+"/dir/app.zsync" {
			t.Fatalf("%+v %v", result, err)
		}
	}
}
func TestStatic(t *testing.T) {
	mode := "etag"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != UserAgent {
			t.Error("user agent")
		}
		switch mode {
		case "etag":
			w.Header().Set("ETag", `"one"`)
		case "modified":
			w.Header().Set("Last-Modified", "Tue, 01 Dec 2026 10:00:00 GMT")
			w.Header().Set("Content-Length", "12")
		case "range":
			if r.Method == "HEAD" {
				w.WriteHeader(405)
				return
			}
			if r.Header.Get("Range") != "bytes=0-0" {
				t.Error("missing range")
			}
			w.Header().Set("Last-Modified", "date")
			w.Header().Set("Content-Range", "bytes 0-0/42")
			w.WriteHeader(206)
			w.Write([]byte("a"))
		}
	}))
	defer server.Close()
	s := staticSource{server.URL + "/app"}
	check := func(cur Current) (*Result, error) { return s.Check(context.Background(), server.Client(), cur) }
	r, err := check(Current{})
	if err != nil || r.Available || r.Marker != `"one"` {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = check(Current{Marker: "old"})
	if err != nil || !r.Available {
		t.Fatalf("%+v %v", r, err)
	}
	mode = "modified"
	r, err = check(Current{})
	if err != nil || r.Marker != "Tue, 01 Dec 2026 10:00:00 GMT|12" || r.Size != 12 {
		t.Fatalf("%+v %v", r, err)
	}
	mode = "range"
	r, err = check(Current{})
	if err != nil || r.Marker != "date|42" || r.Size != 42 {
		t.Fatalf("%+v %v", r, err)
	}
	mode = "none"
	if _, err = check(Current{}); err == nil {
		t.Fatal("missing marker accepted")
	}
}

func TestStaticFallbackAndFirstCheck(t *testing.T) {
	headStatus := http.StatusForbidden
	etag := `"v1"`
	lastMod := ""
	remoteBody := []byte("0123456789")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(headStatus)
			return
		}
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		if lastMod != "" {
			w.Header().Set("Last-Modified", lastMod)
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", len(remoteBody)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(remoteBody[:1])
	}))
	defer server.Close()

	localFile := filepath.Join(t.TempDir(), "local.AppImage")
	if err := os.WriteFile(localFile, []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour).UTC()
	if err := os.Chtimes(localFile, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	s := staticSource{server.URL + "/app.AppImage"}
	// 403 and 400 on HEAD both fall back to ranged GET, and size mismatch flags first-check update.
	for _, code := range []int{http.StatusForbidden, http.StatusBadRequest} {
		headStatus = code
		r, err := s.Check(context.Background(), server.Client(), Current{Path: localFile})
		if err != nil {
			t.Fatalf("HEAD %d fallback failed: %v", code, err)
		}
		if !r.Available {
			t.Fatalf("expected Available=true when remote size (%d) != local size (5)", r.Size)
		}
	}

	// Matching size + newer Last-Modified -> Available on first check.
	if err := os.WriteFile(localFile, remoteBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(localFile, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	etag = ""
	lastMod = time.Now().UTC().Format(http.TimeFormat)
	r, err := s.Check(context.Background(), server.Client(), Current{Path: localFile})
	if err != nil || !r.Available {
		t.Fatalf("expected Available=true when Last-Modified is newer: r=%+v err=%v", r, err)
	}

	// Matching size + equal Last-Modified -> Up to date on first check.
	nowTime := time.Now().UTC()
	if err := os.Chtimes(localFile, nowTime, nowTime); err != nil {
		t.Fatal(err)
	}
	lastMod = nowTime.Format(http.TimeFormat)
	r, err = s.Check(context.Background(), server.Client(), Current{Path: localFile})
	if err != nil || r.Available {
		t.Fatalf("expected Available=false when size and mtime match: r=%+v err=%v", r, err)
	}
}
func TestDownloadVerify(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("payload"))
	}))
	defer server.Close()
	dir := t.TempDir()
	var done, total int64
	var calls int
	file, err := Download(context.Background(), server.Client(), server.URL, dir, func(d, n int64) { done, total = d, n; calls++ })
	if err != nil || calls == 0 || done != total || done != 7 {
		t.Fatalf("%s %d %d %v", file, done, total, err)
	}
	if err = Verify(file, "bad", ""); err == nil {
		t.Fatal("mismatch accepted")
	}
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, err = Download(context.Background(), server.Client(), server.URL+"/missing", dir, nil); err == nil {
		t.Fatal("404 accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = Download(ctx, server.Client(), server.URL, dir, nil); err == nil {
		t.Fatal("cancel accepted")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("leftovers: %v %v", entries, err)
	}
}
func TestCompareVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{{"1.2.3", "1.2.10", -1}, {"v2.0", "2.0", 0}, {"1.0", "1.0-beta", 1}, {"1.0.0", "1", 0}, {"2024.11.01", "2024.9.30", 1}, {"1.0-rc2", "1.0-rc10", 1}, {"99999999999999999999", "1", 1}} {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("%s %s: %d", tc.a, tc.b, got)
		}
	}
}

func TestCheckZsyncRedirectRelativeURL(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app")
	if err := os.WriteFile(file, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	headerURL := "app"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dl/f.zsync":
			http.Redirect(w, r, "/storage/blob1?sig=abc", http.StatusFound)
		case "/storage/blob1":
			fmt.Fprintf(w, "Filename: app\nURL: %s\nSHA-1: %s\nLength: 5\n\n", headerURL, strings.Repeat("a", 40))
		case "/dl/app":
			http.Redirect(w, r, "/storage/blob2?sig=def", http.StatusFound)
		case "/storage/blob2":
			http.ServeContent(w, r, "app", time.Time{}, strings.NewReader("app"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	zsyncURL := server.URL + "/dl/f.zsync"
	result, err := CheckZsync(context.Background(), server.Client(), zsyncURL, Current{Path: file})
	if err != nil {
		t.Fatal(err)
	}
	if result.URL != server.URL+"/dl/app" || result.ZsyncURL != zsyncURL {
		t.Fatalf("result: %+v", result)
	}
	headerURL = "https://example.com/absolute.AppImage?x=1"
	result, err = CheckZsync(context.Background(), server.Client(), zsyncURL, Current{Path: file})
	if err != nil {
		t.Fatal(err)
	}
	if result.URL != headerURL {
		t.Fatalf("absolute URL: got %q, want %q", result.URL, headerURL)
	}
}
