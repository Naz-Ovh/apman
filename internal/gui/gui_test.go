package gui

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"apman.naz.ovh/internal/integrate"
	"apman.naz.ovh/internal/store"
	"apman.naz.ovh/internal/update"
	"apman.naz.ovh/internal/updater"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func buildFixture(t *testing.T, name, version, updateInfo string) string {
	t.Helper()
	for _, tool := range []string{"objcopy", "mksquashfs", "/usr/bin/true"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("missing %s: %v", tool, err)
		}
	}
	dir := t.TempDir()
	appdir := filepath.Join(dir, "appdir")
	if err := os.Mkdir(appdir, 0o755); err != nil {
		t.Fatal(err)
	}
	desktop := "[Desktop Entry]\nType=Application\nName=" + name + "\nExec=foo %U\nIcon=foo\nX-AppImage-Version=" + version + "\n"
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15c4\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82")
	if err := os.WriteFile(filepath.Join(appdir, "foo.desktop"), []byte(desktop), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appdir, "foo.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	updData := make([]byte, 256)
	copy(updData, updateInfo)
	updPath := filepath.Join(dir, "upd")
	if err := os.WriteFile(updPath, updData, 0o600); err != nil {
		t.Fatal(err)
	}
	rt := filepath.Join(dir, "rt")
	cmd := exec.Command("objcopy", "--add-section", ".upd_info="+updPath, "--set-section-flags", ".upd_info=noload,readonly", "/usr/bin/true", rt)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("objcopy: %v: %s", err, out)
	}
	data, err := os.ReadFile(rt)
	if err != nil {
		t.Fatal(err)
	}
	copy(data[8:11], "AI\x02")
	if err := os.WriteFile(rt, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sq := filepath.Join(dir, "fs.sqfs")
	cmd = exec.Command("mksquashfs", appdir, sq, "-noappend", "-quiet", "-all-root", "-comp", "gzip", "-processors", "1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mksquashfs: %v: %s", err, out)
	}
	payload, err := os.ReadFile(sq)
	if err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, strings.ReplaceAll(name, " ", "")+"-"+version+".AppImage")
	if err := os.WriteFile(outPath, append(data, payload...), 0o755); err != nil {
		t.Fatal(err)
	}
	return outPath
}

func setupEnv(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	for _, v := range []string{"HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(v, filepath.Join(d, v))
	}
}

func newTestGUI(t *testing.T) (*App, *ui.Tester, chan func()) {
	t.Helper()
	setupEnv(t)
	m, err := integrate.Open()
	if err != nil {
		t.Fatal(err)
	}
	m.RefreshMenu = func(string) {}
	m.SetMimeDefault = func(string, []string) {}
	u := updater.New(m)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	app := newApp(ctx, cancel, u, "test")
	uiCh := make(chan func(), 128)
	app.dispatch = func(fn func()) {
		select {
		case uiCh <- fn:
		case <-ctx.Done():
		}
	}
	app.openCandidateDetails = func(installCandidate) {}
	tt := ui.NewTester(app.view, 960, 640)
	return app, tt, uiCh
}

func drainUI(tt *ui.Tester, uiCh chan func()) {
	drained := false
	for {
		select {
		case fn := <-uiCh:
			fn()
			drained = true
		default:
			if drained {
				tt.Frame()
			}
			return
		}
	}
}

