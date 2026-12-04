package gui

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"

	"apman.naz.ovh/assets/brand"
	"apman.naz.ovh/internal/integrate"
	"apman.naz.ovh/internal/store"
	"apman.naz.ovh/internal/updater"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func portalExecEnv(env []string) ([]string, bool) {
	hasPortal := false
	hasGPU := false
	for _, entry := range env {
		if strings.HasPrefix(entry, "GTK_USE_PORTAL=") {
			hasPortal = true
		} else if strings.HasPrefix(entry, "MYGO_GPU=") {
			hasGPU = true
		}
	}
	if hasPortal {
		return nil, false
	}
	next := make([]string, len(env), len(env)+2)
	copy(next, env)
	next = append(next, "GTK_USE_PORTAL=1")
	if !hasGPU {
		next = append(next, "MYGO_GPU=0")
	}
	return next, true
}

func ensureDesktopPortalEnv() {
	next, ok := portalExecEnv(os.Environ())
	if !ok {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	_ = syscall.Exec(exe, os.Args, next)
}

func defaultCPURenderer() {
	if _, ok := os.LookupEnv("MYGO_GPU"); !ok {
		_ = os.Setenv("MYGO_GPU", "0")
	}
}

// Run starts the native desktop GUI and blocks until the application exits.
func Run(version string) error {
	ensureDesktopPortalEnv()
	defaultCPURenderer()
	m, err := integrate.Open()
	if err != nil {
		return err
	}
	checkOnStartup := m.Config.CheckOnStartup
	u := updater.New(m)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	hub := &windowHub{}

	mygo.App.WhenReady(func() {
		openMainWindow(ctx, cancel, hub, u, version, "", checkOnStartup)
	})

	return mygo.App.Run()
}

// RunOpenFiles opens the compact gearlever-style preview window for clicked AppImages.
func RunOpenFiles(version string, paths []string) error {
	ensureDesktopPortalEnv()
	defaultCPURenderer()
	if len(paths) == 0 {
		return Run(version)
	}
	m, err := integrate.Open()
	if err != nil {
		return err
	}
	checkOnStartup := m.Config.CheckOnStartup
	u := updater.New(m)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	hub := &windowHub{}
	preview := newPreviewSession(ctx, cancel, u, version, paths)
	preview.launchApp = launchAppImage
	preview.dispatch = func(fn func()) {
		hub.dispatch(ctx, fn)
	}

	mygo.App.WhenReady(func() {
		preview.windowButtons = mygo.Theme.WindowButtons()
		w, h := 420, 430
		if len(paths) > 1 {
			w, h = 460, 440
		}

		var detailWin *mygo.Window
		var mainOpened bool

		previewWin := mygo.NewWindow(mygo.WindowOptions{
			Title:             "apman",
			Width:             w,
			Height:            h,
			DisableResize:     true,
			TitleBarStyle:     mygo.TitleBarHidden,
			TitleBarHeight:    36,
			HideWindowButtons: true,
			Content:           ui.View(preview.minimalView),
		})
		_ = previewWin.SetIcon(brand.IconPNG)
		hub.add(previewWin)

		closePreviewAndDetails := func() {
			if detailWin != nil {
				detailWin.Close()
			}
			if previewWin != nil {
				previewWin.Close()
			}
		}
		preview.closePreview = closePreviewAndDetails

		preview.openApman = func(selectedID string) {
			if !mainOpened {
				mainOpened = true
				openMainWindow(ctx, cancel, hub, u, version, selectedID, checkOnStartup)
			}
			closePreviewAndDetails()
		}

		preview.openDetails = func(cand installCandidate) {
			if detailWin != nil {
				detailWin.Close()
				detailWin = nil
			}
			state := &detailWindowState{
				cand:          cand,
				getMove:       func() bool { return preview.moveFile },
				setMove:       func(v bool) { preview.moveFile = v; hub.invalidateAll() },
				getBinLink:    func() (bool, string) { return preview.createBinLink, preview.binName },
				setBinLink:    func(en bool, n string) { preview.createBinLink = en; preview.binName = n; hub.invalidateAll() },
				binDirInPATH:  preview.binDirInPATH,
				isInstalling:  func() bool { return preview.installing },
				installErr:    func() string { return preview.installErr },
				installedApp:  func() (store.App, bool) { app, ok := preview.installedApps[cand.Path]; return app, ok },
				windowButtons: mygo.Theme.WindowButtons(),
				onInstall:     func() { preview.installCandidates([]installCandidate{cand}) },
				onReplace:     func() { preview.replaceCandidate(cand) },
				onOpenApp:     preview.openAndClose,
				onOpenApman:   preview.openApman,
			}
			dw := openDetailWindow(ctx, hub, state, func(btns mygo.WindowButtons) {
				state.windowButtons = btns
			}, func() {
				detailWin = nil
			})
			detailWin = dw
		}

		offTheme := mygo.Theme.OnUpdated(func() {
			btns := mygo.Theme.WindowButtons()
			hub.dispatch(ctx, func() {
				preview.windowButtons = btns
			})
		})
		previewWin.OnClosed(func() {
			offTheme()
			closed := previewWin
			previewWin = nil
			hub.remove(closed, cancel)
		})
		// Replace nil removal with exact window pointer tracking.
		preview.startInspect()
	})

	return mygo.App.Run()
}

type windowHub struct {
	mu   sync.Mutex
	wins []*mygo.Window
}

func (h *windowHub) add(w *mygo.Window) {
	if w == nil {
		return
	}
	h.mu.Lock()
	h.wins = append(h.wins, w)
	h.mu.Unlock()
}

func (h *windowHub) remove(w *mygo.Window, onEmpty func()) int {
	h.mu.Lock()
	if w != nil {
		kept := h.wins[:0]
		for _, cur := range h.wins {
			if cur != w {
				kept = append(kept, cur)
			}
		}
		h.wins = kept
	}
	n := len(h.wins)
	h.mu.Unlock()
	if n == 0 && onEmpty != nil {
		onEmpty()
	}
	return n
}

func (h *windowHub) dispatch(ctx context.Context, fn func()) {
	if ctx.Err() != nil {
		return
	}
	h.mu.Lock()
	var primary *mygo.Window
	if len(h.wins) > 0 {
		primary = h.wins[0]
	}
	snapshot := append([]*mygo.Window(nil), h.wins...)
	h.mu.Unlock()
	if primary == nil {
		return
	}
	primary.Update(func() {
		fn()
		for _, w := range snapshot {
			if w != primary {
				w.Invalidate()
			}
		}
	})
}

func (h *windowHub) invalidateAll() {
	h.mu.Lock()
	snapshot := append([]*mygo.Window(nil), h.wins...)
	h.mu.Unlock()
	for _, w := range snapshot {
		w.Invalidate()
	}
}

func openMainWindow(ctx context.Context, cancel context.CancelFunc, hub *windowHub, u *updater.Updater, version, selectID string, checkOnStartup bool) *mygo.Window {
	app := newApp(ctx, cancel, u, version)
	if selectID != "" {
		if item, ok := app.appByID(selectID); ok {
			app.openAppDetails(item)
		}
	}

	app.windowButtons = mygo.Theme.WindowButtons()
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             "apman — AppImage Manager",
		Width:             780,
		Height:            640,
		MinWidth:          560,
		MinHeight:         460,
		StateKey:          "apman-main",
		TitleBarStyle:     mygo.TitleBarHidden,
		TitleBarHeight:    38,
		HideWindowButtons: true,
		Content:           ui.View(app.view),
	})
	_ = win.SetIcon(brand.IconPNG)
	hub.add(win)

	app.maximized = win.IsMaximized()
	app.minimizeWindow = win.Minimize
	app.toggleMaximize = win.ToggleMaximize
	app.closeWindow = win.Close
	app.dispatch = func(fn func()) {
		hub.dispatch(ctx, fn)
	}

	var detailWin *mygo.Window
	app.openCandidateDetails = func(cand installCandidate) {
		if detailWin != nil {
			detailWin.Close()
			detailWin = nil
		}
		state := &detailWindowState{
			cand: cand,
			getMove: func() bool {
				return app.confirmInstallMove
			},
			setMove: func(v bool) {
				app.confirmInstallMove = v
				hub.invalidateAll()
			},
			getBinLink: func() (bool, string) {
				return app.confirmInstallLink, app.confirmInstallBinName
			},
			setBinLink: func(en bool, n string) {
				app.confirmInstallLink = en
				app.confirmInstallBinName = n
				hub.invalidateAll()
			},
			binDirInPATH: app.binDirInPATH,
			isInstalling: func() bool {
				return app.installing
			},
			installedApp: func() (store.App, bool) {
				for _, item := range app.apps {
					if strings.EqualFold(item.Name, cand.Name) {
						if !cand.AlreadyInstalled || item.UpdatedAt.After(cand.InstalledApp.UpdatedAt) {
							return item, true
						}
					}
				}
				return store.App{}, false
			},
			windowButtons: mygo.Theme.WindowButtons(),
			onInstall: func() {
				binName := ""
				if app.confirmInstallLink {
					valid, err := integrate.ValidateBinName(app.confirmInstallBinName)
					if err != nil {
						app.confirmInstallErr = err.Error()
						hub.invalidateAll()
						return
					}
					binName = valid
				}
				app.confirmInstallErr = ""
				app.confirmInstallOpen = false
				app.installFiles([]string{cand.Path}, app.confirmInstallMove, binName)
				hub.invalidateAll()
			},
			onReplace: func() {
				app.replaceCandidate(cand, app.confirmInstallMove)
				hub.invalidateAll()
			},
			onOpenApp: func(installed store.App) {
				app.openSelectedApp(installed)
			},
		}
		detailWin = openDetailWindow(ctx, hub, state, func(btns mygo.WindowButtons) {
			state.windowButtons = btns
		}, func() {
			detailWin = nil
		})
	}

	offTheme := mygo.Theme.OnUpdated(func() {
		btns := mygo.Theme.WindowButtons()
		hub.dispatch(ctx, func() {
			app.windowButtons = btns
		})
	})
	offMax := win.OnMaximize(func() {
		hub.dispatch(ctx, func() {
			app.maximized = true
		})
	})
	offUnmax := win.OnUnmaximize(func() {
		hub.dispatch(ctx, func() {
			app.maximized = false
		})
	})
	win.OnClosed(func() {
		offTheme()
		offMax()
		offUnmax()
		if detailWin != nil {
			detailWin.Close()
		}
		hub.remove(win, cancel)
	})

	app.pickAppImages = func() ([]string, error) {
		return mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   win,
			Title:    "Select AppImage",
			Multiple: true,
			Filters: []mygo.FileFilter{
				{Name: "AppImage", Extensions: []string{"AppImage", "appimage"}},
			},
		})
	}
	app.pickDirectory = func() (string, error) {
		dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            win,
			Title:             "Choose Apps Folder",
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(dirs) == 0 {
			return "", err
		}
		return dirs[0], nil
	}
	app.notify = func(title, body string) {
		n := mygo.NewNotification(mygo.NotificationOptions{
			Title: title,
			Body:  body,
		})
		n.OnClick(func() {
			win.Focus()
		})
		_ = n.ShowContext(ctx)
	}
	app.launchApp = launchAppImage

	if checkOnStartup {
		app.checkAll(true)
	}
	return win
}

