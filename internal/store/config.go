package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	AppsDir             string `json:"apps_dir,omitempty"`
	KeepOldVersions     bool   `json:"keep_old_versions"`
	CheckOnStartup      bool   `json:"check_on_startup"`
	FileHandlerPrompted bool   `json:"file_handler_prompted,omitempty"`
}

func DefaultConfig() Config { return Config{CheckOnStartup: true} }

func LoadConfig(path string) (Config, error) {
	c := DefaultConfig()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("decode config %q: %w", path, err)
	}
	return c, nil
}

func SaveConfig(path string, c Config) error {
	return writeJSONAtomic(path, c)
}

func (c Config) Apply(p Paths) Paths {
	if c.AppsDir == "" {
		return p
	}
	appsDir := c.AppsDir
	if strings.HasPrefix(appsDir, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			appsDir = filepath.Join(home, appsDir[2:])
		}
	}
	p.AppsDir = appsDir
	return p
}

func writeJSONAtomic(path string, value any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %q: %w", dir, err)
	}
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode JSON: %w", err)
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return fmt.Errorf("write temporary file %q: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename %q to %q: %w", tmp, path, err)
	}
	return nil
}
