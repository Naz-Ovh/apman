package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

type App struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Version        string    `json:"version"`
	Arch           string    `json:"arch"`
	Path           string    `json:"path"`
	DesktopFile    string    `json:"desktop_file"`
	IconFile       string    `json:"icon_file"`
	BinLink        string    `json:"bin_link,omitempty"`
	UpdateInfo     string    `json:"update_info"`
	UpdateInfoUser bool      `json:"update_info_user"`
	UpdateMarker   string    `json:"update_marker"`
	InstalledAt    time.Time `json:"installed_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type DB struct {
	Path string
	Apps []App
}

func Load(path string) (*DB, error) {
	d := &DB{Path: path}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return d, nil
		}
		return nil, fmt.Errorf("read app database %q: %w", path, err)
	}
	var data struct {
		Version int   `json:"version"`
		Apps    []App `json:"apps"`
	}
	if err := json.Unmarshal(b, &data); err != nil {
		return nil, fmt.Errorf("decode app database %q: %w", path, err)
	}
	if data.Version != 1 {
		return nil, fmt.Errorf("unsupported app database version %d", data.Version)
	}
	d.Apps = data.Apps
	return d, nil
}

func (d *DB) Save() error {
	return writeJSONAtomic(d.Path, struct {
		Version int   `json:"version"`
		Apps    []App `json:"apps"`
	}{Version: 1, Apps: d.Apps})
}

func (d *DB) Get(id string) (App, bool) {
	for _, a := range d.Apps {
		if a.ID == id {
			return a, true
		}
	}
	return App{}, false
}

func (d *DB) Put(a App) {
	for i := range d.Apps {
		if d.Apps[i].ID == a.ID {
			d.Apps[i] = a
			return
		}
	}
	d.Apps = append(d.Apps, a)
}

func (d *DB) Remove(id string) bool {
	for i := range d.Apps {
		if d.Apps[i].ID == id {
			d.Apps = append(d.Apps[:i], d.Apps[i+1:]...)
			return true
		}
	}
	return false
}

func (d *DB) List() []App {
	apps := append([]App(nil), d.Apps...)
	sort.Slice(apps, func(i, j int) bool {
		left, right := strings.ToLower(apps[i].Name), strings.ToLower(apps[j].Name)
		if left != right {
			return left < right
		}
		return apps[i].ID < apps[j].ID
	})
	return apps
}

func (d *DB) FindByPath(path string) (App, bool) {
	want := filepath.Clean(path)
	for _, a := range d.Apps {
		if filepath.Clean(a.Path) == want {
			return a, true
		}
	}
	return App{}, false
}

func Slugify(name string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			hyphen = false
		} else if b.Len() > 0 && !hyphen {
			b.WriteByte('-')
			hyphen = true
		}
	}
	result := strings.Trim(b.String(), "-")
	if result == "" {
		return "app"
	}
	return result
}

func (d *DB) UniqueID(name string) string {
	base := Slugify(name)
	if _, exists := d.Get(base); !exists {
		return base
	}
	for n := 2; ; n++ {
		id := fmt.Sprintf("%s-%d", base, n)
		if _, exists := d.Get(id); !exists {
			return id
		}
	}
}
