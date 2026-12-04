package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

var githubAPI = "https://api.github.com"

type githubReleaseData struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

func githubRelease(ctx context.Context, c *http.Client, owner, repo, tag string) (string, []asset, error) {
	endpoint := strings.TrimRight(githubAPI, "/") + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/releases"
	list := tag == "latest-pre" || tag == "latest-all"
	if list {
		endpoint += "?per_page=20"
	} else if tag == "latest" {
		endpoint += "/latest"
	} else {
		endpoint += "/tags/" + url.PathEscape(tag)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", UserAgent)
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("update: github: %s", resp.Status)
	}
	var release githubReleaseData
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
	if list {
		var releases []githubReleaseData
		if err = dec.Decode(&releases); err != nil {
			return "", nil, err
		}
		found := false
		for _, r := range releases {
			if !r.Draft {
				release = r
				found = true
				break
			}
		}
		if !found {
			return "", nil, fmt.Errorf("update: github: no non-draft release")
		}
	} else if err = dec.Decode(&release); err != nil {
		return "", nil, err
	}
	assets := make([]asset, 0, len(release.Assets))
	for _, a := range release.Assets {
		digest := ""
		if strings.HasPrefix(a.Digest, "sha256:") {
			digest = strings.ToLower(strings.TrimPrefix(a.Digest, "sha256:"))
		}
		assets = append(assets, asset{ID: strconv.FormatInt(a.ID, 10), Name: a.Name, URL: a.URL, Size: a.Size, SHA256: digest})
	}
	return release.Tag, assets, nil
}

type ghZsyncSource struct{ owner, repo, tag, pattern string }

func (s ghZsyncSource) Kind() string { return "gh-releases-zsync" }
func (s ghZsyncSource) Check(ctx context.Context, c *http.Client, cur Current) (*Result, error) {
	tag, assets, err := githubRelease(ctx, c, s.owner, s.repo, s.tag)
	if err != nil {
		return nil, err
	}
	a, err := matchAsset(assets, s.pattern, cur.Arch)
	if err != nil {
		return nil, err
	}
	r, err := CheckZsync(ctx, c, a.URL, cur)
	if err != nil {
		return nil, err
	}
	r.Version = tag
	return r, nil
}

type githubSource struct{ owner, repo, pattern string }

func (s githubSource) Kind() string { return "github" }
func (s githubSource) Check(ctx context.Context, c *http.Client, cur Current) (*Result, error) {
	tag, assets, err := githubRelease(ctx, c, s.owner, s.repo, "latest")
	if err != nil {
		return nil, err
	}
	return checkDirect(ctx, c, cur, tag, assets, s.pattern)
}
