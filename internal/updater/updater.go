package updater

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"

	"apman.naz.ovh/internal/integrate"
	"apman.naz.ovh/internal/store"
	"apman.naz.ovh/internal/update"
)

type Updater struct {
	M       *integrate.Manager
	Client  *http.Client
	Workers int
	mu      sync.Mutex
}

func New(m *integrate.Manager) *Updater {
	return &Updater{M: m, Client: &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}, Workers: 4}
}

// WithManager runs fn while holding the updater's manager mutex so concurrent
// background checks/updates and UI mutations cannot race on Manager/DB.
func (u *Updater) WithManager(fn func(*integrate.Manager) error) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return fn(u.M)
}

type Status int

const (
	StatusUpToDate Status = iota
	StatusAvailable
	StatusNoSource
	StatusUnsupported
	StatusError
)

func (s Status) String() string {
	switch s {
	case StatusUpToDate:
		return "up-to-date"
	case StatusAvailable:
		return "available"
	case StatusNoSource:
		return "no-source"
	case StatusUnsupported:
		return "unsupported"
	case StatusError:
		return "error"
	}
	return "error"
}

type Check struct {
	App    store.App
	Status Status
	Result *update.Result
	Err    error
}

func (u *Updater) CheckOne(ctx context.Context, app store.App) Check {
	c := Check{App: app}
	if app.UpdateInfo == "" {
		c.Status = StatusNoSource
		return c
	}
	src, err := update.Parse(app.UpdateInfo)
	if err != nil {
		c.Err = err
		if errors.Is(err, update.ErrUnsupported) {
			c.Status = StatusUnsupported
		} else {
			c.Status = StatusError
		}
		return c
	}
	res, err := src.Check(ctx, u.Client, update.Current{Path: app.Path, Version: app.Version, Marker: app.UpdateMarker, Arch: app.Arch})
	if err != nil {
		c.Status = StatusError
		c.Err = err
		return c
	}
	c.Result = res
	if res.Available {
		c.Status = StatusAvailable
	} else {
		c.Status = StatusUpToDate
		if res.Marker != "" && res.Marker != app.UpdateMarker {
			u.mu.Lock()
			_ = u.M.SetMarker(app.ID, res.Marker)
			u.mu.Unlock()
			c.App.UpdateMarker = res.Marker
		}
	}
	return c
}
func (u *Updater) CheckAll(ctx context.Context, ids []string) []Check {
	u.mu.Lock()
	var apps []store.App
	if len(ids) == 0 {
		apps = u.M.DB.List()
	} else {
		apps = make([]store.App, len(ids))
		for i, id := range ids {
			if a, ok := u.M.DB.Get(id); ok {
				apps[i] = a
			} else {
				apps[i] = store.App{ID: id}
			}
		}
	}
	u.mu.Unlock()
	checks := make([]Check, len(apps))
	jobs := make(chan int)
	var wg sync.WaitGroup
	n := u.Workers
	if n < 1 {
		n = 1
	}
	if n > len(apps) {
		n = len(apps)
	}
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if len(ids) > 0 {
					u.mu.Lock()
					_, ok := u.M.DB.Get(apps[j].ID)
					u.mu.Unlock()
					if !ok {
						checks[j] = Check{App: apps[j], Status: StatusError, Err: fmt.Errorf("%w: %s", integrate.ErrNotInstalled, apps[j].ID)}
						continue
					}
				}
				checks[j] = u.CheckOne(ctx, apps[j])
			}
		}()
	}
	for i := range apps {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return checks
}

type Progress struct {
	Phase       string
	Done, Total int64
}
type Applied struct {
	App        store.App
	Delta      bool
	Stats      update.DeltaStats
	Downloaded int64
}

func (u *Updater) Apply(ctx context.Context, c Check, progress func(Progress)) (Applied, error) {
	var a Applied
	if progress == nil {
		progress = func(Progress) {}
	}
	if c.Status != StatusAvailable || c.Result == nil {
		return a, fmt.Errorf("updater: update is not available")
	}
	res := c.Result
	u.mu.Lock()
	dir := u.M.Paths.CacheDir
	u.mu.Unlock()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return a, err
	}
	var path string
	var err error
	if res.ZsyncURL != "" {
		var stats update.DeltaStats
		path, stats, err = update.DeltaDownload(ctx, u.Client, res.ZsyncURL, c.App.Path, dir, func(d, t int64) { progress(Progress{"delta", d, t}) })
		if err == nil {
			a.Delta = true
			a.Stats = stats
			a.Downloaded = stats.Downloaded
		} else if ctx.Err() != nil {
			return a, ctx.Err()
		}
	}
	if !a.Delta {
		path, err = update.Download(ctx, u.Client, res.URL, dir, func(d, t int64) { progress(Progress{"download", d, t}) })
		if err != nil {
			return a, err
		}
		defer os.Remove(path)
		progress(Progress{"verify", 0, -1})
		if err = update.Verify(path, res.SHA1, res.SHA256); err != nil {
			return a, err
		}
		var info os.FileInfo
		info, err = os.Stat(path)
		if err != nil {
			return a, err
		}
		a.Downloaded = info.Size()
	} else {
		defer os.Remove(path)
	}
	progress(Progress{"install", 0, -1})
	u.mu.Lock()
	defer u.mu.Unlock()
	a.App, err = u.M.Replace(c.App.ID, path)
	if err != nil {
		return a, err
	}
	if a.App.Version == "" && res.Version != "" {
		a.App.Version = res.Version
	}
	a.App.UpdateMarker = res.Marker
	u.M.DB.Put(a.App)
	if err = u.M.DB.Save(); err != nil {
		return a, err
	}
	return a, nil
}
