package gui

import (
	"fmt"
	"strings"
	"time"

	"apman.naz.ovh/internal/store"
	"apman.naz.ovh/internal/updater"
	"github.com/egoist/mygo/ui"
)

func (a *App) view(c *ui.Context) {
	t := c.Theme()

	for _, toast := range a.pendingToasts {
		c.AddToast(toast)
	}
	a.pendingToasts = nil

	root := ui.Column(c).Fill().Background(t.Background)
	if files := root.DroppedFiles(); len(files) > 0 {
		a.installFiles(files, a.moveOnInstall)
	}
	dragOver := root.FileDragOver()

	root.Children(func() {
		a.titlebarView(c)
		a.toolbarView(c)

		if len(a.apps) == 0 {
			a.emptyView(c)
		} else {
			ui.Row(c).Grow(1).Children(func() {
				a.listPaneView(c)
				a.detailPaneView(c)
			})
		}

		if dragOver {
			ui.Column(c).
				Absolute().Top(12).Left(12).Right(12).Bottom(12).
				PassThrough().
				Center().
				Radius(12).
				Background(t.Accent.Alpha(0.10)).
				Border(2, t.Accent).
				BorderStyle(ui.BorderDashed).
				Children(func() {
					ui.Badge(c, "Drop AppImage to install").
						Background(t.Accent).
						TextColor(t.AccentText).
						Padding(10, 18)
				})
		}
	})

	a.removeModalView(c)
	a.sourceModalView(c)
	a.settingsModalView(c)
	ui.AlertDialog(c, &a.alertOpen, a.alertTitle, a.alertMessage, "OK")
}

func (a *App) titlebarView(c *ui.Context) {
	t := c.Theme()
	titleColor := t.Text
	if !c.WindowActive() {
		titleColor = t.TextMuted
	}

	ui.Row(c).
		Height(38).
		Padding(0, 8, 0, 12).
		Gap(10).
		AlignItems(ui.Center).
		Background(t.Surface).
		BorderWidth(0, 0, 1, 0).
		BorderColor(t.Border).
		DragWindow().
		Children(func() {
			if len(a.windowButtons.Start) > 0 {
				a.windowButtonsView(c, a.windowButtons.Start)
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "apman").FontSize(13).Bold().TextColor(titleColor).Unselectable()
				ui.Text(c, "AppImage Manager").FontSize(12).TextColor(t.TextMuted).Unselectable()
			})
			ui.Spacer(c)
			if len(a.windowButtons.End) > 0 {
				a.windowButtonsView(c, a.windowButtons.End)
			}
		})
}

func (a *App) windowButtonsView(c *ui.Context, buttons []string) {
	t := c.Theme()
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		for _, name := range buttons {
			var label string
			var svg *ui.SVG
			var action func()
			switch name {
			case "minimize":
				label = "Minimize"
				svg = iconWinMinimize
				action = a.minimizeWindow
			case "maximize":
				if a.maximized {
					label = "Restore"
					svg = iconWinRestore
				} else {
					label = "Maximize"
					svg = iconWinMaximize
				}
				action = a.toggleMaximize
			case "close":
				label = "Close"
				svg = iconWinClose
				action = a.closeWindow
			default:
				continue
			}

			btn := ui.ButtonBase(c.Key("win-"+name)).
				Size(28, 28).
				Center().
				Radius(6).
				Cursor(ui.CursorPointer).
				Label(label).
				Tooltip(label)
			if name == "maximize" {
				btn.MaximizeButton()
			}

			iconColor := t.TextMuted
			if name == "close" {
				if btn.Pressed() {
					btn.Background(t.Danger.Alpha(0.85))
					iconColor = t.AccentText
				} else if btn.Hovered() {
					btn.Background(t.Danger)
					iconColor = t.AccentText
				}
			} else {
				if btn.Pressed() {
					btn.Background(t.SurfacePressed)
					iconColor = t.Text
				} else if btn.Hovered() {
					btn.Background(t.SurfaceHover)
					iconColor = t.Text
				}
			}

			fn := action
			btn.OnClick(func() {
				if fn != nil {
					fn()
				}
			})
			btn.Children(func() {
				ui.Icon(c, svg).Size(12, 12).TextColor(iconColor)
			})
		}
	})
}

