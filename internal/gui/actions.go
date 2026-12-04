package gui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"apman.naz.ovh/internal/integrate"
	"apman.naz.ovh/internal/store"
	"apman.naz.ovh/internal/update"
	"apman.naz.ovh/internal/updater"
	"github.com/egoist/mygo/ui"
)

func (a *App) listAppsLocked() []store.App {
	var apps []store.App
	_ = a.upd.WithManager(func(m *integrate.Manager) error {
		apps = m.DB.List()
		return nil
	})
	return apps
}

func (a *App) openAddDialog() {
	if a.installing || a.pickAppImages == nil {
		return
	}
	go func() {
		paths, err := a.pickAppImages()
		if a.ctx.Err() != nil {
			return
		}
		if err != nil {
			a.dispatch(func() {
				a.showAlert("Open AppImage failed", err.Error())
			})
			return
		}
		if len(paths) == 0 {
			return
		}
		a.dispatch(func() {
			a.requestInstallConfirm(paths)
		})
	}()
}

func (a *App) requestInstallConfirm(paths []string) {
	if len(paths) == 0 || a.installing {
		return
	}
	a.confirmInstallOpen = true
	a.confirmInstallLoading = true
	a.confirmInstallMove = false
	a.confirmInstallLink = false
	a.confirmInstallBinName = ""
	a.confirmInstallErr = ""
	a.confirmInstallItems = nil
	list := append([]string(nil), paths...)
	go func() {
		installed := a.listAppsLocked()
		items := make([]installCandidate, 0, len(list))
		for _, p := range list {
			if a.ctx.Err() != nil {
				return
			}
			items = append(items, inspectCandidate(p, installed))
		}
		a.dispatch(func() {
			a.confirmInstallItems = items
			if len(items) == 1 {
				a.confirmInstallBinName = items[0].SuggestedBin
				a.confirmInstallLink = items[0].Terminal
			}
			a.confirmInstallLoading = false
		})
	}()
}

func (a *App) cancelInstallConfirm() {
	a.confirmInstallOpen = false
	a.confirmInstallLoading = false
	a.confirmInstallErr = ""
	a.confirmInstallItems = nil
}

func (a *App) confirmAndInstall() {
	if a.confirmInstallLoading || a.installing {
		return
	}
	var paths []string
	for _, cand := range a.confirmInstallItems {
		if cand.Err == nil && !cand.AlreadyInstalled {
			paths = append(paths, cand.Path)
		}
	}
	binName := ""
	if len(paths) == 1 && a.confirmInstallLink {
		valid, err := integrate.ValidateBinName(a.confirmInstallBinName)
		if err != nil {
			a.confirmInstallErr = err.Error()
			return
		}
		binName = valid
	}
	move := a.confirmInstallMove
	a.confirmInstallErr = ""
	a.confirmInstallOpen = false
	a.confirmInstallItems = nil
	if len(paths) == 0 {
		return
	}
	a.installFiles(paths, move, binName)
}

func (a *App) installFiles(paths []string, move bool, binName string) {
	if len(paths) == 0 || a.installing {
		return
	}
	a.installing = true
	go func() {
		var errs []string
		for _, p := range paths {
			if a.ctx.Err() != nil {
				break
			}
			optBin := ""
			if len(paths) == 1 {
				optBin = binName
			}
			var installed store.App
			var apps []store.App
			err := a.upd.WithManager(func(m *integrate.Manager) error {
				var e error
				installed, e = m.Install(p, integrate.InstallOptions{Move: move, BinName: optBin})
				if e == nil {
					apps = m.DB.List()
				}
				return e
			})
			if err != nil {
				var already *integrate.AlreadyInstalledError
				base := filepath.Base(p)
				if errors.As(err, &already) {
					errs = append(errs, fmt.Sprintf("%s is already installed as %s.", base, already.ID))
				} else {
					errs = append(errs, fmt.Sprintf("%s: %v", base, err))
				}
				continue
			}
			appCopy := installed
			appsCopy := apps
			a.dispatch(func() {
				a.selectedID = appCopy.ID
				a.setApps(appsCopy)
				a.enqueueToast(ui.Toast{Title: "Installed " + appCopy.Name, Type: "success"})
				if appCopy.UpdateInfo != "" {
					a.checkOne(appCopy)
				} else {
					a.checks[appCopy.ID] = updater.Check{App: appCopy, Status: updater.StatusNoSource}
				}
			})
		}
		a.dispatch(func() {
			a.installing = false
			if len(errs) > 0 {
				a.showAlert("Could not install AppImage", strings.Join(errs, "\n"))
			}
		})
	}()
}

