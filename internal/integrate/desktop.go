package integrate

import (
	"os"
	"path/filepath"
	"strings"

	"apman.naz.ovh/internal/appimage"
	"apman.naz.ovh/internal/desktopentry"
	"apman.naz.ovh/internal/store"
)

func removeIfExists(path string) error {
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func (m *Manager) writeIntegration(app *store.App, info *appimage.Info) error {
	if info.Icon != nil {
		p := filepath.Join(m.Paths.IconsDir, app.ID+info.IconExt)
		if err := writeAtomic(p, info.Icon); err != nil {
			return err
		}
		app.IconFile = p
	}
	for _, ext := range []string{".png", ".svg"} {
		p := filepath.Join(m.Paths.IconsDir, app.ID+ext)
		if info.Icon == nil || p != app.IconFile {
			if err := removeIfExists(p); err != nil {
				return err
			}
		}
	}
	if info.Icon == nil {
		app.IconFile = ""
	}
	var entry *desktopentry.Entry
	if info.DesktopFile != nil {
		entry, _ = desktopentry.Parse(info.DesktopFile)
	}
	if entry == nil {
		entry = desktopentry.New()
		entry.Set(desktopentry.MainGroup, "Type", "Application")
		entry.Set(desktopentry.MainGroup, "Name", app.Name)
		entry.Set(desktopentry.MainGroup, "Terminal", "false")
	}
	groups := entry.Groups()
	for _, group := range groups {
		if group == desktopentry.MainGroup || strings.HasPrefix(group, "Desktop Action ") {
			if old, ok := entry.Get(group, "Exec"); ok {
				entry.Set(group, "Exec", desktopentry.RewriteExec(old, app.Path))
			}
		}
	}
	if _, ok := entry.Get(desktopentry.MainGroup, "Exec"); !ok {
		entry.Set(desktopentry.MainGroup, "Exec", desktopentry.RewriteExec("", app.Path))
	}
	entry.Set(desktopentry.MainGroup, "TryExec", app.Path)
	if app.IconFile != "" {
		entry.Set(desktopentry.MainGroup, "Icon", app.IconFile)
	} else {
		entry.Delete(desktopentry.MainGroup, "Icon")
	}
	if app.Version != "" {
		entry.Set(desktopentry.MainGroup, "X-AppImage-Version", app.Version)
	} else {
		entry.Delete(desktopentry.MainGroup, "X-AppImage-Version")
	}
	entry.Set(desktopentry.MainGroup, "X-Apman-ID", app.ID)
	entry.Delete(desktopentry.MainGroup, "X-EasyAppImage-ID")
	entry.Delete(desktopentry.MainGroup, "DBusActivatable")
	p := filepath.Join(m.Paths.DesktopDir, "apman-"+app.ID+".desktop")
	if app.DesktopFile != "" {
		p = app.DesktopFile
	}
	if err := writeAtomic(p, entry.Bytes()); err != nil {
		return err
	}
	app.DesktopFile = p
	return nil
}
