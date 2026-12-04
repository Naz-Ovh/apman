package gui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"apman.naz.ovh/internal/appimage"
	"apman.naz.ovh/internal/desktopentry"
	"apman.naz.ovh/internal/integrate"
	"apman.naz.ovh/internal/store"
	"apman.naz.ovh/internal/updater"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type installCandidate struct {
	Path             string
	FileName         string
	Size             int64
	SHA256           string
	Name             string
	Version          string
	Arch             string
	AppImageType     string
	UpdateInfo       string
	DesktopName      string
	Comment          string
	Categories       string
	Terminal         bool
	SuggestedBin     string
	Icon             iconAsset
	AlreadyInstalled bool
	InstalledApp     store.App
	Err              error
	PayloadWarning   string
}

func inspectCandidate(path string, installed []store.App) installCandidate {
	abs, err := filepath.Abs(path)
	if err != nil {
		return installCandidate{Path: path, FileName: filepath.Base(path), Name: filepath.Base(path), Err: err}
	}
	cand := installCandidate{
		Path:     abs,
		FileName: filepath.Base(abs),
		Name:     trimAppImageExt(filepath.Base(abs)),
	}
	st, err := os.Stat(abs)
	if err != nil {
		cand.Err = err
		return cand
	}
	if st.IsDir() {
		cand.Err = fmt.Errorf("%s is a directory", cand.FileName)
		return cand
	}
	cand.Size = st.Size()

	if sum, err := hashFileSHA256(abs); err == nil {
		cand.SHA256 = sum
	}

	info, err := appimage.Inspect(abs)
	if err != nil {
		if !errors.Is(err, appimage.ErrUnsupportedPayload) {
			cand.Err = err
			return cand
		}
		cand.PayloadWarning = err.Error()
	}
	if info != nil {
		cand.Name = valueOr(info.Name, cand.Name)
		cand.Version = info.Version
		cand.Arch = info.Arch
		cand.UpdateInfo = info.UpdateInfo
		cand.DesktopName = info.DesktopName
		cand.AppImageType = formatAppImageType(info)
		cand.SuggestedBin = integrate.SuggestBinName(cand.Name, info.DesktopFile)
		cand.Icon = decodeIconBytes(info.Icon, info.IconExt)

		if len(info.DesktopFile) > 0 {
			if entry, parseErr := desktopentry.Parse(info.DesktopFile); parseErr == nil {
				cand.Comment, _ = entry.Get(desktopentry.MainGroup, "Comment")
				cand.Categories, _ = entry.Get(desktopentry.MainGroup, "Categories")
				if term, ok := entry.Get(desktopentry.MainGroup, "Terminal"); ok {
					cand.Terminal = strings.EqualFold(strings.TrimSpace(term), "true")
				}
			}
		}
	}

	for _, app := range installed {
		if app.Path == abs || strings.EqualFold(app.Name, cand.Name) {
			cand.AlreadyInstalled = true
			cand.InstalledApp = app
			break
		}
	}
	return cand
}

func trimAppImageExt(base string) string {
	ext := filepath.Ext(base)
	if strings.EqualFold(ext, ".appimage") {
		return strings.TrimSuffix(base, ext)
	}
	return base
}

