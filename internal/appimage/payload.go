package appimage

import (
	"bytes"
	"io/fs"
	"path"
	"strings"

	"apman.naz.ovh/internal/desktopentry"
	"apman.naz.ovh/internal/squashfs"
)

func readPayload(info *Info, fsys *squashfs.FS) error {
	entries, err := fsys.ReadDir(".")
	if err != nil {
		return err
	}
	iconName := ""
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".desktop") {
			continue
		}
		stat, e := fs.Stat(fsys, name)
		if e != nil || !stat.Mode().IsRegular() {
			continue
		}
		if stat.Size() > 1<<20 {
			break
		}
		data, e := fsys.ReadFile(name)
		if e != nil {
			break
		}
		info.DesktopName = name
		info.DesktopFile = data
		if desktop, e := desktopentry.Parse(data); e == nil {
			if name, _ := desktop.Get(desktopentry.MainGroup, "Name"); name != "" {
				info.Name = name
			}
			info.Version, _ = desktop.Get(desktopentry.MainGroup, "X-AppImage-Version")
			info.Version = strings.TrimSpace(info.Version)
			iconName, _ = desktop.Get(desktopentry.MainGroup, "Icon")
		}
		break
	}
	candidates := []string{".DirIcon"}
	if iconName != "" {
		iconName = path.Base(iconName)
		ext := path.Ext(iconName)
		if ext == ".png" || ext == ".svg" || ext == ".xpm" {
			iconName = strings.TrimSuffix(iconName, ext)
		}
		if iconName != "" && iconName != "." {
			candidates = append(candidates, iconName+".svg", iconName+".png", "usr/share/icons/hicolor/scalable/apps/"+iconName+".svg")
			for _, size := range []string{"512x512", "256x256", "128x128", "64x64", "48x48"} {
				candidates = append(candidates, "usr/share/icons/hicolor/"+size+"/apps/"+iconName+".png")
			}
		}
	}
	for _, candidate := range candidates {
		stat, e := fs.Stat(fsys, candidate)
		if e != nil || !stat.Mode().IsRegular() || stat.Size() > 16<<20 {
			continue
		}
		data, e := fsys.ReadFile(candidate)
		if e != nil {
			continue
		}
		ext := ""
		if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
			ext = ".png"
		} else {
			prefix := data
			if len(prefix) > 1024 {
				prefix = prefix[:1024]
			}
			if bytes.Contains(bytes.ToLower(prefix), []byte("<svg")) {
				ext = ".svg"
			}
		}
		if ext != "" {
			info.Icon = data
			info.IconExt = ext
			break
		}
	}
	return nil
}