func waitUntil(t *testing.T, tt *ui.Tester, uiCh chan func(), desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		drainUI(tt, uiCh)
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestEmptyState(t *testing.T) {
	_, tt, _ := newTestGUI(t)
	if !tt.HasText("No AppImages installed") {
		t.Fatalf("expected empty state title, got texts %q", tt.Texts())
	}
	if !tt.HasText("Drop an .AppImage file") {
		t.Fatalf("expected drop hint, got texts %q", tt.Texts())
	}
}

func TestDragDropInstallAndDuplicateConfirm(t *testing.T) {
	app, tt, uiCh := newTestGUI(t)
	src := buildFixture(t, "Foo App", "1.0", "")

	if !tt.DropFiles(480, 320, src) {
		t.Fatal("expected root window to accept dropped files")
	}
	waitUntil(t, tt, uiCh, "install confirm inspected", func() bool {
		return app.confirmInstallOpen && !app.confirmInstallLoading
	})
	if len(app.apps) != 0 {
		t.Fatal("expected AppImage NOT to be installed before permission confirmation")
	}
	if !tt.HasText("Foo App") || !tt.HasText("Install") || !tt.HasText("See details") {
		t.Fatalf("expected confirmation modal details, got %q", tt.Texts())
	}
	if err := tt.Click("Install"); err != nil {
		t.Fatalf("click Install: %v", err)
	}
	waitUntil(t, tt, uiCh, "app installed", func() bool {
		return !app.installing && len(app.apps) == 1
	})

	if !tt.HasText("Foo App") || !tt.HasText("1.0") {
		t.Fatalf("installed app not visible: %q", tt.Texts())
	}
	if app.checks["foo-app"].Status != updater.StatusNoSource {
		t.Fatalf("expected StatusNoSource, got %v", app.checks["foo-app"].Status)
	}

	// Dropping the same AppImage again shows AlreadyInstalled in the confirmation modal.
	if !tt.DropFiles(480, 320, src) {
		t.Fatal("expected drop zone to accept file")
	}
	waitUntil(t, tt, uiCh, "duplicate install confirm inspected", func() bool {
		return app.confirmInstallOpen && !app.confirmInstallLoading
	})
	if len(app.confirmInstallItems) != 1 || !app.confirmInstallItems[0].AlreadyInstalled {
		t.Fatalf("expected AlreadyInstalled candidate, got %+v", app.confirmInstallItems)
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	if app.confirmInstallOpen {
		t.Fatal("expected confirmation modal to close after clicking Cancel")
	}
}

func TestLifecycleSourceCheckUpdateRemove(t *testing.T) {
	app, tt, uiCh := newTestGUI(t)

	v2Path := buildFixture(t, "Foo App", "2.0", "")
	v2Body, err := os.ReadFile(v2Path)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	etag := "v1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tag := etag
		mu.Unlock()
		w.Header().Set("ETag", tag)
		if r.Method == http.MethodGet {
			_, _ = w.Write(v2Body)
		}
	}))
	defer srv.Close()

	embeddedSrc := "static|" + srv.URL + "/foo.AppImage"
	v1Path := buildFixture(t, "Foo App", "1.0", embeddedSrc)

	// Install via mocked Add AppImage dialog.
	app.pickAppImages = func() ([]string, error) {
		return []string{v1Path}, nil
	}
	if err := tt.Click("Add AppImage"); err != nil {
		t.Fatalf("click Add AppImage: %v", err)
	}
	waitUntil(t, tt, uiCh, "install confirm inspected", func() bool {
		return app.confirmInstallOpen && !app.confirmInstallLoading
	})
	if err := tt.Click("Install"); err != nil {
		t.Fatalf("click Install: %v", err)
	}
	waitUntil(t, tt, uiCh, "install and baseline check", func() bool {
		_, checked := app.checks["foo-app"]
		return !app.installing && !app.checkingIDs["foo-app"] && len(app.apps) == 1 && checked
	})
	if app.checks["foo-app"].Status != updater.StatusUpToDate {
		t.Fatalf("expected StatusUpToDate baseline, got %v (err=%v)", app.checks["foo-app"].Status, app.checks["foo-app"].Err)
	}

	// Open Foo App Details page from the Home screen.
	if err := tt.Click("Foo App"); err != nil {
		t.Fatalf("click Foo App on home screen: %v", err)
	}
	tt.Advance(300 * time.Millisecond)

	// Set update source modal: test invalid validation, valid custom source, and reset to embedded.
	if err := tt.Click("Update source"); err != nil {
		t.Fatalf("click Update source: %v", err)
	}
	if !app.sourceOpen {
		t.Fatal("expected source modal to open")
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("bogus|invalid")
	if err := tt.Click("Save Source"); err != nil {
		t.Fatalf("click Save Source: %v", err)
	}
	if !app.sourceOpen || app.sourceErr == "" {
		t.Fatalf("expected validation error keeping modal open, open=%v err=%q", app.sourceOpen, app.sourceErr)
	}

	customSrc := "static|" + srv.URL + "/custom.AppImage"
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type(customSrc)
	if err := tt.Click("Save Source"); err != nil {
		t.Fatalf("click Save Source: %v", err)
	}
	waitUntil(t, tt, uiCh, "custom source saved and checked", func() bool {
		return !app.sourceOpen && len(app.apps) == 1 && app.apps[0].UpdateInfo == customSrc && app.apps[0].UpdateInfoUser && !app.checkingIDs["foo-app"]
	})

	if err := tt.Click("Update source"); err != nil {
		t.Fatalf("reopen Update source: %v", err)
	}
	if err := tt.Click("Use embedded"); err != nil {
		t.Fatalf("click Use embedded: %v", err)
	}
	waitUntil(t, tt, uiCh, "embedded source restored", func() bool {
		return !app.sourceOpen && len(app.apps) == 1 && app.apps[0].UpdateInfo == embeddedSrc && !app.apps[0].UpdateInfoUser && !app.checkingIDs["foo-app"]
	})

	// Trigger update availability on server and verify startup check notification.
	mu.Lock()
	etag = "v2"
	mu.Unlock()

	var notifyMu sync.Mutex
	var notifications [][2]string
	app.notify = func(title, body string) {
		notifyMu.Lock()
		notifications = append(notifications, [2]string{title, body})
		notifyMu.Unlock()
	}
	app.checkAll(true)
	waitUntil(t, tt, uiCh, "startup check available", func() bool {
		return !app.checkingAll && app.checks["foo-app"].Status == updater.StatusAvailable
	})
	notifyMu.Lock()
	if len(notifications) != 1 || !strings.Contains(notifications[0][1], "1 AppImage update") {
		t.Fatalf("expected 1 startup notification, got %+v", notifications)
	}
	notifyMu.Unlock()

	// Apply the update via the Update button.
	if err := tt.Click("Update"); err != nil {
		t.Fatalf("click Update: %v", err)
	}
	waitUntil(t, tt, uiCh, "update applied", func() bool {
		_, updating := app.updating["foo-app"]
		return !updating && len(app.apps) == 1 && app.apps[0].Version == "2.0"
	})
	gotBytes, err := os.ReadFile(app.apps[0].Path)
	if err != nil || !bytes.Equal(gotBytes, v2Body) {
		t.Fatalf("expected updated AppImage bytes on disk, err=%v", err)
	}
	if app.checks["foo-app"].Status != updater.StatusUpToDate {
		t.Fatalf("expected StatusUpToDate after apply, got %v", app.checks["foo-app"].Status)
	}

	// Remove with "Keep the AppImage file" checked.
	keptPath := app.apps[0].Path
	if err := tt.Click("Remove"); err != nil {
		t.Fatalf("click Remove: %v", err)
	}
	if err := tt.Click("Keep the AppImage file"); err != nil {
		t.Fatalf("click Keep the AppImage file: %v", err)
	}
	if err := tt.Click("Remove App"); err != nil {
		t.Fatalf("click Remove App: %v", err)
	}
	waitUntil(t, tt, uiCh, "app removed keeping file", func() bool {
		return !app.removeOpen && len(app.apps) == 0
	})
	tt.Advance(300 * time.Millisecond)
	if app.router.Path() != "/apps" {
		t.Fatalf("expected remove to navigate back to /apps, got %q", app.router.Path())
	}
	if _, err := os.Stat(keptPath); err != nil {
		t.Fatalf("expected AppImage file to be kept: %v", err)
	}

	// Install another AppImage and remove with keepFile unchecked -> file deleted.
	barPath := buildFixture(t, "Bar App", "1.0", "")
	if !tt.DropFiles(480, 320, barPath) {
		t.Fatal("expected drop zone to accept external file")
	}
	waitUntil(t, tt, uiCh, "bar install confirm inspected", func() bool {
		return app.confirmInstallOpen && !app.confirmInstallLoading
	})
	if err := tt.Click("Install"); err != nil {
		t.Fatalf("click Install: %v", err)
	}
	waitUntil(t, tt, uiCh, "reinstalled", func() bool {
		return !app.installing && len(app.apps) == 1
	})
	if err := tt.Click("Bar App"); err != nil {
		t.Fatalf("click Bar App on home screen: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	installedPath := app.apps[0].Path
	if err := tt.Click("Remove"); err != nil {
		t.Fatalf("click Remove: %v", err)
	}
	if err := tt.Click("Remove App"); err != nil {
		t.Fatalf("click Remove App: %v", err)
	}
	waitUntil(t, tt, uiCh, "app removed deleting file", func() bool {
		return !app.removeOpen && len(app.apps) == 0
	})
	if _, err := os.Stat(installedPath); !os.IsNotExist(err) {
		t.Fatalf("expected AppImage file to be deleted, err=%v", err)
	}
}

func TestSettingsModalPersistence(t *testing.T) {
	app, tt, uiCh := newTestGUI(t)
	customDir := filepath.Join(t.TempDir(), "CustomApps")
	app.pickDirectory = func() (string, error) {
		return customDir, nil
	}

	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("click Settings: %v", err)
	}
	if !app.settingsOpen {
		t.Fatal("expected settings modal to open")
	}
	if err := tt.Click("Browse…"); err != nil {
		t.Fatalf("click Browse: %v", err)
	}
	waitUntil(t, tt, uiCh, "apps dir updated from picker", func() bool {
		return app.cfgAppsDir == customDir
	})
	if err := tt.Click("Keep old versions"); err != nil {
		t.Fatalf("toggle Keep old versions: %v", err)
	}
	if err := tt.Click("Check for updates on startup"); err != nil {
		t.Fatalf("toggle Check for updates on startup: %v", err)
	}
	if err := tt.Click("Save Settings"); err != nil {
		t.Fatalf("click Save Settings: %v", err)
	}

	var cfgPath string
	waitUntil(t, tt, uiCh, "settings saved", func() bool {
		var saved store.Config
		_ = app.upd.WithManager(func(m *integrate.Manager) error {
			cfgPath = m.Paths.ConfigFile
			saved = m.Config
			return nil
		})
		return !app.settingsOpen && saved.AppsDir == customDir
	})

	loaded, err := store.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.AppsDir != customDir || !loaded.KeepOldVersions || loaded.CheckOnStartup {
		t.Fatalf("unexpected persisted config: %+v", loaded)
	}
}

func TestCustomTitlebarControls(t *testing.T) {
	app, tt, _ := newTestGUI(t)

	var minCalls, maxCalls, closeCalls int
	app.minimizeWindow = func() { minCalls++ }
	app.toggleMaximize = func() {
		maxCalls++
		app.maximized = !app.maximized
	}
	app.closeWindow = func() { closeCalls++ }

	if !tt.HasText("apman") {
		t.Fatalf("expected custom titlebar text, got %q", tt.Texts())
	}

	if err := tt.Click("Minimize"); err != nil {
		t.Fatalf("click Minimize: %v", err)
	}
	if minCalls != 1 {
		t.Fatalf("expected 1 minimize call, got %d", minCalls)
	}

	if err := tt.Click("Maximize"); err != nil {
		t.Fatalf("click Maximize: %v", err)
	}
	if maxCalls != 1 || !app.maximized {
		t.Fatalf("expected maximized=true and 1 toggle call, got max=%v calls=%d", app.maximized, maxCalls)
	}

	if err := tt.Click("Restore"); err != nil {
		t.Fatalf("click Restore: %v", err)
	}
	if maxCalls != 2 || app.maximized {
		t.Fatalf("expected maximized=false and 2 toggle calls, got max=%v calls=%d", app.maximized, maxCalls)
	}

	if err := tt.Click("Close"); err != nil {
		t.Fatalf("click Close: %v", err)
	}
	if closeCalls != 1 {
		t.Fatalf("expected 1 close call, got %d", closeCalls)
	}

	app.windowButtons = mygo.WindowButtons{Start: []string{"close"}}
	tt.Frame()
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("click start-aligned Close: %v", err)
	}
	if closeCalls != 2 {
		t.Fatalf("expected 2 close calls, got %d", closeCalls)
	}
	if err := tt.Click("Minimize"); err == nil {
		t.Fatal("expected Minimize button to be absent when omitted from layout")
	}
}

