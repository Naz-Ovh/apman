package update

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type ZsyncHeader struct {
	Filename, URL, SHA1                  string
	Length, Blocksize                    int64
	SeqMatches, RsumBytes, ChecksumBytes int
	MTime                                time.Time
}

func ParseZsyncHeader(r io.Reader) (ZsyncHeader, error) {
	return parseZsyncHeader(bufio.NewReader(io.LimitReader(r, 64*1024)))
}

func parseZsyncHeader(br *bufio.Reader) (ZsyncHeader, error) {
	h := ZsyncHeader{SeqMatches: 1, RsumBytes: 4, ChecksumBytes: 16}
	for {
		line, err := br.ReadString('\n')
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(line, ":")
		if ok {
			value = strings.TrimSpace(value)
			switch key {
			case "Filename":
				h.Filename = value
			case "URL":
				h.URL = value
			case "SHA-1":
				h.SHA1 = strings.ToLower(value)
			case "Length":
				h.Length, _ = strconv.ParseInt(value, 10, 64)
			case "Blocksize":
				var parseErr error
				h.Blocksize, parseErr = strconv.ParseInt(value, 10, 64)
				if parseErr != nil {
					return h, fmt.Errorf("update: invalid Blocksize: %w", parseErr)
				}
			case "Hash-Lengths":
				parts := strings.Split(value, ",")
				if len(parts) != 3 {
					return h, fmt.Errorf("update: invalid Hash-Lengths")
				}
				values := []*int{&h.SeqMatches, &h.RsumBytes, &h.ChecksumBytes}
				for i, part := range parts {
					n, parseErr := strconv.Atoi(strings.TrimSpace(part))
					if parseErr != nil {
						return h, fmt.Errorf("update: invalid Hash-Lengths: %w", parseErr)
					}
					*values[i] = n
				}
			case "MTime":
				h.MTime, _ = http.ParseTime(value)
			}
		}
		if err != nil {
			if err != io.EOF {
				return h, err
			}
			break
		}
	}
	if h.SHA1 == "" || h.URL == "" {
		return h, fmt.Errorf("update: zsync header missing SHA-1 or URL")
	}
	return h, nil
}
func FetchZsync(ctx context.Context, c *http.Client, zsyncURL string) (ZsyncHeader, string, error) {
	var h ZsyncHeader
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, zsyncURL, nil)
	if err != nil {
		return h, "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.Do(req)
	if err != nil {
		return h, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return h, "", fmt.Errorf("update: zsync: %s", resp.Status)
	}
	h, err = ParseZsyncHeader(resp.Body)
	if err != nil {
		return h, "", err
	}
	ref, err := url.Parse(h.URL)
	if err != nil {
		return h, "", err
	}
	base, err := url.Parse(zsyncURL)
	if err != nil {
		return h, "", err
	}
	return h, base.ResolveReference(ref).String(), nil
}
func CheckZsync(ctx context.Context, c *http.Client, zsyncURL string, cur Current) (*Result, error) {
	h, u, err := FetchZsync(ctx, c, zsyncURL)
	if err != nil {
		return nil, err
	}
	hash, _, err := FileHashes(cur.Path)
	if err != nil {
		return nil, err
	}
	return &Result{Available: h.SHA1 != hash, URL: u, FileName: h.Filename, Size: h.Length, SHA1: h.SHA1, ZsyncURL: zsyncURL, Marker: h.SHA1}, nil
}

type zsyncSource struct{ url string }

func (s zsyncSource) Kind() string { return "zsync" }
func (s zsyncSource) Check(ctx context.Context, c *http.Client, cur Current) (*Result, error) {
	return CheckZsync(ctx, c, s.url, cur)
}