func (a *App) toolbarView(c *ui.Context) {
	t := c.Theme()
	availCount := a.availableUpdateCount()
	updateAllLabel := "Update all"
	if availCount > 0 {
		updateAllLabel = fmt.Sprintf("Update all (%d)", availCount)
	}

	ui.Row(c).
		Padding(8, 14).
		Gap(10).
		AlignItems(ui.Center).
		Background(t.Background).
		BorderWidth(0, 0, 1, 0).
		BorderColor(t.Border).
		Children(func() {
			ui.PrimaryButton(c, "Add AppImage").
				Disabled(a.installing).
				OnClick(a.openAddDialog)

			ui.Checkbox(c, &a.moveOnInstall, "Move file")

			ui.Spacer(c)

			if a.checkingAll {
				ui.Spinner(c).Label("Checking for updates")
			}

			ui.Button(c, "Check for updates").
				Disabled(a.checkingAll || len(a.apps) == 0).
				OnClick(func() { a.checkAll(false) })

			ui.Button(c, updateAllLabel).
				Disabled(a.updatingAll || availCount == 0).
				OnClick(a.updateAll)

			ui.Button(c, "Settings").
				OnClick(a.openSettingsModal)
		})
}

func (a *App) emptyView(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Grow(1).Center().Padding(32).Gap(12).Children(func() {
		ui.Text(c, "No AppImages installed").FontSize(18).Bold()
		ui.Text(c, "Drop an .AppImage file onto this window or click Add AppImage to install one.").
			TextColor(t.TextMuted).
			TextAlign(ui.Center)
		ui.PrimaryButton(c, "Choose AppImage…").
			Disabled(a.installing).
			OnClick(a.openAddDialog)
	})
}

func (a *App) listPaneView(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).
		Width(310).
		Shrink(0).
		BorderWidth(0, 1, 0, 0).
		BorderColor(t.Border).
		Children(func() {
			ui.Scroll(c).Fill().Padding(8).Gap(4).Children(func() {
				for _, item := range a.apps {
					app := item
					selected := app.ID == a.selectedID
					row := ui.ButtonBase(c.Key(app.ID)).
						AlignSelf(ui.Stretch).
						Justify(ui.Start).
						AlignItems(ui.Center).
						Padding(8, 10).
						Gap(10).
						Radius(8).
						Cursor(ui.CursorPointer)
					if selected {
						row.Background(t.Accent.Alpha(0.14)).Border(1, t.Accent.Alpha(0.35))
					} else if row.Hovered() {
						row.Background(t.SurfaceHover)
					}
					row.OnClick(func() {
						a.selectedID = app.ID
					})
					row.Children(func() {
						renderAppIcon(c, a.icons.get(app.IconFile), app.Name, 36)
						ui.Column(c).Grow(1).Gap(2).Children(func() {
							ui.Text(c, app.Name).Bold().SingleLine()
							ui.Text(c, valueOr(app.Version, "No version")).
								FontSize(12).
								TextColor(t.TextMuted).
								SingleLine()
						})
						a.statusBadgeView(c, app)
					})
				}
			})
		})
}

