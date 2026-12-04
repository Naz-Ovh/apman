package update

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

func FileHashes(path string) (string, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	a, b := sha1.New(), sha256.New()
	if _, err = io.Copy(io.MultiWriter(a, b), f); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(a.Sum(nil)), hex.EncodeToString(b.Sum(nil)), nil
}
func Download(ctx context.Context, c *http.Client, url, destDir string, progress func(int64, int64)) (name string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("update: download: %s", resp.Status)
	}
	f, err := os.CreateTemp(destDir, ".download-*.part")
	if err != nil {
		return "", err
	}
	name = f.Name()
	tempPath := name
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tempPath)
			name = ""
		}
	}()
	if err = f.Chmod(0755); err != nil {
		return "", err
	}
	var done, reported int64
	buf := make([]byte, 64*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			var w int
			w, err = f.Write(buf[:n])
			done += int64(w)
			if err != nil {
				return "", err
			}
			if w != n {
				return "", io.ErrShortWrite
			}
			if progress != nil && done-reported >= 64*1024 {
				progress(done, resp.ContentLength)
				reported = done
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if progress != nil {
		progress(done, resp.ContentLength)
	}
	return name, nil
}
func Verify(path, sha1hex, sha256hex string) error {
	if sha1hex == "" && sha256hex == "" {
		return nil
	}
	a, b, err := FileHashes(path)
	if err != nil {
		return err
	}
	if (sha1hex != "" && !strings.EqualFold(a, sha1hex)) || (sha256hex != "" && !strings.EqualFold(b, sha256hex)) {
		return fmt.Errorf("update: hash mismatch")
	}
	return nil
}
