package gui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"apman.naz.ovh/internal/store"
	"apman.naz.ovh/internal/updater"
	"github.com/egoist/mygo"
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
		a.requestInstallConfirm(files)
	}
	dragOver := root.FileDragOver()

	root.Children(func() {
		a.titlebarView(c)

		a.router.View(c, func(r *ui.Route) {
			switch {
			case r.Match("/apps/{id}"):
				id := r.Param("id")
				app, ok := a.appByID(id)
				if !ok && a.lastViewedApp.ID == id {
					app = a.lastViewedApp
					ok = true
				}
				if !ok {
					r.Title("Installed Apps")
					a.homePageView(c)
					return
				}
				if found, exists := a.appByID(id); exists {
					a.lastViewedApp = found
				}
				r.Title(app.Name)
				a.detailPageView(c, app)
			default:
				r.Title("Installed Apps")
				a.homePageView(c)
			}
		}).Grow(1)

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

	a.installConfirmModalView(c)
	a.binLinkModalView(c)
	a.removeModalView(c)
	a.sourceModalView(c)
	a.settingsModalView(c)
	ui.AlertDialog(c, &a.alertOpen, a.alertTitle, a.alertMessage, "OK")
}

type titlebarConfig struct {
	title     string
	subtitle  string
	showBrand bool
	height    float32
	buttons   mygo.WindowButtons
	maximized bool
	minimize  func()
	toggleMax func()
	close     func()
}

func (a *App) titlebarView(c *ui.Context) {
	renderTitlebar(c, titlebarConfig{
		title:     "apman",
		subtitle:  "AppImage Manager",
		showBrand: true,
		height:    38,
		buttons:   a.windowButtons,
		maximized: a.maximized,
		minimize:  a.minimizeWindow,
		toggleMax: a.toggleMaximize,
		close:     a.closeWindow,
	})
}

func renderTitlebar(c *ui.Context, cfg titlebarConfig) {
	t := c.Theme()
	titleColor := t.Text
	if !c.WindowActive() {
		titleColor = t.TextMuted
	}
	height := cfg.height
	if height <= 0 {
		height = 38
	}

	ui.Row(c).
		Height(height).
		Padding(0, 8, 0, 12).
		Gap(10).
		AlignItems(ui.Center).
		Background(t.Surface).
		BorderWidth(0, 0, 1, 0).
		BorderColor(t.Border).
		DragWindow().
		Children(func() {
			if len(cfg.buttons.Start) > 0 {
				renderWindowButtons(c, cfg.buttons.Start, cfg)
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if cfg.showBrand && iconApmanBrand != nil {
					ui.Image(c, iconApmanBrand).Size(18, 18).Fit(ui.Contain)
				}
				ui.Text(c, cfg.title).FontSize(13).Bold().TextColor(titleColor).Unselectable()
				if cfg.subtitle != "" {
					ui.Text(c, cfg.subtitle).FontSize(12).TextColor(t.TextMuted).Unselectable()
				}
			})
			ui.Spacer(c)
			if len(cfg.buttons.End) > 0 {
				renderWindowButtons(c, cfg.buttons.End, cfg)
			}
		})
}

