package update

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
)

type staticSource struct{ url string }

func (s staticSource) Kind() string { return "static" }
func (s staticSource) Check(ctx context.Context, c *http.Client, cur Current) (*Result, error) {
	request := func(method string, ranged bool) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, s.url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", UserAgent)
		if ranged {
			req.Header.Set("Range", "bytes=0-0")
		}
		return c.Do(req)
	}
	resp, err := request(http.MethodHead, false)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 405 || resp.StatusCode == 501 {
		resp.Body.Close()
		resp, err = request(http.MethodGet, true)
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("update: static: %s", resp.Status)
	}
	length := resp.Header.Get("Content-Length")
	size := resp.ContentLength
	if resp.StatusCode == http.StatusPartialContent {
		_, length, _ = strings.Cut(resp.Header.Get("Content-Range"), "/")
		size, _ = strconv.ParseInt(length, 10, 64)
		if length == "*" {
			length = ""
			size = 0
		}
	}
	if size < 0 {
		size = 0
	}
	marker := resp.Header.Get("ETag")
	if marker == "" {
		modified := resp.Header.Get("Last-Modified")
		if modified == "" {
			return nil, fmt.Errorf("update: server gives no way to detect changes")
		}
		marker = modified + "|" + length
	}
	u := resp.Request.URL
	return &Result{Available: cur.Marker != "" && cur.Marker != marker, URL: u.String(), FileName: path.Base(u.Path), Size: size, Marker: marker}, nil
}