func (a *App) detailPaneView(c *ui.Context) {
	t := c.Theme()
	app, ok := a.selectedApp()
	if !ok {
		return
	}

	chk, hasCheck := a.checks[app.ID]
	prog, isUpdating := a.updating[app.ID]
	isChecking := a.checkingIDs[app.ID]

	ui.Scroll(c).Grow(1).Padding(24).Gap(18).Children(func() {
		ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
			renderAppIcon(c, a.icons.get(app.IconFile), app.Name, 56)
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				ui.Text(c, app.Name).FontSize(20).Bold()
				ui.Text(c, fmt.Sprintf("%s  •  %s", valueOr(app.Version, "No version"), valueOr(app.Arch, "Unknown arch"))).
					TextColor(t.TextMuted)
			})
			a.statusBadgeView(c, app)
		})

		ui.Row(c).Gap(8).Wrap().Children(func() {
			ui.Button(c, "Open").
				Disabled(isUpdating).
				OnClick(func() { a.openSelectedApp(app) })

			if hasCheck && chk.Status == updater.StatusAvailable {
				ui.PrimaryButton(c, "Update").
					Disabled(isUpdating).
					OnClick(func() { a.updateOne(app.ID) })
			} else {
				ui.Button(c, "Update").Disabled(true)
			}

			ui.Button(c, "Check").
				Disabled(isChecking || a.checkingAll || isUpdating).
				OnClick(func() { a.checkOne(app) })

			ui.Button(c, "Update source").
				Disabled(isUpdating).
				OnClick(func() { a.openSourceModal(app) })

			ui.Button(c, "Remove").
				TextColor(t.Danger).
				Disabled(isUpdating).
				OnClick(func() { a.confirmRemove(app) })
		})

		if isUpdating {
			a.progressCardView(c, prog)
		} else if hasCheck && chk.Status == updater.StatusAvailable && chk.Result != nil {
			latest := valueOr(chk.Result.Version, chk.Result.FileName)
			ui.Row(c).
				Padding(12, 14).
				Radius(8).
				Background(t.Accent.Alpha(0.10)).
				Border(1, t.Accent.Alpha(0.35)).
				Children(func() {
					ui.Text(c, "Update available: "+latest).Bold()
				})
		} else if hasCheck && chk.Status == updater.StatusError && chk.Err != nil {
			ui.Row(c).
				Padding(12, 14).
				Radius(8).
				Background(t.Danger.Alpha(0.10)).
				Border(1, t.Danger.Alpha(0.35)).
				Children(func() {
					ui.Text(c, "Update check failed: "+chk.Err.Error()).TextColor(t.Danger)
				})
		}

		ui.Column(c).
			Padding(16).
			Gap(10).
			Radius(8).
			Background(t.Surface).
			Border(1, t.Border).
			Children(func() {
				detailRowView(c, "Path", app.Path)
				detailRowView(c, "Architecture", valueOr(app.Arch, "-"))
				detailRowView(c, "Version", valueOr(app.Version, "-"))
				detailRowView(c, "Update source", sourceDisplay(app))
				detailRowView(c, "Installed", formatTimestamp(app.InstalledAt))
				detailRowView(c, "Updated", formatTimestamp(app.UpdatedAt))
			})
	})
}

func (a *App) progressCardView(c *ui.Context, prog updater.Progress) {
	t := c.Theme()
	label := phaseLabel(prog.Phase)
	pct := ""
	val := -1.0
	if prog.Total > 0 {
		p := prog.Done * 100 / prog.Total
		if p < 0 {
			p = 0
		}
		if p > 100 {
			p = 100
		}
		pct = fmt.Sprintf("%d%%", p)
		val = float64(prog.Done) / float64(prog.Total)
	}
	ui.Column(c).
		Padding(12, 14).
		Gap(8).
		Radius(8).
		Background(t.Surface).
		Border(1, t.Border).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).Bold().Grow(1)
				if pct != "" {
					ui.Text(c, pct).TextColor(t.TextMuted)
				}
			})
			ui.Progress(c, val).Label(label)
		})
}

func (a *App) statusBadgeView(c *ui.Context, app store.App) {
	t := c.Theme()
	if _, active := a.updating[app.ID]; active {
		ui.Badge(c, "Updating").Background(t.Accent).TextColor(t.AccentText)
		return
	}
	if a.checkingIDs[app.ID] {
		ui.Spinner(c).Label("Checking " + app.Name)
		return
	}
	chk, ok := a.checks[app.ID]
	if !ok {
		if app.UpdateInfo == "" {
			ui.Badge(c, "No source")
		}
		return
	}
	switch chk.Status {
	case updater.StatusAvailable:
		ui.Badge(c, "Update ready").Background(t.Accent).TextColor(t.AccentText)
	case updater.StatusUpToDate:
		ui.Badge(c, "Up to date").Background(t.Success.Alpha(0.18)).TextColor(t.Success)
	case updater.StatusNoSource:
		ui.Badge(c, "No source")
	case updater.StatusUnsupported:
		ui.Badge(c, "Unsupported").Background(t.Warning.Alpha(0.18)).TextColor(t.Warning)
	case updater.StatusError:
		ui.Badge(c, "Error").Background(t.Danger.Alpha(0.18)).TextColor(t.Danger)
	}
}

func detailRowView(c *ui.Context, label, val string) {
	t := c.Theme()
	ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(120).Shrink(0).TextColor(t.TextMuted).FontSize(13)
		ui.Text(c, val).Grow(1).FontSize(13)
	})
}