func renderWindowButtons(c *ui.Context, buttons []string, cfg titlebarConfig) {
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
				action = cfg.minimize
			case "maximize":
				if cfg.maximized {
					label = "Restore"
					svg = iconWinRestore
				} else {
					label = "Maximize"
					svg = iconWinMaximize
				}
				action = cfg.toggleMax
			case "close":
				label = "Close"
				svg = iconWinClose
				action = cfg.close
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

func (a *App) homePageView(c *ui.Context) {
	t := c.Theme()
	availCount := a.availableUpdateCount()
	updateAllLabel := "Update all"
	if availCount > 0 {
		updateAllLabel = fmt.Sprintf("Update all (%d)", availCount)
	}

	ui.Column(c).Fill().Children(func() {
		ui.Row(c).
			Padding(10, 16).
			Gap(8).
			AlignItems(ui.Center).
			Background(t.Background).
			BorderWidth(0, 0, 1, 0).
			BorderColor(t.Border).
			Children(func() {
				ui.PrimaryButton(c, "Add AppImage").
					Disabled(a.installing).
					OnClick(a.openAddDialog)

				ui.Spacer(c)

				if a.checkingAll {
					ui.Spinner(c).Label("Checking for updates")
				}

				ui.Button(c, "Check for updates").
					Disabled(a.checkingAll || len(a.apps) == 0).
					OnClick(func() { a.checkAll(false) })

				if availCount > 0 {
					ui.PrimaryButton(c, updateAllLabel).
						Disabled(a.updatingAll).
						OnClick(a.updateAll)
				} else {
					ui.Button(c, updateAllLabel).Disabled(true)
				}

				ui.Button(c, "Settings").
					OnClick(a.openSettingsModal)
			})

		if a.showHandlerPrompt {
			a.handlerPermissionBannerView(c)
		}

		if len(a.apps) == 0 {
			a.emptyView(c)
			return
		}

		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).AlignItems(ui.Center).Padding(20, 24).Children(func() {
				ui.Column(c).WidthPercent(100).MaxWidth(680).Gap(10).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "Installed Apps").FontSize(13).Bold().TextColor(t.TextMuted)
						ui.Badge(c, fmt.Sprintf("%d", len(a.apps)))
						ui.Spacer(c)
						if availCount > 0 {
							label := "1 update available"
							if availCount > 1 {
								label = fmt.Sprintf("%d updates available", availCount)
							}
							ui.Badge(c, label).Background(t.Accent).TextColor(t.AccentText)
						}
					})

					ui.Column(c).Gap(8).Children(func() {
						for _, item := range a.apps {
							app := item
							row := ui.ButtonBase(c.Key("app-"+app.ID)).
								AlignSelf(ui.Stretch).
								Justify(ui.Start).
								AlignItems(ui.Center).
								Padding(12, 16).
								Gap(14).
								Radius(10).
								Background(t.Surface).
								Border(1, t.Border).
								Cursor(ui.CursorPointer).
								Label(app.Name)
							if row.Pressed() {
								row.Background(t.SurfacePressed).Border(1, t.Accent.Alpha(0.55))
							} else if row.Hovered() {
								row.Background(t.SurfaceHover).Border(1, t.Accent.Alpha(0.45))
							}
							row.OnClick(func() {
								a.openAppDetails(app)
							})
							row.Children(func() {
								renderAppIcon(c, a.icons.get(app.IconFile), app.Name, 44)
								ui.Column(c).Grow(1).Gap(2).Children(func() {
									ui.Text(c, app.Name).FontSize(15).Bold().SingleLine()
									ui.Text(c, valueOr(app.Version, "No version")).
										FontSize(12).
										TextColor(t.TextMuted).
										SingleLine()
								})
								ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
									a.homeStatusBadgeView(c, app)
									ui.Icon(c, iconChevronRight).Size(14, 14).TextColor(t.TextMuted)
								})
							})
						}
					})
				})
			})
		})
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

