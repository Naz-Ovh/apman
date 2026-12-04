package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func setPathEnv(t *testing.T, home, data, config, cache string) {
	t.Helper()
	t.Setenv("HOME", home)
	for key, value := range map[string]string{"XDG_DATA_HOME": data, "XDG_CONFIG_HOME": config, "XDG_CACHE_HOME": cache} {
		if value == "<unset>" {
			t.Setenv(key, "")
		} else {
			t.Setenv(key, value)
		}
	}
}

func TestDefaultPaths(t *testing.T) {
	home := t.TempDir()
	setPathEnv(t, home, "<unset>", "<unset>", "<unset>")
	p, err := DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	if p.AppsDir != filepath.Join(home, ".local/share/apman/apps") || p.DataDir != filepath.Join(home, ".local/share/apman") || p.BinDir != filepath.Join(home, ".local/bin") || p.DesktopDir != filepath.Join(home, ".local/share/applications") || p.ConfigFile != filepath.Join(home, ".config/apman/config.json") || p.CacheDir != filepath.Join(home, ".cache/apman") {
		t.Fatalf("unexpected paths: %+v", p)
	}

	data, config, cache := filepath.Join(home, "xdg-data"), filepath.Join(home, "xdg-config"), filepath.Join(home, "xdg-cache")
	setPathEnv(t, home, data, config, cache)
	p, err = DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	if p.AppsDir != filepath.Join(data, "apman/apps") || p.DataDir != filepath.Join(data, "apman") || p.ConfigFile != filepath.Join(config, "apman/config.json") || p.CacheDir != filepath.Join(cache, "apman") {
		t.Fatalf("absolute XDG paths ignored: %+v", p)
	}

	setPathEnv(t, home, "relative-data", "relative-config", "relative-cache")
	p, err = DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	if p.DataDir != filepath.Join(home, ".local/share/apman") || p.ConfigFile != filepath.Join(home, ".config/apman/config.json") || p.CacheDir != filepath.Join(home, ".cache/apman") {
		t.Fatalf("relative XDG paths were not ignored: %+v", p)
	}
}

func TestDefaultPathsLegacyAndPrecedence(t *testing.T) {
	home := t.TempDir()
	setPathEnv(t, home, "<unset>", "<unset>", "<unset>")
	data := filepath.Join(home, ".local/share")
	config := filepath.Join(home, ".config")
	for _, file := range []string{filepath.Join(data, "easy-appimage/apps.json"), filepath.Join(config, "easy-appimage/config.json")} {
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	p, err := DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	if p.DataDir != filepath.Join(data, "easy-appimage") || p.ConfigFile != filepath.Join(config, "easy-appimage/config.json") {
		t.Fatalf("legacy paths not selected: %+v", p)
	}
	for _, file := range []string{filepath.Join(data, "apman/apps.json"), filepath.Join(config, "apman/config.json")} {
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	p, err = DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	if p.DataDir != filepath.Join(data, "apman") || p.ConfigFile != filepath.Join(config, "apman/config.json") {
		t.Fatalf("new paths should take precedence: %+v", p)
	}
}

func TestEnsureDirs(t *testing.T) {
	root := t.TempDir()
	p := Paths{AppsDir: filepath.Join(root, "apps"), DataDir: filepath.Join(root, "data"), IconsDir: filepath.Join(root, "data/icons"), DesktopDir: filepath.Join(root, "desktop"), ConfigFile: filepath.Join(root, "config/config.json"), CacheDir: filepath.Join(root, "cache")}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{p.AppsDir, p.DataDir, p.IconsDir, p.DesktopDir, filepath.Dir(p.ConfigFile), p.CacheDir} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("directory %q missing: %v", dir, err)
		}
	}
}

func TestConfig(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config/config.json")
	c, err := LoadConfig(path)
	if err != nil || c != DefaultConfig() {
		t.Fatalf("missing config: %+v, %v", c, err)
	}
	want := Config{AppsDir: filepath.Join(root, "Apps"), KeepOldVersions: true, CheckOnStartup: false}
	if err := SaveConfig(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(path)
	if err != nil || got != want {
		t.Fatalf("round trip: %+v, %v", got, err)
	}
	if err := os.WriteFile(path, []byte(`{"keep_old_versions":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = LoadConfig(path)
	if err != nil || !got.CheckOnStartup || !got.KeepOldVersions {
		t.Fatalf("partial config defaults: %+v, %v", got, err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := Config{AppsDir: "~/Apps"}.Apply(Paths{AppsDir: "original"})
	if p.AppsDir != filepath.Join(home, "Apps") {
		t.Fatalf("Apply path=%q", p.AppsDir)
	}
}

func TestDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db/apps.json")
	d, err := Load(path)
	if err != nil || d.Path != path || len(d.Apps) != 0 {
		t.Fatalf("missing DB: %+v, %v", d, err)
	}
	d.Put(App{ID: "z", Name: "zebra", Path: "/apps/z.AppImage"})
	d.Put(App{ID: "b", Name: "Beta", Path: "/apps/b.AppImage"})
	d.Put(App{ID: "a", Name: "beta", Path: "/apps/a.AppImage"})
	d.Put(App{ID: "b", Name: "Bravo", Path: "/apps/b2.AppImage"})
	if a, ok := d.Get("b"); !ok || a.Name != "Bravo" {
		t.Fatalf("Get=%+v,%v", a, ok)
	}
	list := d.List()
	ids := []string{list[0].ID, list[1].ID, list[2].ID}
	if !reflect.DeepEqual(ids, []string{"a", "b", "z"}) {
		t.Fatalf("List order=%v", ids)
	}
	list[0].Name = "changed"
	if a, _ := d.Get("a"); a.Name != "beta" {
		t.Fatal("List exposed internal slice")
	}
	if a, ok := d.FindByPath("/apps/./b2.AppImage"); !ok || a.ID != "b" {
		t.Fatalf("FindByPath=%+v,%v", a, ok)
	}
	if !d.Remove("z") || d.Remove("z") {
		t.Fatal("Remove result incorrect")
	}
	if err := d.Save(); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil || !reflect.DeepEqual(loaded.Apps, d.Apps) {
		t.Fatalf("DB round trip: %+v, %v", loaded, err)
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"version":2,"apps":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad); err == nil {
		t.Fatal("expected unsupported version error")
	}
}

func TestSlugifyAndUniqueID(t *testing.T) {
	cases := map[string]string{"Visual Studio Code!": "visual-studio-code", "Ünïcode App": "ünïcode-app", "  --  ": "app", "GIMP 2.10": "gimp-2-10"}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q)=%q want %q", in, got, want)
		}
	}
	d := &DB{Apps: []App{{ID: "visual-studio-code"}, {ID: "visual-studio-code-2"}}}
	if got := d.UniqueID("Visual Studio Code"); got != "visual-studio-code-3" {
		t.Fatalf("UniqueID=%q", got)
	}
}