func openDetailWindow(ctx context.Context, hub *windowHub, state *detailWindowState, onThemeButtons func(mygo.WindowButtons), onClosed func()) *mygo.Window {
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             valueOr(state.cand.Name, state.cand.FileName) + " — Details",
		Width:             580,
		Height:            540,
		MinWidth:          480,
		MinHeight:         420,
		TitleBarStyle:     mygo.TitleBarHidden,
		TitleBarHeight:    38,
		HideWindowButtons: true,
		Content:           ui.View(state.view),
	})
	_ = win.SetIcon(brand.IconPNG)
	hub.add(win)

	state.maximized = win.IsMaximized()
	state.minimizeWindow = win.Minimize
	state.toggleMaximize = win.ToggleMaximize
	state.closeWindow = win.Close

	offTheme := mygo.Theme.OnUpdated(func() {
		btns := mygo.Theme.WindowButtons()
		hub.dispatch(ctx, func() {
			if onThemeButtons != nil {
				onThemeButtons(btns)
			}
		})
	})
	offMax := win.OnMaximize(func() {
		hub.dispatch(ctx, func() {
			state.maximized = true
		})
	})
	offUnmax := win.OnUnmaximize(func() {
		hub.dispatch(ctx, func() {
			state.maximized = false
		})
	})
	win.OnClosed(func() {
		offTheme()
		offMax()
		offUnmax()
		if onClosed != nil {
			onClosed()
		}
		hub.remove(win, nil)
	})
	return win
}

func launchAppImage(path string) error {
	cmd := exec.Command(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