func (a *App) replaceCandidate(cand installCandidate, move bool) {
	if a.installing || !canReplaceCandidate(cand) {
		return
	}
	a.confirmInstallErr = ""
	a.confirmInstallOpen = false
	a.confirmInstallItems = nil
	a.installing = true
	go func() {
		var replaced store.App
		var apps []store.App
		err := a.upd.WithManager(func(m *integrate.Manager) error {
			var e error
			replaced, e = m.ReplaceWithOptions(cand.InstalledApp.ID, cand.Path, integrate.InstallOptions{Move: move})
			if e == nil {
				apps = m.DB.List()
			}
			return e
		})
		a.dispatch(func() {
			a.installing = false
			if err != nil {
				a.showAlert("Could not replace AppImage", fmt.Sprintf("%s: %v", cand.FileName, err))
				return
			}
			a.selectedID = replaced.ID
			a.setApps(apps)
			if a.lastViewedApp.ID == replaced.ID {
				a.lastViewedApp = replaced
			}
			delete(a.checks, replaced.ID)
			if replaced.UpdateInfo != "" {
				a.checkOne(replaced)
			} else {
				a.checks[replaced.ID] = updater.Check{App: replaced, Status: updater.StatusNoSource}
			}
			a.enqueueToast(ui.Toast{Title: "Replaced " + replaced.Name, Type: "success"})
		})
	}()
}

func (a *App) checkAll(notifyOnUpdates bool) {
	if a.checkingAll {
		return
	}
	a.checkingAll = true
	go func() {
		checks := a.upd.CheckAll(a.ctx, nil)
		if a.ctx.Err() != nil {
			a.dispatch(func() {
				a.checkingAll = false
			})
			return
		}
		avail := 0
		for _, c := range checks {
			if c.Status == updater.StatusAvailable {
				avail++
			}
		}
		a.dispatch(func() {
			a.checkingAll = false
			for _, c := range checks {
				a.checks[c.App.ID] = c
			}
			if notifyOnUpdates {
				if avail > 0 && a.notify != nil {
					body := "1 AppImage update is available."
					if avail > 1 {
						body = fmt.Sprintf("%d AppImage updates are available.", avail)
					}
					a.notify("Updates available", body)
				}
				return
			}
			if len(checks) == 0 {
				return
			}
			if avail == 0 {
				a.enqueueToast(ui.Toast{Title: "All apps are up to date"})
			} else if avail == 1 {
				a.enqueueToast(ui.Toast{Title: "1 update available"})
			} else {
				a.enqueueToast(ui.Toast{Title: fmt.Sprintf("%d updates available", avail)})
			}
		})
	}()
}

func (a *App) checkOne(app store.App) {
	if a.checkingIDs[app.ID] {
		return
	}
	a.checkingIDs[app.ID] = true
	go func() {
		c := a.upd.CheckOne(a.ctx, app)
		a.dispatch(func() {
			delete(a.checkingIDs, app.ID)
			if a.ctx.Err() == nil || c.Err == nil {
				a.checks[app.ID] = c
			}
		})
	}()
}

func (a *App) applyCheck(c updater.Check) (updater.Applied, error) {
	id := c.App.ID
	var lastDispatch time.Time
	var lastPhase string
	applied, err := a.upd.Apply(a.ctx, c, func(p updater.Progress) {
		now := time.Now()
		done := p.Total > 0 && p.Done >= p.Total
		if p.Phase == lastPhase && !done && now.Sub(lastDispatch) < 100*time.Millisecond {
			return
		}
		lastPhase = p.Phase
		lastDispatch = now
		prog := p
		a.dispatch(func() {
			a.updating[id] = prog
		})
	})
	return applied, err
}

