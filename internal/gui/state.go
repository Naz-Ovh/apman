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

	apps          []store.App
	selectedID    string
	lastViewedApp store.App
	router        *ui.Router
	checks        map[string]updater.Check
	checkingAll   bool
	checkingIDs   map[string]bool
	updating      map[string]updater.Progress
	updatingAll   bool
	installing    bool

	icons *iconCache

	removeOpen     bool
	removeAppID    string
	removeAppName  string
	removeKeepFile bool

	sourceOpen  bool
	sourceAppID string
	sourceInput string
	sourceErr   string

	settingsOpen       bool
	cfgAppsDir         string
	cfgKeepOld         bool
	cfgCheckStartup    bool
	cfgHandleAppImages bool
	settingsErr        string

	confirmInstallOpen    bool
	confirmInstallLoading bool
	confirmInstallMove    bool
	confirmInstallLink    bool
	confirmInstallBinName string
	confirmInstallErr     string
	confirmInstallItems   []installCandidate

	binLinkOpen  bool
	binLinkAppID string
	binLinkApp   string
	binLinkCur   string
	binLinkInput string
	binLinkErr   string
	binDirInPATH bool

	fileHandlerRegistered bool
	showHandlerPrompt     bool

	alertOpen    bool
	alertTitle   string
	alertMessage string

	pendingToasts []ui.Toast

	dispatch             func(func())
	pickAppImages        func() ([]string, error)
	pickDirectory        func() (string, error)
	notify               func(title, body string)
	launchApp            func(path string) error
	openCandidateDetails func(cand installCandidate)
	windowButtons        mygo.WindowButtons
	maximized            bool
	minimizeWindow       func()
	toggleMaximize       func()
	closeWindow          func()
}

func newApp(ctx context.Context, cancel context.CancelFunc, upd *updater.Updater, version string) *App {
	router := ui.NewRouter("/apps")
	router.Transition = ui.TransitionAuto

	a := &App{
		version:       version,
		ctx:           ctx,
		cancel:        cancel,
		upd:           upd,
		router:        router,
		checks:        make(map[string]updater.Check),
		checkingIDs:   make(map[string]bool),
		updating:      make(map[string]updater.Progress),
		icons:         newIconCache(),
		dispatch:      func(fn func()) { fn() },
		windowButtons: mygo.WindowButtons{End: []string{"minimize", "maximize", "close"}},
	}
	var apps []store.App
	var registered bool
	var prompted bool
	var binDir string
	_ = upd.WithManager(func(m *integrate.Manager) error {
		apps = m.DB.List()
		binDir = m.Paths.BinDir
		registered = m.IsFileHandlerRegistered()
		prompted = m.Config.FileHandlerPrompted
		if loaded, err := store.LoadConfig(m.Paths.ConfigFile); err == nil {
			prompted = loaded.FileHandlerPrompted
			m.Config.FileHandlerPrompted = prompted
		}
		return nil
	})
	a.binDirInPATH = integrate.IsBinDirInPATH(binDir)
	a.fileHandlerRegistered = registered
	a.showHandlerPrompt = !registered && !prompted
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

func (a *App) appByID(id string) (store.App, bool) {
	for _, item := range a.apps {
		if item.ID == id {
			return item, true
		}
	}
	return store.App{}, false
}

func (a *App) openAppDetails(app store.App) {
	a.selectedID = app.ID
	a.lastViewedApp = app
	if a.router != nil {
		a.router.Push("/apps/" + app.ID)
	}
}

func (a *App) goBack() {
	if a.router == nil {
		return
	}
	if a.router.CanGoBack() {
		a.router.Back()
		return
	}
	a.router.Replace("/apps")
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