func (a *App) detailPageView(c *ui.Context, app store.App) {
	t := c.Theme()
	chk, hasCheck := a.checks[app.ID]
	prog, isUpdating := a.updating[app.ID]
	isChecking := a.checkingIDs[app.ID]

	ui.Column(c).Fill().Children(func() {
		ui.Row(c).
			Padding(10, 16).
			Gap(10).
			AlignItems(ui.Center).
			Background(t.Background).
			BorderWidth(0, 0, 1, 0).
			BorderColor(t.Border).
			Children(func() {
				back := ui.ButtonBase(c.Key("nav-back")).
					Padding(6, 12).
					Gap(6).
					AlignItems(ui.Center).
					Radius(6).
					Background(t.Surface).
					Border(1, t.Border).
					Cursor(ui.CursorPointer).
					Label("Back")
				if back.Pressed() {
					back.Background(t.SurfacePressed)
				} else if back.Hovered() {
					back.Background(t.SurfaceHover)
				}
				back.OnClick(a.goBack)
				back.Children(func() {
					ui.Icon(c, iconArrowLeft).Size(14, 14).TextColor(t.Text)
					ui.Text(c, "Back").FontSize(13).TextColor(t.Text)
				})

				ui.Spacer(c)

				a.statusBadgeView(c, app)
			})

		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).AlignItems(ui.Center).Padding(24).Children(func() {
				ui.Column(c).WidthPercent(100).MaxWidth(640).Gap(18).Children(func() {
					ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
						renderAppIcon(c, a.icons.get(app.IconFile), app.Name, 64)
						ui.Column(c).Grow(1).Gap(4).Children(func() {
							ui.Text(c, app.Name).FontSize(22).Bold()
							ui.Text(c, fmt.Sprintf("%s  •  %s", valueOr(app.Version, "No version"), valueOr(app.Arch, "Unknown arch"))).
								TextColor(t.TextMuted)
						})
					})

					ui.Row(c).Gap(8).Wrap().Children(func() {
						if hasCheck && chk.Status == updater.StatusAvailable {
							ui.Button(c, "Open").
								Disabled(isUpdating).
								OnClick(func() { a.openSelectedApp(app) })
							ui.PrimaryButton(c, "Update").
								Disabled(isUpdating).
								OnClick(func() { a.updateOne(app.ID) })
						} else {
							ui.PrimaryButton(c, "Open").
								Disabled(isUpdating).
								OnClick(func() { a.openSelectedApp(app) })
							ui.Button(c, "Update").Disabled(true)
						}

						ui.Button(c, "Check").
							Disabled(isChecking || a.checkingAll || isUpdating).
							OnClick(func() { a.checkOne(app) })

						ui.Button(c, "Update source").
							Disabled(isUpdating).
							OnClick(func() { a.openSourceModal(app) })

						ui.Button(c, "CLI command").
							Disabled(isUpdating).
							OnClick(func() { a.openBinLinkModal(app) })

						dangerButton(c, "Remove").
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
						Radius(10).
						Background(t.Surface).
						Border(1, t.Border).
						Children(func() {
							detailSelectableRow(c, "Path", app.Path)
							detailSelectableRow(c, "Architecture", valueOr(app.Arch, "-"))
							detailSelectableRow(c, "Version", valueOr(app.Version, "-"))
							detailSelectableRow(c, "CLI command", binLinkDisplay(app))
							detailSelectableRow(c, "Update source", sourceDisplay(app))
							detailSelectableRow(c, "Installed", formatTimestamp(app.InstalledAt))
							detailSelectableRow(c, "Updated", formatTimestamp(app.UpdatedAt))
						})
				})
			})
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

func (a *App) homeStatusBadgeView(c *ui.Context, app store.App) {
	t := c.Theme()
	if _, active := a.updating[app.ID]; active {
		ui.Badge(c, "Updating…").Background(t.Accent).TextColor(t.AccentText)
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
		ui.Badge(c, "Update available").Background(t.Accent).TextColor(t.AccentText)
	case updater.StatusUpToDate:
		ui.Badge(c, "Up to date").Background(t.Success.Alpha(0.18)).TextColor(t.Success)
	case updater.StatusNoSource:
		ui.Badge(c, "No source")
	case updater.StatusUnsupported:
		ui.Badge(c, "Unsupported").Background(t.Warning.Alpha(0.18)).TextColor(t.Warning)
	case updater.StatusError:
		ui.Badge(c, "Check failed").Background(t.Danger.Alpha(0.18)).TextColor(t.Danger)
	}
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

func (a *App) handlerPermissionBannerView(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).
		Padding(8, 14).
		Gap(10).
		AlignItems(ui.Center).
		Background(t.Surface).
		BorderWidth(0, 0, 1, 0).
		BorderColor(t.Border).
		Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "Open .AppImage files with apman?").FontSize(13).Bold()
				ui.Text(c, "Register apman so clicking any .AppImage opens a quick install window.").
					FontSize(12).
					TextColor(t.TextMuted)
			})
			dangerButton(c, "Not now").OnClick(a.dismissFileHandlerPrompt)
			ui.PrimaryButton(c, "Allow").OnClick(a.allowFileHandler)
		})
}