func (a *App) updateOne(id string) {
	if _, active := a.updating[id]; active {
		return
	}
	c, ok := a.checks[id]
	if !ok || c.Status != updater.StatusAvailable {
		return
	}
	a.updating[id] = updater.Progress{Phase: "download", Done: 0, Total: -1}
	go func() {
		applied, err := a.applyCheck(c)
		apps := a.listAppsLocked()
		a.dispatch(func() {
			delete(a.updating, id)
			a.setApps(apps)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					a.showAlert("Update failed", fmt.Sprintf("%s: %v", c.App.Name, err))
				}
				return
			}
			a.checks[id] = updater.Check{App: applied.App, Status: updater.StatusUpToDate}
			a.enqueueToast(ui.Toast{Title: "Updated " + applied.App.Name, Description: formatAppliedSummary(applied), Type: "success"})
		})
	}()
}

func (a *App) updateAll() {
	if a.updatingAll {
		return
	}
	var targets []updater.Check
	for _, item := range a.apps {
		if _, active := a.updating[item.ID]; active {
			continue
		}
		if c, ok := a.checks[item.ID]; ok && c.Status == updater.StatusAvailable {
			targets = append(targets, c)
		}
	}
	if len(targets) == 0 {
		return
	}
	a.updatingAll = true
	go func() {
		updatedCount := 0
		var errs []string
		for _, c := range targets {
			if a.ctx.Err() != nil {
				break
			}
			id := c.App.ID
			a.dispatch(func() {
				a.updating[id] = updater.Progress{Phase: "download", Done: 0, Total: -1}
			})
			applied, err := a.applyCheck(c)
			apps := a.listAppsLocked()
			a.dispatch(func() {
				delete(a.updating, id)
				a.setApps(apps)
				if err == nil {
					a.checks[id] = updater.Check{App: applied.App, Status: updater.StatusUpToDate}
				}
			})
			if err != nil {
				if errors.Is(err, context.Canceled) {
					break
				}
				errs = append(errs, fmt.Sprintf("%s: %v", c.App.Name, err))
				continue
			}
			updatedCount++
		}
		a.dispatch(func() {
			a.updatingAll = false
			if len(errs) > 0 {
				a.showAlert("Some updates failed", strings.Join(errs, "\n"))
			} else if updatedCount > 0 {
				msg := fmt.Sprintf("Updated %d apps", updatedCount)
				if updatedCount == 1 {
					msg = "Updated 1 app"
				}
				a.enqueueToast(ui.Toast{Title: msg, Type: "success"})
			}
		})
	}()
}

func formatAppliedSummary(applied updater.Applied) string {
	if applied.Delta {
		return fmt.Sprintf("Delta: reused %.1f MB, downloaded %.1f MB", float64(applied.Stats.Reused)/1e6, float64(applied.Downloaded)/1e6)
	}
	return fmt.Sprintf("Downloaded %.1f MB", float64(applied.Downloaded)/1e6)
}

func (a *App) confirmRemove(app store.App) {
	a.removeAppID = app.ID
	a.removeAppName = app.Name
	a.removeKeepFile = false
	a.removeOpen = true
}

func (a *App) doRemove() {
	id := a.removeAppID
	name := a.removeAppName
	keep := a.removeKeepFile
	a.removeOpen = false
	if id == "" {
		return
	}
	go func() {
		var apps []store.App
		err := a.upd.WithManager(func(m *integrate.Manager) error {
			if e := m.Remove(id, keep); e != nil {
				return e
			}
			apps = m.DB.List()
			return nil
		})
		a.dispatch(func() {
			if err != nil {
				a.showAlert("Remove failed", fmt.Sprintf("%s: %v", name, err))
				return
			}
			delete(a.checks, id)
			delete(a.checkingIDs, id)
			a.setApps(apps)
			if a.router != nil && a.router.Path() == "/apps/"+id {
				a.goBack()
			}
			a.enqueueToast(ui.Toast{Title: "Removed " + name})
		})
	}()
}