func TestInstallConfirmCancel(t *testing.T) {
	app, tt, uiCh := newTestGUI(t)
	src := buildFixture(t, "Cancel App", "1.0", "")
	if !tt.DropFiles(480, 320, src) {
		t.Fatal("expected drop target to accept file")
	}
	waitUntil(t, tt, uiCh, "confirm modal ready", func() bool {
		return app.confirmInstallOpen && !app.confirmInstallLoading
	})
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	if app.confirmInstallOpen || len(app.apps) != 0 {
		t.Fatalf("expected cancel to close without installing, open=%v apps=%d", app.confirmInstallOpen, len(app.apps))
	}
}

func TestMinimalPreviewAndSeeDetails(t *testing.T) {
	setupEnv(t)
	m, err := integrate.Open()
	if err != nil {
		t.Fatal(err)
	}
	m.RefreshMenu = func(string) {}
	m.SetMimeDefault = func(string, []string) {}
	u := updater.New(m)

	src := buildFixture(t, "Gear Demo", "3.2.1", "static|https://example.com/demo.AppImage")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	preview := newPreviewSession(ctx, cancel, u, "test", []string{src})
	uiCh := make(chan func(), 64)
	preview.dispatch = func(fn func()) {
		select {
		case uiCh <- fn:
		case <-ctx.Done():
		}
	}

	var closed bool
	var detailCand *installCandidate
	var openedApmanID string
	preview.closePreview = func() { closed = true }
	preview.openDetails = func(cand installCandidate) {
		copyCand := cand
		detailCand = &copyCand
	}
	preview.openApman = func(id string) { openedApmanID = id }

	tt := ui.NewTester(preview.minimalView, 420, 430)
	preview.startInspect()
	waitUntil(t, tt, uiCh, "preview inspected", func() bool {
		return !preview.loading && len(preview.items) == 1
	})

	if !tt.HasText("Gear Demo") || !tt.HasText("3.2.1") {
		t.Fatalf("expected preview details, got %q", tt.Texts())
	}
	if len(m.DB.List()) != 0 {
		t.Fatal("expected no installation before clicking Install")
	}

	// Enable CLI command creation and customize the suggested command name ("foo" from Exec=foo %U).
	if err := tt.Click("Create CLI command"); err != nil {
		t.Fatalf("toggle Create CLI command: %v", err)
	}
	if !tt.HasText("~/.local/bin/foo") {
		t.Fatalf("expected live symlink preview for suggested name foo, got %q", tt.Texts())
	}
	if err := tt.Click("Command name"); err != nil {
		t.Fatalf("focus CLI command input: %v", err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("gear-cli")
	if !tt.HasText("~/.local/bin/gear-cli") {
		t.Fatalf("expected live symlink preview to update to gear-cli, got %q", tt.Texts())
	}

	// Clicking "See details" invokes openDetails and renders full details window.
	if err := tt.Click("See details"); err != nil {
		t.Fatalf("click See details: %v", err)
	}
	if detailCand == nil {
		t.Fatal("expected openDetails callback to receive candidate")
	}

	detailState := &detailWindowState{
		cand:          *detailCand,
		getMove:       func() bool { return preview.moveFile },
		setMove:       func(v bool) { preview.moveFile = v },
		getBinLink:    func() (bool, string) { return preview.createBinLink, preview.binName },
		setBinLink:    func(en bool, n string) { preview.createBinLink = en; preview.binName = n },
		binDirInPATH:  preview.binDirInPATH,
		isInstalling:  func() bool { return preview.installing },
		installedApp:  func() (store.App, bool) { a, ok := preview.installedApps[detailCand.Path]; return a, ok },
		windowButtons: mygo.WindowButtons{End: []string{"minimize", "maximize", "close"}},
		onInstall:     func() { preview.installCandidates([]installCandidate{*detailCand}) },
	}
	detailTT := ui.NewTester(detailState.view, 580, 540)
	for _, want := range []string{"Gear Demo", "Type 2 (squashfs)", detailCand.SHA256, detailCand.Path, "foo.desktop", "gear-cli"} {
		if !detailTT.HasText(want) {
			t.Fatalf("expected detail window to contain %q; texts=%q", want, detailTT.Texts())
		}
	}

	// Click Install inside the minimal preview window.
	if err := tt.Click("Install"); err != nil {
		t.Fatalf("click Install in minimal preview: %v", err)
	}
	waitUntil(t, tt, uiCh, "preview installed app", func() bool {
		return !preview.installing && len(preview.installedApps) == 1
	})
	detailTT.Frame()
	if !tt.HasText("Installed to app menu") || !tt.HasText("CLI: gear-cli") || !tt.HasText("Open") || !tt.HasText("Open apman") {
		t.Fatalf("expected installed state in minimal preview, got %q", tt.Texts())
	}
	cliLink := filepath.Join(os.Getenv("HOME"), ".local", "bin", "gear-cli")
	if target, err := os.Readlink(cliLink); err != nil || !strings.HasSuffix(target, "gear-demo.AppImage") {
		t.Fatalf("expected gear-cli symlink, target=%q err=%v", target, err)
	}
	if !detailTT.HasText("Installed") || !detailTT.HasText("Open") {
		t.Fatalf("expected detail window to reflect installed state, got %q", detailTT.Texts())
	}
	if err := tt.Click("Open apman"); err != nil {
		t.Fatalf("click Open apman: %v", err)
	}
	if openedApmanID != "gear-demo" {
		t.Fatalf("expected openApman with gear-demo, got %q", openedApmanID)
	}

	// Test Cancel path on a fresh invalid file preview.
	bad := filepath.Join(t.TempDir(), "not-app.AppImage")
	if err := os.WriteFile(bad, []byte("not elf"), 0o644); err != nil {
		t.Fatal(err)
	}
	closed = false
	p2 := newPreviewSession(ctx, cancel, u, "test", []string{bad})
	ch2 := make(chan func(), 16)
	p2.dispatch = func(fn func()) { ch2 <- fn }
	p2.closePreview = func() { closed = true }
	tt2 := ui.NewTester(p2.minimalView, 420, 380)
	p2.startInspect()
	waitUntil(t, tt2, ch2, "bad file inspected", func() bool { return !p2.loading })
	if p2.items[0].Err == nil {
		t.Fatal("expected error for invalid AppImage")
	}
	if err := tt2.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel on error preview: %v", err)
	}
	if !closed {
		t.Fatal("expected Cancel to invoke closePreview")
	}
}

func TestFileHandlerPermissionPromptAndSettings(t *testing.T) {
	// Case 1: Banner appears on fresh install and "Not now" persists dismissal.
	app, tt, uiCh := newTestGUI(t)
	if !app.showHandlerPrompt || !tt.HasText("Open .AppImage files with apman?") {
		t.Fatalf("expected file handler prompt banner, texts=%q", tt.Texts())
	}
	if err := tt.Click("Not now"); err != nil {
		t.Fatalf("click Not now: %v", err)
	}
	if app.showHandlerPrompt {
		t.Fatal("expected banner to hide after Not now")
	}
	waitUntil(t, tt, uiCh, "prompt dismissal saved", func() bool {
		var prompted bool
		_ = app.upd.WithManager(func(m *integrate.Manager) error {
			cfg, err := store.LoadConfig(m.Paths.ConfigFile)
			if err == nil {
				prompted = cfg.FileHandlerPrompted
			}
			return nil
		})
		return prompted
	})

	// Enable and disable handler via Settings switch.
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("open Settings: %v", err)
	}
	if err := tt.Click("Open .AppImage files with apman"); err != nil {
		t.Fatalf("toggle file handler switch on: %v", err)
	}
	if err := tt.Click("Save Settings"); err != nil {
		t.Fatalf("save Settings: %v", err)
	}
	waitUntil(t, tt, uiCh, "handler registered from settings", func() bool {
		var reg bool
		_ = app.upd.WithManager(func(m *integrate.Manager) error {
			reg = m.IsFileHandlerRegistered()
			return nil
		})
		return !app.settingsOpen && reg
	})

	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("reopen Settings: %v", err)
	}
	if err := tt.Click("Open .AppImage files with apman"); err != nil {
		t.Fatalf("toggle file handler switch off: %v", err)
	}
	if err := tt.Click("Save Settings"); err != nil {
		t.Fatalf("save Settings off: %v", err)
	}
	waitUntil(t, tt, uiCh, "handler unregistered from settings", func() bool {
		var reg bool
		_ = app.upd.WithManager(func(m *integrate.Manager) error {
			reg = m.IsFileHandlerRegistered()
			return nil
		})
		return !app.settingsOpen && !reg
	})

	// Case 2: "Allow" on fresh GUI registers apman.desktop.
	app2, tt2, ch2 := newTestGUI(t)
	if !tt2.HasText("Allow") {
		t.Fatalf("expected Allow button in banner, texts=%q", tt2.Texts())
	}
	if err := tt2.Click("Allow"); err != nil {
		t.Fatalf("click Allow: %v", err)
	}
	waitUntil(t, tt2, ch2, "handler registered via Allow", func() bool {
		var reg bool
		_ = app2.upd.WithManager(func(m *integrate.Manager) error {
			reg = m.IsFileHandlerRegistered()
			return nil
		})
		return !app2.showHandlerPrompt && reg
	})
}

