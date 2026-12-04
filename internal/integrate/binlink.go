package integrate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"apman.naz.ovh/internal/desktopentry"
	"apman.naz.ovh/internal/store"
)

var genericExecNames = map[string]bool{
	"env":           true,
	"sh":            true,
	"bash":          true,
	"zsh":           true,
	"fish":          true,
	"apprun":        true,
	"python":        true,
	"python3":       true,
	"java":          true,
	"node":          true,
	"flatpak-spawn": true,
}

// ValidateBinName checks and normalizes a CLI command name for symlink creation.
func ValidateBinName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", errors.New("command name cannot be empty")
	}
	if trimmed == "." || trimmed == ".." || strings.ContainsAny(trimmed, `/\`) {
		return "", fmt.Errorf("invalid command name %q", trimmed)
	}
	for _, r := range trimmed {
		if !isBinNameRune(r) {
			return "", fmt.Errorf("invalid character %q in command name %q (allowed: letters, digits, ., _, +, -)", r, trimmed)
		}
	}
	return trimmed, nil
}

func isBinNameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '+' || r == '-'
}

func sanitizeBinName(raw string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '+' {
			b.WriteRune(r)
			hyphen = false
		} else if b.Len() > 0 && !hyphen {
			b.WriteByte('-')
			hyphen = true
		}
	}
	return strings.Trim(b.String(), ".-")
}

// SuggestBinName proposes a CLI command name from the AppImage's Exec line or app name.
func SuggestBinName(appName string, desktopFile []byte) string {
	if len(desktopFile) > 0 {
		if entry, err := desktopentry.Parse(desktopFile); err == nil {
			if execLine, ok := entry.Get(desktopentry.MainGroup, "Exec"); ok {
				if args := desktopentry.SplitExec(execLine); len(args) > 0 {
					base := filepath.Base(args[0])
					for _, suffix := range []string{".appimage", ".sh"} {
						if len(base) > len(suffix) && strings.EqualFold(base[len(base)-len(suffix):], suffix) {
							base = base[:len(base)-len(suffix)]
							break
						}
					}
					candidate := sanitizeBinName(base)
					if candidate != "" && !genericExecNames[candidate] {
						if valid, err := ValidateBinName(candidate); err == nil {
							return valid
						}
					}
				}
			}
		}
	}
	return store.Slugify(appName)
}

// IsBinDirInPATH reports whether binDir appears in the current process PATH.
func IsBinDirInPATH(binDir string) bool {
	if binDir == "" {
		return false
	}
	want := filepath.Clean(binDir)
	home, _ := os.UserHomeDir()
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if entry == "" {
			continue
		}
		if home != "" && strings.HasPrefix(entry, "~/") {
			entry = filepath.Join(home, entry[2:])
		}
		if filepath.Clean(entry) == want {
			return true
		}
	}
	return false
}

func resolveBinLinkTarget(binDir, name, existingTarget string) (string, error) {
	if binDir == "" {
		return "", errors.New("bin directory is not configured")
	}
	binName, err := ValidateBinName(name)
	if err != nil {
		return "", err
	}
	linkPath := filepath.Join(binDir, binName)
	info, err := os.Lstat(linkPath)
	if err == nil {
		if existingTarget != "" && info.Mode()&os.ModeSymlink != 0 {
			if target, readErr := os.Readlink(linkPath); readErr == nil && filepath.Clean(target) == filepath.Clean(existingTarget) {
				return linkPath, nil
			}
		}
		return "", fmt.Errorf("command %q already exists at %s", binName, linkPath)
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	return linkPath, nil
}

func createOwnedBinLink(linkPath, appPath string) (bool, error) {
	info, err := os.Lstat(linkPath)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if target, readErr := os.Readlink(linkPath); readErr == nil && filepath.Clean(target) == filepath.Clean(appPath) {
				return false, nil
			}
		}
		return false, fmt.Errorf("command %q already exists at %s", filepath.Base(linkPath), linkPath)
	}
	if !os.IsNotExist(err) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		return false, err
	}
	if err := os.Symlink(appPath, linkPath); err != nil {
		return false, err
	}
	return true, nil
}

func removeOwnedBinLink(linkPath, appPath string) error {
	if linkPath == "" {
		return nil
	}
	info, err := os.Lstat(linkPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	target, err := os.Readlink(linkPath)
	if err != nil {
		return err
	}
	if filepath.Clean(target) != filepath.Clean(appPath) {
		return nil
	}
	return removeIfExists(linkPath)
}

// SetBinLink creates, updates, or removes the ~/.local/bin symlink for an installed app.
func (m *Manager) SetBinLink(id, name string) (store.App, error) {
	a, err := m.get(id)
	if err != nil {
		return a, err
	}
	old := a
	name = strings.TrimSpace(name)
	if name == "" {
		if err := removeOwnedBinLink(a.BinLink, a.Path); err != nil {
			return a, err
		}
		a.BinLink = ""
		m.DB.Put(a)
		if err := m.DB.Save(); err != nil {
			m.DB.Put(old)
			return a, err
		}
		return a, nil
	}

	newLink, err := resolveBinLinkTarget(m.Paths.BinDir, name, a.Path)
	if err != nil {
		return a, err
	}
	created, err := createOwnedBinLink(newLink, a.Path)
	if err != nil {
		return a, err
	}
	a.BinLink = newLink
	m.DB.Put(a)
	if err := m.DB.Save(); err != nil {
		if created {
			_ = removeOwnedBinLink(newLink, a.Path)
		}
		m.DB.Put(old)
		return a, err
	}
	if old.BinLink != "" && filepath.Clean(old.BinLink) != filepath.Clean(newLink) {
		_ = removeOwnedBinLink(old.BinLink, a.Path)
	}
	return a, nil
}
