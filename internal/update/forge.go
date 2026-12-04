package update

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strings"
)

type asset struct {
	ID, Name, URL string
	Size          int64
	SHA256        string
}

func matchAsset(assets []asset, pattern, arch string) (asset, error) {
	p := strings.ToLower(pattern)
	if _, err := path.Match(p, ""); err != nil {
		return asset{}, err
	}
	var matches []asset
	for _, a := range assets {
		n := strings.ToLower(a.Name)
		ok, _ := path.Match(p, n)
		if ok && (!strings.HasSuffix(n, ".zsync") || strings.HasSuffix(p, ".zsync")) {
			matches = append(matches, a)
		}
	}
	if len(matches) == 0 {
		return asset{}, fmt.Errorf("update: no release asset matches %s", pattern)
	}
	if len(matches) > 1 && arch != "" {
		aliases := []string{strings.ToLower(arch)}
		switch strings.ToLower(arch) {
		case "x86_64":
			aliases = []string{"x86_64", "amd64", "x64"}
		case "aarch64":
			aliases = []string{"aarch64", "arm64"}
		case "armhf":
			aliases = []string{"armhf", "armv7"}
		case "i686":
			aliases = []string{"i686", "i386"}
		}
		for _, a := range matches {
			for _, alias := range aliases {
				if strings.Contains(strings.ToLower(a.Name), alias) {
					return a, nil
				}
			}
		}
	}
	return matches[0], nil
}
func decide(cur Current, tag string, a asset) (*Result, error) {
	marker := a.ID
	if marker == "" {
		marker = a.URL
	}
	r := &Result{Version: tag, URL: a.URL, FileName: a.Name, Size: a.Size, SHA256: a.SHA256, Marker: marker}
	if a.SHA256 != "" {
		_, hash, err := FileHashes(cur.Path)
		if err != nil {
			return nil, err
		}
		r.Available = hash != a.SHA256
	} else if cur.Version != "" {
		r.Available = CompareVersions(tag, cur.Version) > 0
	} else {
		r.Available = cur.Marker != "" && cur.Marker != marker
	}
	return r, nil
}
func baseURL(host string) string {
	if strings.HasPrefix(host, "http://") || strings.HasPrefix(host, "https://") {
		return host
	}
	return "https://" + host
}

// checkDirect picks the AppImage asset and decides availability.
func checkDirect(ctx context.Context, c *http.Client, cur Current, tag string, assets []asset, pattern string) (*Result, error) {
	a, err := matchAsset(assets, pattern, cur.Arch)
	if err != nil {
		return nil, err
	}
	for _, sibling := range assets {
		if strings.EqualFold(sibling.Name, a.Name+".zsync") {
			r, err := CheckZsync(ctx, c, sibling.URL, cur)
			if err == nil {
				r.Version, r.URL, r.FileName, r.SHA256 = tag, a.URL, a.Name, a.SHA256
				if a.Size > 0 {
					r.Size = a.Size
				}
				return r, nil
			}
			break
		}
	}
	return decide(cur, tag, a)
}