func formatAppImageType(info *appimage.Info) string {
	switch {
	case info.Type != appimage.TypeUnknown && info.PayloadKind != "":
		return fmt.Sprintf("Type %d (%s)", info.Type, info.PayloadKind)
	case info.Type != appimage.TypeUnknown:
		return fmt.Sprintf("Type %d", info.Type)
	case info.PayloadKind != "":
		return info.PayloadKind
	default:
		return ""
	}
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func formatFileSize(n int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

type detailWindowState struct {
	cand installCandidate

	getMove      func() bool
	setMove      func(bool)
	getBinLink   func() (bool, string)
	setBinLink   func(bool, string)
	binDirInPATH bool
	isInstalling func() bool
	installedApp func() (store.App, bool)
	installErr   func() string

	windowButtons  mygo.WindowButtons
	maximized      bool
	minimizeWindow func()
	toggleMaximize func()
	closeWindow    func()

	onInstall   func()
	onReplace   func()
	onCancel    func()
	onOpenApp   func(store.App)
	onOpenApman func(selectedID string)
}

func canReplaceCandidate(cand installCandidate) bool {
	return cand.AlreadyInstalled && cand.Err == nil && cand.InstalledApp.Path != "" && filepath.Clean(cand.Path) != filepath.Clean(cand.InstalledApp.Path)
}

func (d *detailWindowState) installedStatus() (store.App, bool) {
	if d.installedApp != nil {
		if app, ok := d.installedApp(); ok {
			return app, true
		}
	}
	if d.cand.AlreadyInstalled {
		return d.cand.InstalledApp, true
	}
	return store.App{}, false
}

func (d *detailWindowState) closeOrCancel() {
	if d.onCancel != nil {
		d.onCancel()
		return
	}
	if d.closeWindow != nil {
		d.closeWindow()
	}
}

func (d *detailWindowState) view(c *ui.Context) {
	t := c.Theme()
	cand := d.cand
	installedApp, isInstalled := d.installedStatus()
	justInstalled := false
	if d.installedApp != nil {
		_, justInstalled = d.installedApp()
	}
	upgradable := !justInstalled && canReplaceCandidate(cand) && d.onReplace != nil
	installing := d.isInstalling != nil && d.isInstalling()

	ui.Column(c).Fill().Background(t.Background).Children(func() {
		renderTitlebar(c, titlebarConfig{
			title:     valueOr(cand.Name, cand.FileName),
			subtitle:  "Details",
			height:    38,
			buttons:   d.windowButtons,
			maximized: d.maximized,
			minimize:  d.minimizeWindow,
			toggleMax: d.toggleMaximize,
			close:     d.closeWindow,
		})

		ui.Scroll(c).Grow(1).Padding(22).Gap(16).Children(func() {
			ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
				renderAppIcon(c, cand.Icon, cand.Name, 56)
				ui.Column(c).Grow(1).Gap(4).Children(func() {
					ui.Text(c, valueOr(cand.Name, cand.FileName)).FontSize(20).Bold()
					if cand.Comment != "" {
						ui.Text(c, cand.Comment).FontSize(13).TextColor(t.TextMuted)
					}
				})
				switch {
				case cand.Err != nil:
					ui.Badge(c, "Invalid AppImage").Background(t.Danger.Alpha(0.18)).TextColor(t.Danger)
				case justInstalled:
					ui.Badge(c, "Installed").Background(t.Success.Alpha(0.18)).TextColor(t.Success)
				case cand.AlreadyInstalled:
					ui.Badge(c, "Already installed").Background(t.Accent.Alpha(0.15)).TextColor(t.Accent)
				default:
					ui.Badge(c, "Ready to install")
				}
			})

			ui.Row(c).Gap(6).Wrap().Children(func() {
				if cand.Version != "" {
					ui.Badge(c, cand.Version)
				}
				if cand.Arch != "" {
					ui.Badge(c, cand.Arch)
				}
				if cand.Size > 0 {
					ui.Badge(c, formatFileSize(cand.Size))
				}
				if cand.AppImageType != "" {
					ui.Badge(c, cand.AppImageType)
				}
			})

			if cand.Err != nil {
				ui.Row(c).
					Padding(12, 14).
					Radius(8).
					Background(t.Danger.Alpha(0.10)).
					Border(1, t.Danger.Alpha(0.35)).
					Children(func() {
						ui.Text(c, cand.Err.Error()).TextColor(t.Danger)
					})
			} else {
				if cand.PayloadWarning != "" {
					ui.Row(c).
						Padding(10, 12).
						Radius(8).
						Background(t.Warning.Alpha(0.10)).
						Border(1, t.Warning.Alpha(0.35)).
						Children(func() {
							ui.Text(c, "Note: "+cand.PayloadWarning).FontSize(12).TextColor(t.Warning)
						})
				}
				if d.installErr != nil {
					if errMsg := d.installErr(); errMsg != "" {
						ui.Row(c).
							Padding(10, 12).
							Radius(8).
							Background(t.Danger.Alpha(0.10)).
							Border(1, t.Danger.Alpha(0.35)).
							Children(func() {
								ui.Text(c, errMsg).FontSize(12).TextColor(t.Danger)
							})
					}
				}

				ui.Column(c).
					Padding(16).
					Gap(10).
					Radius(8).
					Background(t.Surface).
					Border(1, t.Border).
					Children(func() {
						detailSelectableRow(c, "File", cand.Path)
						detailSelectableRow(c, "Size", fmt.Sprintf("%s (%d bytes)", formatFileSize(cand.Size), cand.Size))
						detailSelectableRow(c, "Version", valueOr(cand.Version, "-"))
						detailSelectableRow(c, "Architecture", valueOr(cand.Arch, "-"))
						detailSelectableRow(c, "Format", valueOr(cand.AppImageType, "-"))
						detailSelectableRow(c, "Update source", valueOr(cand.UpdateInfo, "None embedded"))
						detailSelectableRow(c, "SHA-256", valueOr(cand.SHA256, "-"))
						detailSelectableRow(c, "Desktop entry", valueOr(cand.DesktopName, "Generated"))
						if cand.Categories != "" {
							detailSelectableRow(c, "Categories", cand.Categories)
						}
						if cand.Terminal {
							detailSelectableRow(c, "Terminal", "Yes (runs in terminal)")
						}
					})

				if (!isInstalled || upgradable) && d.getMove != nil && d.setMove != nil {
					move := d.getMove()
					prev := move
					ui.Checkbox(c, &move, "Move original file to Apps folder")
					if move != prev {
						d.setMove(move)
					}
				}
				if !isInstalled && d.getBinLink != nil && d.setBinLink != nil {
					enabled, name := d.getBinLink()
					prevEnabled, prevName := enabled, name
					cliLinkOptionView(c, &enabled, &name, cand.SuggestedBin, d.binDirInPATH)
					if enabled != prevEnabled || name != prevName {
						d.setBinLink(enabled, name)
					}
				}
			}
		})

		ui.Row(c).
			Padding(12, 20).
			Gap(8).
			AlignItems(ui.Center).
			Background(t.Surface).
			BorderWidth(1, 0, 0, 0).
			BorderColor(t.Border).
			Children(func() {
				if d.onOpenApman != nil {
					ui.Button(c, "Open apman").OnClick(func() {
						d.onOpenApman(installedApp.ID)
					})
				}
				ui.Spacer(c)
				if upgradable {
					dangerButton(c, "Cancel").
						Disabled(installing).
						OnClick(d.closeOrCancel)
					ui.Button(c, "Open").
						Disabled(cand.Terminal || installing).
						OnClick(func() {
							if d.onOpenApp != nil {
								d.onOpenApp(installedApp)
							}
						})
					ui.PrimaryButton(c, "Replace existing").
						Disabled(installing).
						OnClick(func() {
							d.onReplace()
						})
				} else if isInstalled {
					dangerButton(c, "Close").OnClick(d.closeOrCancel)
					ui.PrimaryButton(c, "Open").
						Disabled(cand.Terminal).
						OnClick(func() {
							if d.onOpenApp != nil {
								d.onOpenApp(installedApp)
							}
						})
				} else if cand.Err != nil {
					dangerButton(c, "Cancel").OnClick(d.closeOrCancel)
				} else {
					dangerButton(c, "Cancel").
						Disabled(installing).
						OnClick(d.closeOrCancel)
					ui.PrimaryButton(c, "Install").
						Disabled(installing).
						OnClick(func() {
							if d.onInstall != nil {
								d.onInstall()
							}
						})
				}
			})
	})
}

