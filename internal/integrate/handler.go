package integrate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"apman.naz.ovh/assets/brand"
	"apman.naz.ovh/internal/desktopentry"
)

const ApmanDesktopFilename = "apman.desktop"

var AppImageMIMETypes = []string{
	"application/vnd.appimage",
	"application/x-iso9660-appimage",
	"application/x-appimage",
}

// HandlerDesktopPath returns the path to the apman file-handler desktop entry.
func (m *Manager) HandlerDesktopPath() string {
	return filepath.Join(m.Paths.DesktopDir, ApmanDesktopFilename)
}

// HandlerIconPath returns the path to the installed apman desktop entry icon.
func (m *Manager) HandlerIconPath() string {
	return filepath.Join(m.Paths.IconsDir, "apman.svg")
}

// IsFileHandlerRegistered reports whether apman.desktop is installed and claims AppImage MIME types.
func (m *Manager) IsFileHandlerRegistered() bool {
	data, err := os.ReadFile(m.HandlerDesktopPath())
	if err != nil {
		return false
	}
	entry, err := desktopentry.Parse(data)
	if err != nil {
		return false
	}
	handler, _ := entry.Get(desktopentry.MainGroup, "X-Apman-Handler")
	mimeType, _ := entry.Get(desktopentry.MainGroup, "MimeType")
	return strings.EqualFold(handler, "true") && strings.Contains(mimeType, "application/vnd.appimage")
}

// RegisterFileHandler writes apman.desktop and sets apman as the default handler for AppImages.
func (m *Manager) RegisterFileHandler(execPath string) error {
	if execPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		execPath = exe
	}
	if err := os.MkdirAll(m.Paths.DesktopDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(m.Paths.IconsDir, 0o755); err != nil {
		return err
	}
	if err := writeAtomic(m.HandlerIconPath(), brand.IconSVG); err != nil {
		return err
	}

	entry := desktopentry.New()
	entry.Set(desktopentry.MainGroup, "Type", "Application")
	entry.Set(desktopentry.MainGroup, "Name", "apman")
	entry.Set(desktopentry.MainGroup, "Comment", "Native Linux AppImage manager")
	entry.Set(desktopentry.MainGroup, "Exec", desktopentry.RewriteExec("apman %U", execPath))
	entry.Set(desktopentry.MainGroup, "Icon", m.HandlerIconPath())
	entry.Set(desktopentry.MainGroup, "Terminal", "false")
	entry.Set(desktopentry.MainGroup, "Categories", "Utility;")
	entry.Set(desktopentry.MainGroup, "StartupNotify", "true")
	entry.Set(desktopentry.MainGroup, "MimeType", strings.Join(AppImageMIMETypes, ";")+";")
	entry.Set(desktopentry.MainGroup, "Keywords", "AppImage;")
	entry.Set(desktopentry.MainGroup, "X-Apman-Handler", "true")

	if err := writeAtomic(m.HandlerDesktopPath(), entry.Bytes()); err != nil {
		return err
	}
	m.refresh()
	m.setMimeDefaults()
	return nil
}

// UnregisterFileHandler removes apman.desktop and its icon and refreshes the desktop database.
func (m *Manager) UnregisterFileHandler() error {
	if err := removeIfExists(m.HandlerDesktopPath()); err != nil {
		return err
	}
	if err := removeIfExists(m.HandlerIconPath()); err != nil {
		return err
	}
	m.refresh()
	return nil
}

func (m *Manager) setMimeDefaults() {
	if m.SetMimeDefault != nil {
		m.SetMimeDefault(ApmanDesktopFilename, append([]string(nil), AppImageMIMETypes...))
		return
	}
	if p, err := exec.LookPath("xdg-mime"); err == nil {
		args := append([]string{"default", ApmanDesktopFilename}, AppImageMIMETypes...)
		_ = exec.Command(p, args...).Run()
	}
}
