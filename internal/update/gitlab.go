package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type gitlabSource struct{ host, project, pattern string }

func (s gitlabSource) Kind() string { return "gitlab" }
func (s gitlabSource) Check(ctx context.Context, c *http.Client, cur Current) (*Result, error) {
	u, err := url.Parse(baseURL(s.host))
	if err != nil {
		return nil, err
	}
	prefix := strings.TrimRight(u.Path, "/") + "/api/v4/projects/"
	escapedPrefix := strings.TrimRight(u.EscapedPath(), "/") + "/api/v4/projects/"
	u.Path = prefix + s.project + "/releases/permalink/latest"
	u.RawPath = escapedPrefix + url.PathEscape(s.project) + "/releases/permalink/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update: gitlab: %s", resp.Status)
	}
	var release struct {
		Tag    string `json:"tag_name"`
		Assets struct {
			Links []struct {
				Name   string `json:"name"`
				URL    string `json:"url"`
				Direct string `json:"direct_asset_url"`
			} `json:"links"`
		} `json:"assets"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&release); err != nil {
		return nil, err
	}
	var assets []asset
	for _, a := range release.Assets.Links {
		u := a.Direct
		if u == "" {
			u = a.URL
		}
		assets = append(assets, asset{Name: a.Name, URL: u})
	}
	return checkDirect(ctx, c, cur, release.Tag, assets, s.pattern)
}