func TestHomeToDetailsTransitionAndBack(t *testing.T) {
	app, tt, uiCh := newTestGUI(t)
	src := buildFixture(t, "Foo App", "1.2.3", "")

	if !tt.DropFiles(480, 320, src) {
		t.Fatal("expected drop target to accept file")
	}
	waitUntil(t, tt, uiCh, "install confirm inspected", func() bool {
		return app.confirmInstallOpen && !app.confirmInstallLoading
	})
	if err := tt.Click("Install"); err != nil {
		t.Fatalf("click Install: %v", err)
	}
	waitUntil(t, tt, uiCh, "app installed", func() bool {
		return !app.installing && len(app.apps) == 1
	})

	// Home screen lists app name, version, and status without Details-only controls.
	for _, want := range []string{"Installed Apps", "Foo App", "1.2.3", "No source"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q on home screen, got %q", want, tt.Texts())
		}
	}
	if tt.HasText("Back") || tt.HasText("Update source") {
		t.Fatalf("expected Details controls to be hidden on home screen, got %q", tt.Texts())
	}

	// Verify list is top-aligned (not centered vertically).
	rect, ok := tt.Find("Foo App")
	if !ok {
		t.Fatal("expected to find Foo App row on home screen")
	}
	if rect.Y >= 260 {
		t.Fatalf("expected Foo App row in upper half (top-aligned), got Y=%.1f", rect.Y)
	}

	// Show "Update available" on home row when update check reports an update.
	app.checks["foo-app"] = updater.Check{
		App:    app.apps[0],
		Status: updater.StatusAvailable,
		Result: &update.Result{Version: "2.0.0"},
	}
	tt.Frame()
	if !tt.HasText("Update available") {
		t.Fatalf("expected Update available badge on home row, got %q", tt.Texts())
	}

	// Click app card -> slide transition to Details page.
	if err := tt.Click("Foo App"); err != nil {
		t.Fatalf("click Foo App: %v", err)
	}
	if app.router.Path() != "/apps/foo-app" {
		t.Fatalf("expected router path /apps/foo-app, got %q", app.router.Path())
	}
	tt.Advance(300 * time.Millisecond)
	for _, want := range []string{"Back", "Update source", "Remove", "Path"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q on details page, got %q", want, tt.Texts())
		}
	}

	// Click Back -> slide transition back to Home screen.
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back: %v", err)
	}
	if app.router.Path() != "/apps" {
		t.Fatalf("expected router path /apps after Back, got %q", app.router.Path())
	}
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("Installed Apps") || !tt.HasText("Foo App") {
		t.Fatalf("expected Home screen after Back, got %q", tt.Texts())
	}
	if tt.HasText("Back") {
		t.Fatalf("expected Back button gone after returning Home, got %q", tt.Texts())
	}
}