func detailSelectableRow(c *ui.Context, label, val string) {
	t := c.Theme()
	ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(120).Shrink(0).TextColor(t.TextMuted).FontSize(13)
		ui.Text(c, val).Grow(1).FontSize(13).Selectable()
	})
}

type previewSession struct {
	version string
	ctx     context.Context
	cancel  context.CancelFunc
	upd     *updater.Updater

	paths         []string
	loading       bool
	items         []installCandidate
	moveFile      bool
	createBinLink bool
	binName       string
	binDirInPATH  bool
	installing    bool
	installedApps map[string]store.App
	installErr    string

	windowButtons mygo.WindowButtons
	dispatch      func(func())
	closePreview  func()
	openDetails   func(cand installCandidate)
	openApman     func(selectedID string)
	launchApp     func(path string) error
}

func newPreviewSession(ctx context.Context, cancel context.CancelFunc, upd *updater.Updater, version string, paths []string) *previewSession {
	return &previewSession{
		version:       version,
		ctx:           ctx,
		cancel:        cancel,
		upd:           upd,
		paths:         append([]string(nil), paths...),
		loading:       true,
		installedApps: make(map[string]store.App),
		windowButtons: mygo.WindowButtons{End: []string{"close"}},
		dispatch:      func(fn func()) { fn() },
	}
}

