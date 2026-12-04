package gui

import (
	"context"
	"os/exec"
	"syscall"

	"apman.naz.ovh/internal/integrate"
	"apman.naz.ovh/internal/updater"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Run starts the native desktop GUI and blocks until the application exits.
func Run(version string) error {
	m, err := integrate.Open()
	if err != nil {
		return err
	}
	u := updater.New(m)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	app := newApp(ctx, cancel, u, version)

	mygo.App.WhenReady(func() {
		app.windowButtons = mygo.Theme.WindowButtons()
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:             "apman — AppImage Manager",
			Width:             960,
			Height:            640,
			MinWidth:          720,
			MinHeight:         480,
			StateKey:          "apman-main",
			TitleBarStyle:     mygo.TitleBarHidden,
			TitleBarHeight:    38,
			HideWindowButtons: true,
			Content:           ui.View(app.view),
		})
		app.maximized = win.IsMaximized()
		app.minimizeWindow = win.Minimize
		app.toggleMaximize = win.ToggleMaximize
		app.closeWindow = win.Close
		app.dispatch = func(fn func()) {
			if ctx.Err() != nil {
				return
			}
			win.Update(fn)
		}
		offTheme := mygo.Theme.OnUpdated(func() {
			btns := mygo.Theme.WindowButtons()
			app.dispatch(func() {
				app.windowButtons = btns
			})
		})
		offMax := win.OnMaximize(func() {
			app.dispatch(func() {
				app.maximized = true
			})
		})
		offUnmax := win.OnUnmaximize(func() {
			app.dispatch(func() {
				app.maximized = false
			})
		})
		win.OnClosed(func() {
			offTheme()
			offMax()
			offUnmax()
			cancel()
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
		app.launchApp = func(path string) error {
			cmd := exec.Command(path)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if err := cmd.Start(); err != nil {
				return err
			}
			go func() { _ = cmd.Wait() }()
			return nil
		}

		if m.Config.CheckOnStartup {
			app.checkAll(true)
		}
	})

	return mygo.App.Run()
}