func (a *App) openSourceModal(app store.App) {
	a.sourceAppID = app.ID
	a.sourceInput = app.UpdateInfo
	a.sourceErr = ""
	a.sourceOpen = true
}

func (a *App) saveSource(resetToEmbedded bool) {
	id := a.sourceAppID
	if id == "" {
		a.sourceOpen = false
		return
	}
	val := ""
	if !resetToEmbedded {
		val = strings.TrimSpace(a.sourceInput)
		if val != "" {
			if _, err := update.Parse(val); err != nil {
				a.sourceErr = err.Error()
				return
			}
		}
	}
	a.sourceErr = ""
	a.sourceOpen = false
	go func() {
		var updated store.App
		var apps []store.App
		err := a.upd.WithManager(func(m *integrate.Manager) error {
			var e error
			updated, e = m.SetUpdateInfo(id, val)
			if e != nil {
				return e
			}
			apps = m.DB.List()
			return nil
		})
		a.dispatch(func() {
			if err != nil {
				a.showAlert("Failed to update source", err.Error())
				return
			}
			a.setApps(apps)
			delete(a.checks, id)
			if updated.UpdateInfo != "" {
				a.enqueueToast(ui.Toast{Title: "Update source saved"})
				a.checkOne(updated)
			} else {
				a.checks[id] = updater.Check{App: updated, Status: updater.StatusNoSource}
				a.enqueueToast(ui.Toast{Title: "Update source cleared"})
			}
		})
	}()
}

func (a *App) openBinLinkModal(app store.App) {
	a.binLinkAppID = app.ID
	a.binLinkApp = app.Name
	a.binLinkCur = app.BinLink
	a.binLinkErr = ""
	if app.BinLink != "" {
		a.binLinkInput = filepath.Base(app.BinLink)
	} else {
		var desktopBytes []byte
		if app.DesktopFile != "" {
			desktopBytes, _ = os.ReadFile(app.DesktopFile)
		}
		a.binLinkInput = integrate.SuggestBinName(app.Name, desktopBytes)
	}
	a.binLinkOpen = true
}

func (a *App) saveBinLink(remove bool) {
	id := a.binLinkAppID
	if id == "" {
		a.binLinkOpen = false
		return
	}
	name := ""
	if !remove {
		valid, err := integrate.ValidateBinName(a.binLinkInput)
		if err != nil {
			a.binLinkErr = err.Error()
			return
		}
		name = valid
	}
	a.binLinkErr = ""
	go func() {
		var updated store.App
		var apps []store.App
		err := a.upd.WithManager(func(m *integrate.Manager) error {
			var e error
			updated, e = m.SetBinLink(id, name)
			if e != nil {
				return e
			}
			apps = m.DB.List()
			return nil
		})
		a.dispatch(func() {
			if err != nil {
				a.binLinkErr = err.Error()
				return
			}
			a.binLinkOpen = false
			a.setApps(apps)
			if a.lastViewedApp.ID == id {
				a.lastViewedApp = updated
			}
			if updated.BinLink != "" {
				a.enqueueToast(ui.Toast{Title: "CLI command saved: " + filepath.Base(updated.BinLink), Type: "success"})
			} else {
				a.enqueueToast(ui.Toast{Title: "CLI command removed"})
			}
		})
	}()
}

func (a *App) openSettingsModal() {
	_ = a.upd.WithManager(func(m *integrate.Manager) error {
		cfg := m.Config
		if loaded, err := store.LoadConfig(m.Paths.ConfigFile); err == nil {
			cfg = loaded
		}
		a.cfgAppsDir = cfg.AppsDir
		a.cfgKeepOld = cfg.KeepOldVersions
		a.cfgCheckStartup = cfg.CheckOnStartup
		reg := m.IsFileHandlerRegistered()
		a.fileHandlerRegistered = reg
		a.cfgHandleAppImages = reg
		return nil
	})
	a.settingsErr = ""
	a.settingsOpen = true
}