func (a *App) installConfirmModalView(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.confirmInstallOpen, func() {
		if a.confirmInstallLoading {
			ui.Column(c).Width(400).Center().Padding(16).Gap(12).Children(func() {
				ui.Spinner(c).Label("Inspecting AppImage")
				ui.Text(c, "Inspecting AppImage…").TextColor(t.TextMuted)
			})
			return
		}
		if len(a.confirmInstallItems) == 0 {
			ui.Column(c).Width(380).Gap(12).Children(func() {
				ui.Text(c, "Nothing to install").FontSize(16).Bold()
				ui.Row(c).Justify(ui.End).Children(func() {
					dangerButton(c, "Cancel").OnClick(a.cancelInstallConfirm)
				})
			})
			return
		}

		if len(a.confirmInstallItems) == 1 {
			cand := a.confirmInstallItems[0]
			ui.Column(c).Width(440).Gap(14).Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					renderAppIcon(c, cand.Icon, cand.Name, 56)
					ui.Column(c).Grow(1).Gap(3).Children(func() {
						ui.Text(c, valueOr(cand.Name, cand.FileName)).FontSize(17).Bold()
						if cand.Err == nil {
							meta := fmt.Sprintf("%s  •  %s  •  %s",
								valueOr(cand.Version, "No version"),
								valueOr(cand.Arch, "Unknown arch"),
								formatFileSize(cand.Size),
							)
							ui.Text(c, meta).FontSize(12).TextColor(t.TextMuted)
						}
						if cand.Comment != "" {
							ui.Text(c, cand.Comment).FontSize(12).TextColor(t.TextMuted).SingleLine()
						}
					})
				})

				ui.Column(c).
					Padding(10, 12).
					Gap(6).
					Radius(8).
					Background(t.Surface).
					Border(1, t.Border).
					Children(func() {
						detailRowView(c, "File", cand.Path)
						if cand.Err == nil {
							detailRowView(c, "Update source", valueOr(cand.UpdateInfo, "None embedded"))
						}
					})

				switch {
				case cand.Err != nil:
					ui.Row(c).
						Padding(10, 12).
						Radius(8).
						Background(t.Danger.Alpha(0.10)).
						Border(1, t.Danger.Alpha(0.35)).
						Children(func() {
							ui.Text(c, cand.Err.Error()).FontSize(12).TextColor(t.Danger)
						})
				case cand.AlreadyInstalled:
					msg := fmt.Sprintf("%s is already installed as %s.", cand.Name, cand.InstalledApp.ID)
					if canReplaceCandidate(cand) {
						msg = fmt.Sprintf("%s %s is already installed. Replace with %s?", cand.Name, valueOr(cand.InstalledApp.Version, "(unknown)"), valueOr(cand.Version, "(unknown)"))
					}
					ui.Row(c).
						Padding(10, 12).
						Radius(8).
						Background(t.Accent.Alpha(0.10)).
						Border(1, t.Accent.Alpha(0.35)).
						Children(func() {
							ui.Text(c, msg).FontSize(12)
						})
					if canReplaceCandidate(cand) {
						ui.Checkbox(c, &a.confirmInstallMove, "Move original file to Apps folder")
					}
				default:
					if cand.PayloadWarning != "" {
						ui.Text(c, "Note: "+cand.PayloadWarning).FontSize(12).TextColor(t.Warning)
					}
					ui.Checkbox(c, &a.confirmInstallMove, "Move original file to Apps folder")
					cliLinkOptionView(c, &a.confirmInstallLink, &a.confirmInstallBinName, cand.SuggestedBin, a.binDirInPATH)
					if a.confirmInstallErr != "" {
						ui.Text(c, a.confirmInstallErr).FontSize(12).TextColor(t.Danger)
					}
				}

				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if cand.Err == nil && a.openCandidateDetails != nil {
						seeDetailsButton(c, nil).OnClick(func() {
							a.openCandidateDetails(cand)
						})
					}
					ui.Spacer(c)
					dangerButton(c, "Cancel").OnClick(a.cancelInstallConfirm)
					if cand.AlreadyInstalled {
						if canReplaceCandidate(cand) {
							ui.Button(c, "Open").
								Disabled(cand.Terminal).
								OnClick(func() {
									a.confirmInstallOpen = false
									a.confirmInstallItems = nil
									a.selectedID = cand.InstalledApp.ID
									a.openSelectedApp(cand.InstalledApp)
								})
							ui.PrimaryButton(c, "Replace existing").OnClick(func() {
								a.replaceCandidate(cand, a.confirmInstallMove)
							})
						} else {
							ui.PrimaryButton(c, "Open").
								Disabled(cand.Terminal).
								OnClick(func() {
									a.confirmInstallOpen = false
									a.confirmInstallItems = nil
									a.selectedID = cand.InstalledApp.ID
									a.openSelectedApp(cand.InstalledApp)
								})
						}
					} else if cand.Err == nil {
						ui.PrimaryButton(c, "Install").OnClick(a.confirmAndInstall)
					}
				})
			})
			return
		}

		readyCount := 0
		for _, cand := range a.confirmInstallItems {
			if cand.Err == nil && !cand.AlreadyInstalled {
				readyCount++
			}
		}

		ui.Column(c).Width(500).Gap(12).Children(func() {
			ui.Text(c, fmt.Sprintf("Install %d AppImages?", len(a.confirmInstallItems))).FontSize(16).Bold()
			ui.Scroll(c).MaxHeight(260).Gap(8).Children(func() {
				for _, item := range a.confirmInstallItems {
					cand := item
					ui.Row(c.Key(cand.Path)).
						Padding(10, 12).
						Gap(10).
						AlignItems(ui.Center).
						Radius(8).
						Background(t.Surface).
						Border(1, t.Border).
						Children(func() {
							renderAppIcon(c, cand.Icon, cand.Name, 32)
							ui.Column(c).Grow(1).Gap(2).Children(func() {
								ui.Text(c, valueOr(cand.Name, cand.FileName)).Bold().SingleLine()
								if cand.Err != nil {
									ui.Text(c, cand.Err.Error()).FontSize(12).TextColor(t.Danger).SingleLine()
								} else {
									ui.Text(c, fmt.Sprintf("%s  •  %s", valueOr(cand.Version, "No version"), formatFileSize(cand.Size))).
										FontSize(12).TextColor(t.TextMuted).SingleLine()
								}
							})
							if cand.AlreadyInstalled {
								ui.Badge(c, "Already installed")
							} else if cand.Err != nil {
								ui.Badge(c, "Error").Background(t.Danger.Alpha(0.18)).TextColor(t.Danger)
							}
							if cand.Err == nil && a.openCandidateDetails != nil {
								seeDetailsButton(c, cand.Path).OnClick(func() {
									a.openCandidateDetails(cand)
								})
							}
						})
				}
			})

			if readyCount > 0 {
				ui.Checkbox(c, &a.confirmInstallMove, "Move original files to Apps folder")
			}

			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				dangerButton(c, "Cancel").OnClick(a.cancelInstallConfirm)
				installLabel := "Install"
				if readyCount > 0 {
					installLabel = fmt.Sprintf("Install (%d)", readyCount)
				}
				ui.PrimaryButton(c, installLabel).
					Disabled(readyCount == 0).
					OnClick(a.confirmAndInstall)
			})
		})
	})
}

