package gui

import (
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
)

var (
	iconWinMinimize = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 12 12"><path fill="currentColor" d="M2 5.4h8v1.2H2z"/></svg>`))
	iconWinMaximize = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 12 12"><path fill="currentColor" d="M2 2h8v8H2zM3.2 3.2v5.6h5.6V3.2z"/></svg>`))
	iconWinRestore  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 12 12"><path fill="currentColor" d="M1.8 3.6h6.6v6.6H1.8zM3 4.8v4.2h4.2V4.8zM3.6 1.8h6.6v6.6H9V3H3.6z"/></svg>`))
	iconWinClose    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 12 12"><path fill="currentColor" d="M2.6 1.75L6 5.15l3.4-3.4.85.85L6.85 6l3.4 3.4-.85.85L6 6.85l-3.4 3.4-.85-.85L5.15 6l-3.4-3.4z"/></svg>`))
)

type iconAsset struct {
	bmp *ui.Bitmap
	svg *ui.SVG
}

type cachedIcon struct {
	modTime time.Time
	asset   iconAsset
}

type iconCache struct {
	entries map[string]cachedIcon
}

func newIconCache() *iconCache {
	return &iconCache{entries: make(map[string]cachedIcon)}
}

func (ic *iconCache) get(path string) iconAsset {
	if path == "" {
		return iconAsset{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return iconAsset{}
	}
	modTime := info.ModTime()
	if cached, ok := ic.entries[path]; ok && cached.modTime.Equal(modTime) {
		return cached.asset
	}
	var asset iconAsset
	if data, err := os.ReadFile(path); err == nil {
		if strings.EqualFold(filepath.Ext(path), ".svg") {
			if svg, err := ui.ParseSVG(data); err == nil {
				asset.svg = svg
			}
		} else {
			if bmp, err := ui.DecodeBitmap(data); err == nil {
				asset.bmp = bmp
			}
		}
	}
	ic.entries[path] = cachedIcon{modTime: modTime, asset: asset}
	return asset
}

func renderAppIcon(c *ui.Context, asset iconAsset, name string, size float32) {
	if asset.bmp != nil {
		ui.Image(c, asset.bmp).Size(size, size).Fit(ui.Contain).Radius(8)
		return
	}
	if asset.svg != nil {
		ui.Image(c, asset.svg).Size(size, size).Fit(ui.Contain).Radius(8)
		return
	}
	t := c.Theme()
	letter := "A"
	for _, r := range strings.TrimSpace(name) {
		letter = string(unicode.ToUpper(r))
		break
	}
	ui.Column(c).Size(size, size).Center().Radius(8).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Text(c, letter).FontSize(size * 0.45).Bold().TextColor(t.TextMuted)
	})
}