func (a *App) removeModalView(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.removeOpen, func() {
		ui.Column(c).Width(420).Gap(14).Children(func() {
			ui.Text(c, fmt.Sprintf("Remove %s?", a.removeAppName)).FontSize(16).Bold()
			ui.Text(c, "This removes the application menu entry and extracted icon.").TextColor(t.TextMuted)
			ui.Checkbox(c, &a.removeKeepFile, "Keep the AppImage file")
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "Cancel").Clicked() {
					a.removeOpen = false
				}
				if ui.Button(c, "Remove App").TextColor(t.Danger).Clicked() {
					a.doRemove()
				}
			})
		})
	})
}

func (a *App) sourceModalView(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.sourceOpen, func() {
		ui.Column(c).Width(500).Gap(12).Children(func() {
			ui.Text(c, "Update source").FontSize(16).Bold()
			if ui.TextInput(c, &a.sourceInput).Placeholder("zsync|https://example.com/app.AppImage.zsync").AutoFocus().Submitted() {
				a.saveSource(false)
			}
			if a.sourceErr != "" {
				ui.Text(c, a.sourceErr).FontSize(12).TextColor(t.Danger)
			}
			ui.Column(c).
				Padding(10, 12).
				Gap(3).
				Radius(6).
				Background(t.Surface).
				Border(1, t.Border).
				Children(func() {
					ui.Text(c, "Supported formats:").FontSize(12).Bold().TextColor(t.TextMuted)
					for _, format := range []string{
						"zsync|<url>",
						"gh-releases-zsync|<owner>|<repo>|<tag>|<pattern>",
						"github|<owner>|<repo>|<pattern>",
						"gitlab|<host>|<project/path>|<pattern>",
						"forgejo|<host>|<owner>|<repo>|<pattern>",
						"static|<url>",
					} {
						ui.Text(c, format).FontSize(12).TextColor(t.TextMuted)
					}
				})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if ui.Button(c, "Use embedded").Clicked() {
					a.saveSource(true)
				}
				ui.Spacer(c)
				if ui.Button(c, "Cancel").Clicked() {
					a.sourceOpen = false
				}
				if ui.PrimaryButton(c, "Save Source").Clicked() {
					a.saveSource(false)
				}
			})
		})
	})
}

func (a *App) settingsModalView(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.settingsOpen, func() {
		ui.Column(c).Width(480).Gap(14).Children(func() {
			ui.Text(c, "Settings").FontSize(16).Bold()
			ui.Field(c, "Apps folder", func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c, &a.cfgAppsDir).
						Grow(1).
						Placeholder("~/Applications (default)")
					ui.Button(c, "Browse…").OnClick(a.browseAppsDir)
				})
			}).Description("Where installed AppImages are stored. Leave blank for ~/Applications.")
			ui.Field(c, "Keep old versions", func() {
				ui.Switch(c, &a.cfgKeepOld)
			}).Description("Save a .old backup when replacing an updated AppImage.")
			ui.Field(c, "Check for updates on startup", func() {
				ui.Switch(c, &a.cfgCheckStartup)
			}).Description("Check in the background when the app opens and notify if updates are ready.")
			if a.settingsErr != "" {
				ui.Text(c, a.settingsErr).FontSize(12).TextColor(t.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "Cancel").Clicked() {
					a.settingsOpen = false
				}
				if ui.PrimaryButton(c, "Save Settings").Clicked() {
					a.saveSettings()
				}
			})
		})
	})
}

func valueOr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func sourceDisplay(app store.App) string {
	if app.UpdateInfo == "" {
		return "None"
	}
	if app.UpdateInfoUser {
		return app.UpdateInfo + " (user)"
	}
	return app.UpdateInfo + " (embedded)"
}

func formatTimestamp(ts time.Time) string {
	if ts.IsZero() {
		return "-"
	}
	return ts.Local().Format("2006-01-02 15:04")
}

func phaseLabel(phase string) string {
	switch phase {
	case "delta":
		return "Applying delta update…"
	case "download":
		return "Downloading update…"
	case "verify":
		return "Verifying download…"
	case "install":
		return "Installing update…"
	default:
		return "Updating…"
	}
}
