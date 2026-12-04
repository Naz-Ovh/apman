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

func TestDragDropInstallAndDuplicateAlert(t *testing.T) {
	app, tt, uiCh := newTestGUI(t)
	src := buildFixture(t, "Foo App", "1.0", "")

	if !tt.DropFiles(480, 320, src) {
		t.Fatal("expected root window to accept dropped files")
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

	// Dropping the same AppImage again triggers AlreadyInstalled alert.
	if !tt.DropFiles(480, 320, src) {
		t.Fatal("expected drop zone to accept file")
	}
	waitUntil(t, tt, uiCh, "already installed alert", func() bool {
		return !app.installing && app.alertOpen
	})
	if !strings.Contains(app.alertMessage, "already installed") {
		t.Fatalf("unexpected alert message: %q", app.alertMessage)
	}
	if err := tt.Click("OK"); err != nil {
		t.Fatalf("click OK: %v", err)
	}
	if app.alertOpen {
		t.Fatal("expected alert to close after clicking OK")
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
	waitUntil(t, tt, uiCh, "install and baseline check", func() bool {
		_, checked := app.checks["foo-app"]
		return !app.installing && !app.checkingIDs["foo-app"] && len(app.apps) == 1 && checked
	})
	if app.checks["foo-app"].Status != updater.StatusUpToDate {
		t.Fatalf("expected StatusUpToDate baseline, got %v (err=%v)", app.checks["foo-app"].Status, app.checks["foo-app"].Err)
	}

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
	if _, err := os.Stat(keptPath); err != nil {
		t.Fatalf("expected AppImage file to be kept: %v", err)
	}

	// Install another AppImage and remove with keepFile unchecked -> file deleted.
	barPath := buildFixture(t, "Bar App", "1.0", "")
	if !tt.DropFiles(480, 320, barPath) {
		t.Fatal("expected drop zone to accept external file")
	}
	waitUntil(t, tt, uiCh, "reinstalled", func() bool {
		return !app.installing && len(app.apps) == 1
	})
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