func TestDefaultCPURenderer(t *testing.T) {
	orig, had := os.LookupEnv("MYGO_GPU")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("MYGO_GPU", orig)
		} else {
			_ = os.Unsetenv("MYGO_GPU")
		}
	})

	_ = os.Unsetenv("MYGO_GPU")
	defaultCPURenderer()
	if got := os.Getenv("MYGO_GPU"); got != "0" {
		t.Fatalf("expected MYGO_GPU=0 when unset, got %q", got)
	}

	_ = os.Setenv("MYGO_GPU", "1")
	defaultCPURenderer()
	if got := os.Getenv("MYGO_GPU"); got != "1" {
		t.Fatalf("expected existing MYGO_GPU=1 to be preserved, got %q", got)
	}
}

func TestPortalExecEnv(t *testing.T) {
	hasEntry := func(env []string, want string) bool {
		for _, e := range env {
			if e == want {
				return true
			}
		}
		return false
	}

	next, ok := portalExecEnv([]string{"HOME=/tmp/h"})
	if !ok {
		t.Fatal("expected re-exec env when GTK_USE_PORTAL is unset")
	}
	if !hasEntry(next, "GTK_USE_PORTAL=1") || !hasEntry(next, "MYGO_GPU=0") {
		t.Fatalf("expected GTK_USE_PORTAL=1 and MYGO_GPU=0 in %v", next)
	}

	next, ok = portalExecEnv([]string{"HOME=/tmp/h", "MYGO_GPU=1"})
	if !ok {
		t.Fatal("expected re-exec env when GTK_USE_PORTAL is unset")
	}
	if !hasEntry(next, "GTK_USE_PORTAL=1") || !hasEntry(next, "MYGO_GPU=1") || hasEntry(next, "MYGO_GPU=0") {
		t.Fatalf("expected existing MYGO_GPU=1 preserved and GTK_USE_PORTAL=1 added in %v", next)
	}

	for _, existing := range []string{"GTK_USE_PORTAL=0", "GTK_USE_PORTAL=1"} {
		if _, ok := portalExecEnv([]string{"HOME=/tmp/h", existing}); ok {
			t.Fatalf("expected no re-exec when %s is already set", existing)
		}
	}
}