func (p *previewSession) startInspect() {
	paths := append([]string(nil), p.paths...)
	go func() {
		var installed []store.App
		var binDirInPATH bool
		_ = p.upd.WithManager(func(m *integrate.Manager) error {
			installed = m.DB.List()
			binDirInPATH = integrate.IsBinDirInPATH(m.Paths.BinDir)
			return nil
		})
		items := make([]installCandidate, 0, len(paths))
		for _, path := range paths {
			if p.ctx.Err() != nil {
				return
			}
			items = append(items, inspectCandidate(path, installed))
		}
		p.dispatch(func() {
			p.items = items
			p.binDirInPATH = binDirInPATH
			if len(items) == 1 {
				p.binName = items[0].SuggestedBin
				p.createBinLink = items[0].Terminal
			}
			p.loading = false
		})
	}()
}

func (p *previewSession) installCandidates(targets []installCandidate) {
	if p.installing || len(targets) == 0 {
		return
	}
	var ready []installCandidate
	for _, cand := range targets {
		if cand.Err != nil || cand.AlreadyInstalled {
			continue
		}
		if _, ok := p.installedApps[cand.Path]; ok {
			continue
		}
		ready = append(ready, cand)
	}
	if len(ready) == 0 {
		return
	}
	binName := ""
	if len(p.items) == 1 && len(ready) == 1 && p.createBinLink {
		valid, err := integrate.ValidateBinName(p.binName)
		if err != nil {
			p.installErr = err.Error()
			return
		}
		binName = valid
	}
	p.installing = true
	p.installErr = ""
	move := p.moveFile
	go func() {
		installedNow := make(map[string]store.App)
		var errs []string
		for _, cand := range ready {
			if p.ctx.Err() != nil {
				break
			}
			var app store.App
			err := p.upd.WithManager(func(m *integrate.Manager) error {
				var e error
				app, e = m.Install(cand.Path, integrate.InstallOptions{Move: move, BinName: binName})
				return e
			})
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", cand.FileName, err))
				continue
			}
			installedNow[cand.Path] = app
		}
		p.dispatch(func() {
			p.installing = false
			for src, app := range installedNow {
				p.installedApps[src] = app
			}
			p.installErr = strings.Join(errs, "\n")
		})
	}()
}

func (p *previewSession) replaceCandidate(cand installCandidate) {
	if p.installing || !canReplaceCandidate(cand) {
		return
	}
	p.installing = true
	p.installErr = ""
	move := p.moveFile
	go func() {
		var replaced store.App
		err := p.upd.WithManager(func(m *integrate.Manager) error {
			var e error
			replaced, e = m.ReplaceWithOptions(cand.InstalledApp.ID, cand.Path, integrate.InstallOptions{Move: move})
			return e
		})
		p.dispatch(func() {
			p.installing = false
			if err != nil {
				p.installErr = fmt.Sprintf("%s: %v", cand.FileName, err)
				return
			}
			p.installedApps[cand.Path] = replaced
		})
	}()
}

func (p *previewSession) openAndClose(app store.App) {
	if p.launchApp == nil {
		return
	}
	go func() {
		if err := p.launchApp(app.Path); err != nil {
			p.dispatch(func() {
				p.installErr = fmt.Sprintf("Could not launch %s: %v", app.Name, err)
			})
			return
		}
		p.dispatch(func() {
			if p.closePreview != nil {
				p.closePreview()
			}
		})
	}()
}

func onlyCloseButtons(wb mygo.WindowButtons) mygo.WindowButtons {
	var out mygo.WindowButtons
	for _, name := range wb.Start {
		if name == "close" {
			out.Start = []string{"close"}
			return out
		}
	}
	for _, name := range wb.End {
		if name == "close" {
			out.End = []string{"close"}
			return out
		}
	}
	out.End = []string{"close"}
	return out
}

func seeDetailsButton(c *ui.Context, key any) ui.Element {
	if key != nil {
		c = c.Key(key)
	}
	return ui.Button(c, "See details").FontSize(12).Padding(4, 10)
}

