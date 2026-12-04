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
)

func TestReleaseParse(t *testing.T) {
	for _, tc := range []struct{ input, kind string }{{"gh-releases-zsync|a|b|latest|*.zsync", "gh-releases-zsync"}, {"github|a|b|", "github"}, {"gitlab|host|a/b|", "gitlab"}, {"forgejo|host|a|b|", "forgejo"}} {
		s, err := Parse(tc.input)
		if err != nil || s.Kind() != tc.kind {
			t.Fatalf("%s: %v", tc.input, err)
		}
	}
	for _, input := range []string{"github|a|b", "github||b|x", "gitlab||a|x", "forgejo|h|a||x", "gh-releases-zsync|a|b|x|", "pling-v1-zsync|x"} {
		if _, err := Parse(input); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", input, err)
		}
	}
}
func TestReleaseAssets(t *testing.T) {
	assets := []asset{{Name: "App-x86_64.AppImage"}, {Name: "App-aarch64.AppImage"}, {Name: "App.AppImage.zsync"}}
	for _, tc := range []struct{ pattern, arch, name string }{{"*.appimage", "aarch64", "App-aarch64.AppImage"}, {"*.AppImage*", "", "App-x86_64.AppImage"}, {"*.zsync", "", "App.AppImage.zsync"}} {
		a, err := matchAsset(assets, tc.pattern, tc.arch)
		if err != nil || a.Name != tc.name {
			t.Fatalf("%+v %v", a, err)
		}
	}
	if _, err := matchAsset(assets, "none", ""); err == nil {
		t.Fatal("expected no match")
	}
	if _, err := matchAsset(assets, "[", ""); err == nil {
		t.Fatal("expected bad pattern")
	}
	file := filepath.Join(t.TempDir(), "app")
	if err := os.WriteFile(file, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	_, hash, err := FileHashes(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cur       Current
		a         asset
		tag       string
		available bool
	}{{Current{Path: file}, asset{SHA256: hash}, "1", false}, {Current{Path: file}, asset{SHA256: "bad"}, "1", true}, {Current{Version: "2"}, asset{}, "1", false}, {Current{Version: "1"}, asset{}, "2", true}, {Current{}, asset{ID: "new"}, "1", false}, {Current{Marker: "old"}, asset{ID: "new"}, "1", true}} {
		r, err := decide(tc.cur, tc.tag, tc.a)
		if err != nil || r.Available != tc.available {
			t.Fatalf("%+v %v", r, err)
		}
	}
}
func TestReleaseServers(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app")
	data := []byte("local")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(data)
	hash := hex.EncodeToString(sum[:])
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/"):
			if r.Header.Get("User-Agent") != UserAgent || r.Header.Get("Accept") != "application/vnd.github+json" || r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" {
				t.Error("missing github headers")
			}
			if r.Header.Get("Authorization") != os.Getenv("EXPECTED_AUTH") {
				t.Error("authorization mismatch")
			}
			if strings.Contains(r.RequestURI, "missing") {
				http.NotFound(w, r)
				return
			}
			if strings.Contains(r.RequestURI, "tags/") && !strings.Contains(r.RequestURI, "v1%2Ftest") {
				t.Errorf("tag not escaped: %s", r.RequestURI)
			}
			release := fmt.Sprintf(`{"tag_name":"v2","assets":[{"id":12,"name":"app.AppImage","browser_download_url":"%s/app","size":5},{"id":13,"name":"app.zsync","browser_download_url":"%s/dir/app.zsync"}]}`, server.URL, server.URL)
			if r.URL.RawQuery != "" {
				fmt.Fprint(w, `[{"draft":true},`+release+`]`)
			} else {
				fmt.Fprint(w, release)
			}
		case r.URL.Path == "/dir/app.zsync":
			fmt.Fprintf(w, "Filename: app\nURL: app\nSHA-1: %s\n\n", hash)
		case strings.HasPrefix(r.URL.Path, "/api/v4/"):
			if !strings.Contains(r.RequestURI, "group%2Fsub%2Fapp") {
				t.Errorf("project not escaped: %s", r.RequestURI)
			}
			fmt.Fprint(w, `{"tag_name":"v2","assets":{"links":[{"name":"app.AppImage","url":"fallback","direct_asset_url":"direct"}]}}`)
		case strings.HasPrefix(r.URL.Path, "/api/v1/"):
			fmt.Fprint(w, `{"tag_name":"v2","assets":[{"id":42,"name":"app.AppImage","browser_download_url":"url"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	old := githubAPI
	githubAPI = server.URL
	t.Cleanup(func() { githubAPI = old })
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("EXPECTED_AUTH", "")
	for _, tag := range []string{"latest", "v1/test", "latest-pre", "latest-all"} {
		got, _, err := githubRelease(context.Background(), server.Client(), "a", "b", tag)
		if err != nil || got != "v2" {
			t.Fatalf("%s: %s %v", tag, got, err)
		}
	}
	t.Setenv("GITHUB_TOKEN", "secret")
	t.Setenv("EXPECTED_AUTH", "Bearer secret")
	if _, _, err := githubRelease(context.Background(), server.Client(), "a", "b", "latest"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := githubRelease(context.Background(), server.Client(), "a", "missing", "latest"); err == nil || !strings.Contains(err.Error(), "github") {
		t.Fatalf("%v", err)
	}
	for _, tc := range []struct {
		source      Source
		cur         Current
		marker, url string
	}{{ghZsyncSource{"a", "b", "latest", "*.zsync"}, Current{Path: file}, hash, server.URL + "/dir/app"}, {githubSource{"a", "b", "*.AppImage"}, Current{}, "12", server.URL + "/app"}, {gitlabSource{server.URL, "group/sub/app", "*.AppImage"}, Current{}, "direct", "direct"}, {forgejoSource{server.URL, "a", "b", "*.AppImage"}, Current{}, "42", "url"}} {
		r, err := tc.source.Check(context.Background(), server.Client(), tc.cur)
		if err != nil || r.Marker != tc.marker || r.URL != tc.url || r.Version != "v2" || r.Available {
			t.Fatalf("%s: %+v %v", tc.source.Kind(), r, err)
		}
	}
}

func TestDirectZsyncSibling(t *testing.T) {
	data := []byte("local")
	file := filepath.Join(t.TempDir(), "app")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(data)
	hash := hex.EncodeToString(sum[:])
	remote := hash
	missing := false
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/"), strings.HasPrefix(r.URL.Path, "/api/v1/"):
			fmt.Fprintf(w, `{"tag_name":"v2","assets":[{"id":42,"name":"App-x86_64.AppImage","browser_download_url":"%s/app","size":123,"digest":"sha256:abcdef"},{"id":43,"name":"app-x86_64.appimage.ZSYNC","browser_download_url":"%s/app.zsync"}]}`, server.URL, server.URL)
		case r.URL.Path == "/app.zsync":
			if missing {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, "Filename: other\nURL: other\nSHA-1: %s\nLength: 5\n\n", remote)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	old := githubAPI
	githubAPI = server.URL
	t.Cleanup(func() { githubAPI = old })
	github := githubSource{"a", "b", "*.AppImage"}
	for _, tc := range []struct {
		name, hash string
		available  bool
	}{{"equal", hash, false}, {"different", strings.Repeat("a", 40), true}} {
		t.Run(tc.name, func(t *testing.T) {
			remote = tc.hash
			r, err := github.Check(context.Background(), server.Client(), Current{Path: file})
			if err != nil || r.Available != tc.available || r.URL != server.URL+"/app" || r.SHA1 != tc.hash || r.Marker != tc.hash || r.ZsyncURL != server.URL+"/app.zsync" || r.Version != "v2" || r.FileName != "App-x86_64.AppImage" || r.Size != 123 || r.SHA256 != "abcdef" {
				t.Fatalf("%+v %v", r, err)
			}
		})
	}
	remote = hash
	forgejo := forgejoSource{server.URL, "a", "b", "*.AppImage"}
	r, err := forgejo.Check(context.Background(), server.Client(), Current{Path: file})
	if err != nil || r.Available || r.URL != server.URL+"/app" || r.SHA1 != hash || r.ZsyncURL != server.URL+"/app.zsync" || r.Version != "v2" {
		t.Fatalf("%+v %v", r, err)
	}
	missing = true
	r, err = github.Check(context.Background(), server.Client(), Current{Path: file})
	if err != nil || !r.Available || r.ZsyncURL != "" || r.Marker != "42" {
		t.Fatalf("fallback: %+v %v", r, err)
	}
}
