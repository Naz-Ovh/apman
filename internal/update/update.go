package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type Current struct {
	Path, Version, Marker string
	Arch                  string // installed AppImage arch, e.g. x86_64; "" if unknown
}
type Result struct {
	Available              bool
	Version, URL, FileName string
	Size                   int64
	SHA1, SHA256           string
	ZsyncURL               string // absolute URL of the .zsync file when the update was found through one, "" otherwise
	Marker                 string
}
type Source interface {
	Kind() string
	Check(context.Context, *http.Client, Current) (*Result, error)
}

var (
	ErrNoSource    = errors.New("update: no update information")
	ErrUnsupported = errors.New("update: unsupported update information")
)

const UserAgent = "apman"

func Parse(info string) (Source, error) {
	info = strings.TrimSpace(info)
	if info == "" {
		return nil, ErrNoSource
	}
	parts := strings.Split(info, "|")
	switch parts[0] {
	case "zsync", "static":
		if len(parts) != 2 || parts[1] == "" {
			return nil, fmt.Errorf("update: invalid %q: %w", info, ErrUnsupported)
		}
		u, err := url.Parse(parts[1])
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("update: invalid %q: %w", info, ErrUnsupported)
		}
		if parts[0] == "zsync" {
			return zsyncSource{url: parts[1]}, nil
		}
		return staticSource{url: parts[1]}, nil
	case "gh-releases-zsync", "github", "gitlab", "forgejo":
		required := 4
		if parts[0] == "gh-releases-zsync" || parts[0] == "forgejo" {
			required = 5
		}
		if len(parts) != required {
			return nil, fmt.Errorf("update: invalid %q: %w", info, ErrUnsupported)
		}
		for i := 1; i < required; i++ {
			if parts[i] == "" && (i != required-1 || parts[0] == "gh-releases-zsync") {
				return nil, fmt.Errorf("update: invalid %q: %w", info, ErrUnsupported)
			}
		}
		pattern := parts[required-1]
		if pattern == "" {
			pattern = "*.AppImage"
		}
		switch parts[0] {
		case "gh-releases-zsync":
			return ghZsyncSource{parts[1], parts[2], parts[3], pattern}, nil
		case "github":
			return githubSource{parts[1], parts[2], pattern}, nil
		case "gitlab":
			return gitlabSource{parts[1], parts[2], pattern}, nil
		default:
			return forgejoSource{parts[1], parts[2], parts[3], pattern}, nil
		}
	default:
		return nil, fmt.Errorf("update: kind %q: %w", parts[0], ErrUnsupported)
	}
}