func (p *previewSession) minimalView(c *ui.Context) {
	t := c.Theme()

	ui.Column(c).Fill().Background(t.Background).Children(func() {
		renderTitlebar(c, titlebarConfig{
			title:     "apman",
			showBrand: true,
			height:    36,
			buttons:   onlyCloseButtons(p.windowButtons),
			close:     p.closePreview,
		})

		if p.loading {
			ui.Column(c).Grow(1).Center().Padding(24).Gap(12).Children(func() {
				ui.Spinner(c).Label("Inspecting AppImage")
				ui.Text(c, "Inspecting AppImage…").TextColor(t.TextMuted)
			})
			return
		}

		if len(p.items) == 1 {
			p.singleMinimalView(c, p.items[0])
			return
		}
		p.multiMinimalView(c)
	})
}

func (p *previewSession) singleMinimalView(c *ui.Context, cand installCandidate) {
	t := c.Theme()
	installedApp, justInstalled := p.installedApps[cand.Path]

	ui.Column(c).Grow(1).Center().Padding(18, 24).Gap(10).Children(func() {
		renderAppIcon(c, cand.Icon, cand.Name, 64)

		ui.Column(c).AlignItems(ui.Center).Gap(3).Children(func() {
			ui.Text(c, valueOr(cand.Name, cand.FileName)).FontSize(18).Bold().TextAlign(ui.Center)
			if cand.Err == nil {
				meta := fmt.Sprintf("%s  •  %s  •  %s",
					valueOr(cand.Version, "No version"),
					valueOr(cand.Arch, "Unknown arch"),
					formatFileSize(cand.Size),
				)
				ui.Text(c, meta).FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center)
			}
			if cand.Comment != "" {
				ui.Text(c, cand.Comment).FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center).SingleLine()
			}
		})

		switch {
		case cand.Err != nil:
			ui.Row(c).
				Padding(8, 12).
				Radius(8).
				Background(t.Danger.Alpha(0.10)).
				Border(1, t.Danger.Alpha(0.35)).
				Children(func() {
					ui.Text(c, cand.Err.Error()).FontSize(12).TextColor(t.Danger)
				})
			dangerButton(c, "Cancel").OnClick(func() {
				if p.closePreview != nil {
					p.closePreview()
				}
			})

		case justInstalled:
			statusLabel := "Installed to app menu"
			if cand.AlreadyInstalled {
				statusLabel = "Replaced existing app"
			}
			ui.Badge(c, statusLabel).
				Background(t.Success.Alpha(0.18)).
				TextColor(t.Success)
			if installedApp.BinLink != "" {
				ui.Badge(c, "CLI: "+filepath.Base(installedApp.BinLink))
			}
			if p.installErr != "" {
				ui.Text(c, p.installErr).FontSize(12).TextColor(t.Danger).TextAlign(ui.Center)
			}
			ui.Row(c).Gap(8).Center().Children(func() {
				ui.PrimaryButton(c, "Open").
					Disabled(cand.Terminal).
					OnClick(func() { p.openAndClose(installedApp) })
				if p.openApman != nil {
					ui.Button(c, "Open apman").OnClick(func() { p.openApman(installedApp.ID) })
				}
				dangerButton(c, "Close").OnClick(func() {
					if p.closePreview != nil {
						p.closePreview()
					}
				})
			})
			if p.openDetails != nil {
				seeDetailsButton(c, nil).OnClick(func() { p.openDetails(cand) })
			}

		case p.installing:
			ui.Row(c).Gap(8).Center().Children(func() {
				ui.Spinner(c).Label("Installing " + cand.Name)
				ui.Text(c, "Installing "+cand.Name+"…").TextColor(t.TextMuted)
			})

		case cand.AlreadyInstalled:
			badge := "Already installed"
			if canReplaceCandidate(cand) && (cand.InstalledApp.Version != "" || cand.Version != "") {
				badge = fmt.Sprintf("Installed %s → %s", valueOr(cand.InstalledApp.Version, "?"), valueOr(cand.Version, "?"))
			}
			ui.Badge(c, badge).
				Background(t.Accent.Alpha(0.15)).
				TextColor(t.Accent)
			if p.installErr != "" {
				ui.Text(c, p.installErr).FontSize(12).TextColor(t.Danger).TextAlign(ui.Center)
			}
			if canReplaceCandidate(cand) {
				ui.Checkbox(c, &p.moveFile, "Move original file to Apps folder")
			}
			ui.Row(c).Gap(8).Center().Children(func() {
				dangerButton(c, "Cancel").OnClick(func() {
					if p.closePreview != nil {
						p.closePreview()
					}
				})
				if canReplaceCandidate(cand) {
					ui.Button(c, "Open").
						Disabled(cand.Terminal).
						OnClick(func() { p.openAndClose(cand.InstalledApp) })
					ui.PrimaryButton(c, "Replace existing").OnClick(func() {
						p.replaceCandidate(cand)
					})
				} else {
					ui.PrimaryButton(c, "Open").
						Disabled(cand.Terminal).
						OnClick(func() { p.openAndClose(cand.InstalledApp) })
				}
			})
			ui.Row(c).Gap(8).Center().Children(func() {
				if p.openDetails != nil {
					seeDetailsButton(c, nil).OnClick(func() { p.openDetails(cand) })
				}
				if p.openApman != nil {
					ui.Button(c, "Open apman").FontSize(12).Padding(4, 10).
						OnClick(func() { p.openApman(cand.InstalledApp.ID) })
				}
			})

		default:
			if p.installErr != "" {
				ui.Text(c, p.installErr).FontSize(12).TextColor(t.Danger).TextAlign(ui.Center)
			} else if cand.PayloadWarning != "" {
				ui.Text(c, "Note: "+cand.PayloadWarning).FontSize(11).TextColor(t.Warning).TextAlign(ui.Center)
			}
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				ui.Checkbox(c, &p.moveFile, "Move original file to Apps folder")
				cliLinkOptionView(c, &p.createBinLink, &p.binName, cand.SuggestedBin, p.binDirInPATH)
			})
			ui.Row(c).Gap(10).Center().Children(func() {
				dangerButton(c, "Cancel").OnClick(func() {
					if p.closePreview != nil {
						p.closePreview()
					}
				})
				ui.PrimaryButton(c, "Install").OnClick(func() {
					p.installCandidates([]installCandidate{cand})
				})
			})
			if p.openDetails != nil {
				seeDetailsButton(c, nil).OnClick(func() { p.openDetails(cand) })
			}
		}
	})
}