func TestCLILinkInstallAndManage(t *testing.T) {
	app, tt, uiCh := newTestGUI(t)
	src := buildFixture(t, "Foo App", "1.0", "")

	if !tt.DropFiles(480, 320, src) {
		t.Fatal("expected drop target to accept file")
	}
	waitUntil(t, tt, uiCh, "install confirm inspected", func() bool {
		return app.confirmInstallOpen && !app.confirmInstallLoading
	})

	if err := tt.Click("Create CLI command"); err != nil {
		t.Fatalf("toggle Create CLI command: %v", err)
	}
	if err := tt.Click("Command name"); err != nil {
		t.Fatalf("focus CLI command input: %v", err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("my-custom-foo")
	if err := tt.Click("Install"); err != nil {
		t.Fatalf("click Install: %v", err)
	}
	waitUntil(t, tt, uiCh, "app installed with custom CLI link", func() bool {
		return !app.installing && len(app.apps) == 1
	})

	customLink := filepath.Join(os.Getenv("HOME"), ".local", "bin", "my-custom-foo")
	wantAppPath := filepath.Join(os.Getenv("XDG_DATA_HOME"), "apman", "apps", "foo-app.AppImage")
	if target, err := os.Readlink(customLink); err != nil || target != wantAppPath {
		t.Fatalf("expected symlink %s -> %s, got %q err=%v", customLink, wantAppPath, target, err)
	}

	// Open Details page and verify CLI command row.
	if err := tt.Click("Foo App"); err != nil {
		t.Fatalf("click Foo App: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("my-custom-foo") {
		t.Fatalf("expected Details page to show CLI command my-custom-foo, got %q", tt.Texts())
	}

	// Rename CLI command via modal.
	if err := tt.Click("CLI command"); err != nil {
		t.Fatalf("click CLI command button: %v", err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("foo-renamed")
	if err := tt.Click("Save Command"); err != nil {
		t.Fatalf("click Save Command: %v", err)
	}
	renamedLink := filepath.Join(os.Getenv("HOME"), ".local", "bin", "foo-renamed")
	waitUntil(t, tt, uiCh, "CLI link renamed", func() bool {
		return !app.binLinkOpen && len(app.apps) == 1 && app.apps[0].BinLink == renamedLink
	})
	if _, err := os.Lstat(customLink); !os.IsNotExist(err) {
		t.Fatalf("expected old symlink removed, err=%v", err)
	}
	if target, err := os.Readlink(renamedLink); err != nil || target != wantAppPath {
		t.Fatalf("expected renamed symlink %s -> %s, got %q err=%v", renamedLink, wantAppPath, target, err)
	}

	// Collision check keeps modal open and preserves existing binary.
	taken := filepath.Join(os.Getenv("HOME"), ".local", "bin", "taken")
	if err := os.WriteFile(taken, []byte("system-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("CLI command"); err != nil {
		t.Fatalf("reopen CLI command modal: %v", err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("taken")
	if err := tt.Click("Save Command"); err != nil {
		t.Fatalf("click Save Command on collision: %v", err)
	}
	waitUntil(t, tt, uiCh, "collision error shown", func() bool {
		return app.binLinkErr != ""
	})
	if !app.binLinkOpen {
		t.Fatal("expected CLI command modal to stay open on collision")
	}
	if b, err := os.ReadFile(taken); err != nil || string(b) != "system-bin" {
		t.Fatalf("colliding file was overwritten: %q err=%v", b, err)
	}

	// Remove link deletes symlink and clears BinLink.
	if err := tt.Click("Remove link"); err != nil {
		t.Fatalf("click Remove link: %v", err)
	}
	waitUntil(t, tt, uiCh, "CLI link removed", func() bool {
		return !app.binLinkOpen && len(app.apps) == 1 && app.apps[0].BinLink == ""
	})
	if _, err := os.Lstat(renamedLink); !os.IsNotExist(err) {
		t.Fatalf("expected symlink deleted after Remove link, err=%v", err)
	}
}

func TestReplaceExistingViaConfirmAndPreview(t *testing.T) {
	app, tt, uiCh := newTestGUI(t)
	v1 := buildFixture(t, "Foo App", "1.0", "")

	// Install v1 with a CLI link.
	if !tt.DropFiles(480, 320, v1) {
		t.Fatal("expected drop target to accept v1")
	}
	waitUntil(t, tt, uiCh, "v1 confirm inspected", func() bool {
		return app.confirmInstallOpen && !app.confirmInstallLoading
	})
	if err := tt.Click("Create CLI command"); err != nil {
		t.Fatalf("toggle Create CLI command: %v", err)
	}
	if err := tt.Click("Command name"); err != nil {
		t.Fatalf("focus Command name: %v", err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("foo-cli")
	if err := tt.Click("Install"); err != nil {
		t.Fatalf("click Install v1: %v", err)
	}
	waitUntil(t, tt, uiCh, "v1 installed", func() bool {
		return !app.installing && len(app.apps) == 1
	})

	// Drop v2 -> Replace existing in main confirmation modal.
	v2 := buildFixture(t, "Foo App", "2.0", "")
	if !tt.DropFiles(480, 320, v2) {
		t.Fatal("expected drop target to accept v2")
	}
	waitUntil(t, tt, uiCh, "v2 confirm inspected", func() bool {
		return app.confirmInstallOpen && !app.confirmInstallLoading
	})
	if !tt.HasText("Replace existing") {
		t.Fatalf("expected Replace existing button in confirm modal, got %q", tt.Texts())
	}
	if err := tt.Click("Replace existing"); err != nil {
		t.Fatalf("click Replace existing: %v", err)
	}
	waitUntil(t, tt, uiCh, "v2 replaced", func() bool {
		return !app.installing && len(app.apps) == 1 && app.apps[0].Version == "2.0"
	})
	if _, err := os.Stat(v2); err != nil {
		t.Fatalf("expected v2 source kept when Move unchecked: %v", err)
	}
	cliLink := filepath.Join(os.Getenv("HOME"), ".local", "bin", "foo-cli")
	if target, err := os.Readlink(cliLink); err != nil || target != app.apps[0].Path {
		t.Fatalf("expected foo-cli symlink preserved after replace: target=%q err=%v", target, err)
	}

	// Now test Replace existing from standalone previewSession upgrading 2.0 -> 3.0.
	v3 := buildFixture(t, "Foo App", "3.0", "")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	preview := newPreviewSession(ctx, cancel, app.upd, "test", []string{v3})
	ch2 := make(chan func(), 32)
	preview.dispatch = func(fn func()) {
		select {
		case ch2 <- fn:
		case <-ctx.Done():
		}
	}
	tt2 := ui.NewTester(preview.minimalView, 420, 430)
	preview.startInspect()
	waitUntil(t, tt2, ch2, "v3 preview inspected", func() bool {
		return !preview.loading && len(preview.items) == 1
	})
	if !tt2.HasText("Installed 2.0 → 3.0") || !tt2.HasText("Replace existing") {
		t.Fatalf("expected version diff and Replace existing in minimal preview, got %q", tt2.Texts())
	}
	if err := tt2.Click("Replace existing"); err != nil {
		t.Fatalf("click Replace existing in minimal preview: %v", err)
	}
	waitUntil(t, tt2, ch2, "v3 replaced in minimal preview", func() bool {
		return !preview.installing && len(preview.installedApps) == 1
	})
	if !tt2.HasText("Replaced existing app") || preview.installedApps[v3].Version != "3.0" {
		t.Fatalf("expected Replaced existing app v3.0, got %+v texts=%q", preview.installedApps[v3], tt2.Texts())
	}
}
