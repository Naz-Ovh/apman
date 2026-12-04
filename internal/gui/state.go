package gui

import (
	"context"

	"apman.naz.ovh/internal/integrate"
	"apman.naz.ovh/internal/store"
	"apman.naz.ovh/internal/updater"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// App holds the native GUI state and background task wiring.
// All fields are read and mutated on the UI thread via dispatch.
type App struct {
	version string
	ctx     context.Context
	cancel  context.CancelFunc
	upd     *updater.Updater

	apps        []store.App
	selectedID  string
	checks      map[string]updater.Check
	checkingAll bool
	checkingIDs map[string]bool
	updating    map[string]updater.Progress
	updatingAll bool
	installing  bool

	moveOnInstall bool
	icons         *iconCache

	removeOpen     bool
	removeAppID    string
	removeAppName  string
	removeKeepFile bool

	sourceOpen  bool
	sourceAppID string
	sourceInput string
	sourceErr   string

	settingsOpen    bool
	cfgAppsDir      string
	cfgKeepOld      bool
	cfgCheckStartup bool
	settingsErr     string

	alertOpen    bool
	alertTitle   string
	alertMessage string

	pendingToasts []ui.Toast

	dispatch       func(func())
	pickAppImages  func() ([]string, error)
	pickDirectory  func() (string, error)
	notify         func(title, body string)
	launchApp      func(path string) error
	windowButtons  mygo.WindowButtons
	maximized      bool
	minimizeWindow func()
	toggleMaximize func()
	closeWindow    func()
}

func newApp(ctx context.Context, cancel context.CancelFunc, upd *updater.Updater, version string) *App {
	a := &App{
		version:       version,
		ctx:           ctx,
		cancel:        cancel,
		upd:           upd,
		checks:        make(map[string]updater.Check),
		checkingIDs:   make(map[string]bool),
		updating:      make(map[string]updater.Progress),
		icons:         newIconCache(),
		dispatch:      func(fn func()) { fn() },
		windowButtons: mygo.WindowButtons{End: []string{"minimize", "maximize", "close"}},
	}
	var apps []store.App
	_ = upd.WithManager(func(m *integrate.Manager) error {
		apps = m.DB.List()
		return nil
	})
	a.setApps(apps)
	return a
}

func (a *App) setApps(apps []store.App) {
	a.apps = apps
	if len(apps) == 0 {
		a.selectedID = ""
		return
	}
	for _, item := range apps {
		if item.ID == a.selectedID {
			return
		}
	}
	a.selectedID = apps[0].ID
}

func (a *App) selectedApp() (store.App, bool) {
	for _, item := range a.apps {
		if item.ID == a.selectedID {
			return item, true
		}
	}
	return store.App{}, false
}

func (a *App) availableUpdateCount() int {
	n := 0
	for _, item := range a.apps {
		if c, ok := a.checks[item.ID]; ok && c.Status == updater.StatusAvailable {
			n++
		}
	}
	return n
}

func (a *App) enqueueToast(t ui.Toast) {
	a.pendingToasts = append(a.pendingToasts, t)
}

func (a *App) showAlert(title, msg string) {
	a.alertTitle = title
	a.alertMessage = msg
	a.alertOpen = true
}
