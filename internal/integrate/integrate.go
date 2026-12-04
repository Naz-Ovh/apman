package integrate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"apman.naz.ovh/internal/appimage"
	"apman.naz.ovh/internal/store"
)

type Manager struct {
	Paths       store.Paths
	Config      store.Config
	DB          *store.DB
	Now         func() time.Time
	RefreshMenu func(string)
}

func Open() (*Manager, error) {
	p, err := store.DefaultPaths()
	if err != nil {
		return nil, err
	}
	cfg, err := store.LoadConfig(p.ConfigFile)
	if err != nil {
		return nil, err
	}
	p = cfg.Apply(p)
	if err = p.EnsureDirs(); err != nil {
		return nil, err
	}
	db, err := store.Load(p.DBFile)
	if err != nil {
		return nil, err
	}
	return &Manager{Paths: p, Config: cfg, DB: db}, nil
}

type AlreadyInstalledError struct{ ID string }

func (e *AlreadyInstalledError) Error() string { return "already installed as " + e.ID }

type InstallOptions struct{ Move bool }

var ErrNotInstalled = errors.New("integrate: app not installed")

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}
func (m *Manager) refresh() {
	if m.RefreshMenu != nil {
		m.RefreshMenu(m.Paths.DesktopDir)
		return
	}
	if p, err := exec.LookPath("update-desktop-database"); err == nil {
		_ = exec.Command(p, m.Paths.DesktopDir).Run()
	}
}
func inspect(path string) (*appimage.Info, error) {
	info, err := appimage.Inspect(path)
	if err != nil && !errors.Is(err, appimage.ErrUnsupportedPayload) {
		return nil, err
	}
	return info, nil
}
func (m *Manager) Install(src string, opt InstallOptions) (app store.App, err error) {
	src, err = filepath.Abs(src)
	if err != nil {
		return app, err
	}
	info, err := inspect(src)
	if err != nil {
		return app, err
	}
	if a, ok := m.DB.FindByPath(src); ok {
		return app, &AlreadyInstalledError{a.ID}
	}
	for _, a := range m.DB.List() {
		if strings.EqualFold(a.Name, info.Name) {
			return app, &AlreadyInstalledError{a.ID}
		}
	}
	id := m.DB.UniqueID(info.Name)
	dest := filepath.Join(m.Paths.AppsDir, id+".AppImage")
	if _, e := os.Lstat(dest); e == nil {
		return app, fmt.Errorf("integrate: %s already exists", dest)
	} else if !os.IsNotExist(e) {
		return app, e
	}
	defer func() {
		if err != nil {
			if opt.Move {
				_ = os.Rename(dest, src)
			} else {
				_ = os.Remove(dest)
			}
			_ = os.Remove(filepath.Join(m.Paths.IconsDir, id+".png"))
			_ = os.Remove(filepath.Join(m.Paths.IconsDir, id+".svg"))
			_ = os.Remove(filepath.Join(m.Paths.DesktopDir, "apman-"+id+".desktop"))
		}
	}()
	if opt.Move {
		err = moveFile(src, dest)
	} else {
		err = copyFile(src, dest)
	}
	if err != nil {
		return app, err
	}
	if err = os.Chmod(dest, 0755); err != nil {
		return app, err
	}
	now := m.now()
	app = store.App{ID: id, Name: info.Name, Version: info.Version, Arch: info.Arch, Path: dest, UpdateInfo: info.UpdateInfo, InstalledAt: now, UpdatedAt: now}
	if err = m.writeIntegration(&app, info); err != nil {
		return app, err
	}
	m.DB.Put(app)
	if err = m.DB.Save(); err != nil {
		m.DB.Remove(id)
		return app, err
	}
	m.refresh()
	return app, nil
}
func (m *Manager) get(id string) (store.App, error) {
	a, ok := m.DB.Get(id)
	if !ok {
		return a, fmt.Errorf("%w: %s", ErrNotInstalled, id)
	}
	return a, nil
}
func (m *Manager) Remove(id string, keepFile bool) error {
	a, err := m.get(id)
	if err != nil {
		return err
	}
	for _, p := range []string{a.DesktopFile, a.IconFile} {
		if p != "" {
			if err = removeIfExists(p); err != nil {
				return err
			}
		}
	}
	if !keepFile {
		for _, p := range []string{a.Path, a.Path + ".old"} {
			if err = removeIfExists(p); err != nil {
				return err
			}
		}
	}
	m.DB.Remove(id)
	if err = m.DB.Save(); err != nil {
		m.DB.Put(a)
		return err
	}
	m.refresh()
	return nil
}
func (m *Manager) Replace(id, newFile string) (store.App, error) {
	a, err := m.get(id)
	if err != nil {
		return a, err
	}
	info, err := inspect(newFile)
	if err != nil {
		return a, err
	}
	if m.Config.KeepOldVersions {
		if err = os.Rename(a.Path, a.Path+".old"); err != nil {
			return a, err
		}
	}
	if err = moveFile(newFile, a.Path); err != nil {
		if m.Config.KeepOldVersions {
			_ = os.Rename(a.Path+".old", a.Path)
		}
		return a, err
	}
	if err = os.Chmod(a.Path, 0755); err != nil {
		return a, err
	}
	old := a
	a.Version = info.Version
	a.Arch = info.Arch
	a.UpdatedAt = m.now()
	if !a.UpdateInfoUser && info.UpdateInfo != "" {
		a.UpdateInfo = info.UpdateInfo
	}
	if err = m.writeIntegration(&a, info); err != nil {
		return a, err
	}
	m.DB.Put(a)
	if err = m.DB.Save(); err != nil {
		m.DB.Put(old)
		return a, err
	}
	m.refresh()
	return a, nil
}
func (m *Manager) SetUpdateInfo(id, info string) (store.App, error) {
	a, err := m.get(id)
	if err != nil {
		return a, err
	}
	old := a
	if info == "" {
		var i *appimage.Info
		i, err = inspect(a.Path)
		if err != nil {
			return a, err
		}
		a.UpdateInfo = i.UpdateInfo
		a.UpdateInfoUser = false
	} else {
		a.UpdateInfo = info
		a.UpdateInfoUser = true
	}
	a.UpdateMarker = ""
	m.DB.Put(a)
	if err = m.DB.Save(); err != nil {
		m.DB.Put(old)
		return a, err
	}
	return a, nil
}
func (m *Manager) SetMarker(id, marker string) error {
	a, err := m.get(id)
	if err != nil {
		return err
	}
	old := a
	a.UpdateMarker = marker
	m.DB.Put(a)
	if err = m.DB.Save(); err != nil {
		m.DB.Put(old)
	}
	return err
}
