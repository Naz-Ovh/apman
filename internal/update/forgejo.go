package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type forgejoSource struct{ host, owner, repo, pattern string }

func (s forgejoSource) Kind() string { return "forgejo" }
func (s forgejoSource) Check(ctx context.Context, c *http.Client, cur Current) (*Result, error) {
	endpoint := strings.TrimRight(baseURL(s.host), "/") + "/api/v1/repos/" + url.PathEscape(s.owner) + "/" + url.PathEscape(s.repo) + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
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
		return nil, fmt.Errorf("update: forgejo: %s", resp.Status)
	}
	var release struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&release); err != nil {
		return nil, err
	}
	var assets []asset
	for _, a := range release.Assets {
		assets = append(assets, asset{ID: strconv.FormatInt(a.ID, 10), Name: a.Name, URL: a.URL, Size: a.Size})
	}
	return checkDirect(ctx, c, cur, release.Tag, assets, s.pattern)
}
