package store

import (
	"fmt"
	"os"
	"path/filepath"
)

type Paths struct {
	AppsDir    string
	DataDir    string
	IconsDir   string
	BinDir     string
	DBFile     string
	DesktopDir string
	ConfigFile string
	CacheDir   string
}

func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	dataHome := xdgHome("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	configHome := xdgHome("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	cacheHome := xdgHome("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	dataDir := preferredPath(filepath.Join(dataHome, "apman"), filepath.Join(dataHome, "easy-appimage"), "apps.json")
	configDir := preferredPath(filepath.Join(configHome, "apman"), filepath.Join(configHome, "easy-appimage"), "config.json")
	return Paths{
		AppsDir:    filepath.Join(dataDir, "apps"),
		DataDir:    dataDir,
		IconsDir:   filepath.Join(dataDir, "icons"),
		BinDir:     filepath.Join(home, ".local", "bin"),
		DBFile:     filepath.Join(dataDir, "apps.json"),
		DesktopDir: filepath.Join(dataHome, "applications"),
		ConfigFile: filepath.Join(configDir, "config.json"),
		CacheDir:   filepath.Join(cacheHome, "apman"),
	}, nil
}

// Keep using existing installations in place, including their recorded icon paths.
// A new installation takes precedence when both locations exist.
func preferredPath(current, legacy, marker string) string {
	if _, err := os.Stat(filepath.Join(current, marker)); err == nil || !os.IsNotExist(err) {
		return current
	}
	if _, err := os.Stat(filepath.Join(legacy, marker)); err == nil || !os.IsNotExist(err) {
		return legacy
	}
	return current
}

func xdgHome(key, fallback string) string {
	value := os.Getenv(key)
	if filepath.IsAbs(value) {
		return value
	}
	return fallback
}

func (p Paths) EnsureDirs() error {
	dirs := []string{p.AppsDir, p.DataDir, p.IconsDir, p.DesktopDir, p.CacheDir, filepath.Dir(p.ConfigFile)}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create directory %q: %w", dir, err)
		}
	}
	return nil
}