func (a *App) browseAppsDir() {
	if a.pickDirectory == nil {
		return
	}
	go func() {
		dir, err := a.pickDirectory()
		if a.ctx.Err() != nil {
			return
		}
		if err != nil {
			a.dispatch(func() {
				a.settingsErr = err.Error()
			})
			return
		}
		if dir == "" {
			return
		}
		a.dispatch(func() {
			a.cfgAppsDir = dir
			a.settingsErr = ""
		})
	}()
}

func (a *App) saveSettings() {
	appsDir := strings.TrimSpace(a.cfgAppsDir)
	if appsDir != "" && !filepath.IsAbs(appsDir) && !strings.HasPrefix(appsDir, "~/") {
		a.settingsErr = "Apps folder must be an absolute path or start with ~/"
		return
	}
	wantHandler := a.cfgHandleAppImages
	cfg := store.Config{
		AppsDir:         appsDir,
		KeepOldVersions: a.cfgKeepOld,
		CheckOnStartup:  a.cfgCheckStartup,
	}
	a.settingsErr = ""
	a.settingsOpen = false
	go func() {
		err := a.upd.WithManager(func(m *integrate.Manager) error {
			basePaths, e := store.DefaultPaths()
			if e != nil {
				return e
			}
			curCfg := m.Config
			if loaded, loadErr := store.LoadConfig(m.Paths.ConfigFile); loadErr == nil {
				curCfg = loaded
			}
			cfg.FileHandlerPrompted = curCfg.FileHandlerPrompted

			curRegistered := m.IsFileHandlerRegistered()
			if wantHandler && !curRegistered {
				if e = m.RegisterFileHandler(""); e != nil {
					return e
				}
				cfg.FileHandlerPrompted = true
			} else if !wantHandler && curRegistered {
				if e = m.UnregisterFileHandler(); e != nil {
					return e
				}
			}

			nextPaths := cfg.Apply(basePaths)
			if e = nextPaths.EnsureDirs(); e != nil {
				return e
			}
			if e = store.SaveConfig(m.Paths.ConfigFile, cfg); e != nil {
				return e
			}
			m.Config = cfg
			m.Paths = nextPaths
			return nil
		})
		a.dispatch(func() {
			if err != nil {
				a.showAlert("Failed to save settings", err.Error())
				return
			}
			a.fileHandlerRegistered = wantHandler
			if wantHandler {
				a.showHandlerPrompt = false
			}
			a.enqueueToast(ui.Toast{Title: "Settings saved", Type: "success"})
		})
	}()
}

func (a *App) allowFileHandler() {
	go func() {
		err := a.upd.WithManager(func(m *integrate.Manager) error {
			if e := m.RegisterFileHandler(""); e != nil {
				return e
			}
			cfg := m.Config
			if loaded, loadErr := store.LoadConfig(m.Paths.ConfigFile); loadErr == nil {
				cfg = loaded
			}
			cfg.FileHandlerPrompted = true
			if e := store.SaveConfig(m.Paths.ConfigFile, cfg); e != nil {
				return e
			}
			m.Config = cfg
			return nil
		})
		a.dispatch(func() {
			if err != nil {
				a.showAlert("Could not register file handler", err.Error())
				return
			}
			a.fileHandlerRegistered = true
			a.showHandlerPrompt = false
			a.enqueueToast(ui.Toast{Title: "Registered apman for .AppImage files", Type: "success"})
		})
	}()
}

func (a *App) dismissFileHandlerPrompt() {
	a.showHandlerPrompt = false
	go func() {
		_ = a.upd.WithManager(func(m *integrate.Manager) error {
			cfg := m.Config
			if loaded, loadErr := store.LoadConfig(m.Paths.ConfigFile); loadErr == nil {
				cfg = loaded
			}
			cfg.FileHandlerPrompted = true
			if e := store.SaveConfig(m.Paths.ConfigFile, cfg); e != nil {
				return e
			}
			m.Config = cfg
			return nil
		})
	}()
}

func (a *App) openSelectedApp(app store.App) {
	if a.launchApp == nil {
		return
	}
	go func() {
		if err := a.launchApp(app.Path); err != nil {
			a.dispatch(func() {
				a.showAlert("Could not launch "+app.Name, err.Error())
			})
		}
	}()
}