func (p *previewSession) multiMinimalView(c *ui.Context) {
	t := c.Theme()
	readyCount := 0
	for _, cand := range p.items {
		if _, ok := p.installedApps[cand.Path]; ok {
			continue
		}
		if cand.Err == nil && !cand.AlreadyInstalled {
			readyCount++
		}
	}

	ui.Column(c).Grow(1).Padding(16, 20).Gap(12).Children(func() {
		ui.Text(c, fmt.Sprintf("Install %d AppImages", len(p.items))).FontSize(17).Bold()

		ui.Scroll(c).Grow(1).Gap(8).Children(func() {
			for _, item := range p.items {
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
						if _, ok := p.installedApps[cand.Path]; ok {
							ui.Badge(c, "Installed").Background(t.Success.Alpha(0.18)).TextColor(t.Success)
						} else if cand.AlreadyInstalled {
							ui.Badge(c, "Already installed")
						} else if cand.Err != nil {
							ui.Badge(c, "Error").Background(t.Danger.Alpha(0.18)).TextColor(t.Danger)
						}
						if cand.Err == nil && p.openDetails != nil {
							seeDetailsButton(c, cand.Path).OnClick(func() { p.openDetails(cand) })
						}
					})
			}
		})

		if p.installErr != "" {
			ui.Text(c, p.installErr).FontSize(12).TextColor(t.Danger)
		}

		ui.Checkbox(c, &p.moveFile, "Move original files to Apps folder")

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if p.openApman != nil {
				ui.Button(c, "Open apman").OnClick(func() { p.openApman("") })
			}
			ui.Spacer(c)
			if readyCount == 0 && len(p.installedApps) > 0 {
				dangerButton(c, "Close").OnClick(func() {
					if p.closePreview != nil {
						p.closePreview()
					}
				})
			} else {
				dangerButton(c, "Cancel").Disabled(p.installing).OnClick(func() {
					if p.closePreview != nil {
						p.closePreview()
					}
				})
				installLabel := "Install"
				if readyCount > 0 {
					installLabel = fmt.Sprintf("Install (%d)", readyCount)
				}
				ui.PrimaryButton(c, installLabel).
					Disabled(readyCount == 0 || p.installing).
					OnClick(func() { p.installCandidates(p.items) })
			}
		})
	})
}