func (a *App) binLinkModalView(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.binLinkOpen, func() {
		ui.Column(c).Width(460).Gap(12).Children(func() {
			ui.Text(c, "CLI command").FontSize(16).Bold()
			ui.Text(c, fmt.Sprintf("Create a symlink in ~/.local/bin so you can launch %s from your terminal.", a.binLinkApp)).
				FontSize(13).
				TextColor(t.TextMuted)
			if ui.TextInput(c, &a.binLinkInput).Placeholder("command-name").AutoFocus().Submitted() {
				a.saveBinLink(false)
			}
			ui.Text(c, fmt.Sprintf("Symlink: ~/.local/bin/%s", valueOr(strings.TrimSpace(a.binLinkInput), "…"))).
				FontSize(12).
				TextColor(t.TextMuted)
			if a.binLinkErr != "" {
				ui.Text(c, a.binLinkErr).FontSize(12).TextColor(t.Danger)
			}
			if !a.binDirInPATH {
				ui.Text(c, "Tip: add ~/.local/bin to PATH to run it by name.").
					FontSize(11).
					TextColor(t.TextMuted)
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if a.binLinkCur != "" {
					if dangerButton(c, "Remove link").Clicked() {
						a.saveBinLink(true)
					}
				}
				ui.Spacer(c)
				if dangerButton(c, "Cancel").Clicked() {
					a.binLinkOpen = false
				}
				if ui.PrimaryButton(c, "Save Command").Clicked() {
					a.saveBinLink(false)
				}
			})
		})
	})
}

func cliLinkOptionView(c *ui.Context, enabled *bool, name *string, placeholder string, binDirInPATH bool) {
	t := c.Theme()
	ui.Checkbox(c, enabled, "Create CLI command")
	if *enabled {
		ui.Column(c).WidthPercent(100).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Command").FontSize(12).TextColor(t.TextMuted)
				ui.TextInput(c, name).Grow(1).Label("Command name").Placeholder(valueOr(placeholder, "command-name"))
			})
			ui.Text(c, fmt.Sprintf("Symlink: ~/.local/bin/%s", valueOr(strings.TrimSpace(*name), "…"))).
				FontSize(11).
				TextColor(t.TextMuted)
			if !binDirInPATH {
				ui.Text(c, "Tip: add ~/.local/bin to PATH to run it by name.").
					FontSize(11).
					TextColor(t.TextMuted)
			}
		})
	}
}

func binLinkDisplay(app store.App) string {
	if app.BinLink == "" {
		return "None"
	}
	return fmt.Sprintf("%s (%s)", filepath.Base(app.BinLink), app.BinLink)
}

func (a *App) removeModalView(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.removeOpen, func() {
		ui.Column(c).Width(420).Gap(14).Children(func() {
			ui.Text(c, fmt.Sprintf("Remove %s?", a.removeAppName)).FontSize(16).Bold()
			ui.Text(c, "This removes the application menu entry and extracted icon.").TextColor(t.TextMuted)
			ui.Checkbox(c, &a.removeKeepFile, "Keep the AppImage file")
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if dangerButton(c, "Cancel").Clicked() {
					a.removeOpen = false
				}
				if dangerButton(c, "Remove App").Clicked() {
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
				if dangerButton(c, "Cancel").Clicked() {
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
						Placeholder("~/.local/share/apman/apps (default)")
					ui.Button(c, "Browse…").OnClick(a.browseAppsDir)
				})
			}).Description("Where installed AppImages are stored. Leave blank for ~/.local/share/apman/apps.")
			ui.Field(c, "Keep old versions", func() {
				ui.Switch(c, &a.cfgKeepOld)
			}).Description("Save a .old backup when replacing an updated AppImage.")
			ui.Field(c, "Check for updates on startup", func() {
				ui.Switch(c, &a.cfgCheckStartup)
			}).Description("Check in the background when the app opens and notify if updates are ready.")
			ui.Field(c, "Open .AppImage files with apman", func() {
				ui.Switch(c, &a.cfgHandleAppImages)
			}).Description("Register a desktop entry and MIME handler so clicking any .AppImage opens the quick install window.")
			if a.settingsErr != "" {
				ui.Text(c, a.settingsErr).FontSize(12).TextColor(t.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if dangerButton(c, "Cancel").Clicked() {
					a.settingsOpen = false
				}
				if ui.PrimaryButton(c, "Save Settings").Clicked() {
					a.saveSettings()
				}
			})
		})
	})
}

func dangerButton(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	bg := ui.RGBA(220, 38, 38, 0.10)
	hoverBg := ui.RGBA(220, 38, 38, 0.17)
	pressBg := ui.RGBA(220, 38, 38, 0.25)
	border := ui.RGBA(220, 38, 38, 0.28)
	fg := ui.Hex("#991B1B")
	if t.Dark {
		bg = ui.RGBA(239, 68, 68, 0.16)
		hoverBg = ui.RGBA(239, 68, 68, 0.24)
		pressBg = ui.RGBA(239, 68, 68, 0.32)
		border = ui.RGBA(239, 68, 68, 0.36)
		fg = ui.Hex("#F87171")
	}

	btn := ui.Button(c, label).Background(bg).Border(1, border).TextColor(fg)
	if btn.Pressed() {
		btn.Background(pressBg)
	} else if btn.Hovered() {
		btn.Background(hoverBg)
	}
	return btn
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
