package antigravity

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Google's CLI installers publish a manifest for each OS and architecture.
const feed = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/"
const bucket = "https://storage.googleapis.com/antigravity-public/antigravity-cli/"
const limit = 512 << 20

var invalid = errors.New("Antigravity download failed verification")

// Install writes only to a new staging directory. Never run installer scripts
// or use archive paths as local filenames.
func Install(ctx context.Context, client http.Client, path string) error {
	client.Timeout = 10 * time.Minute
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	get := func(url string) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return nil, invalid
		}
		return res.Body, nil
	}
	manifest, err := get(feed + runtime.GOOS + "_" + runtime.GOARCH + ".json")
	if err != nil {
		return err
	}
	defer manifest.Close()
	var m struct{ URL, SHA512 string }
	if json.NewDecoder(io.LimitReader(manifest, 16384)).Decode(&m) != nil || !strings.HasPrefix(m.URL, bucket) || len(m.SHA512) != 128 {
		return invalid
	}
	body, err := get(m.URL)
	if err != nil {
		return err
	}
	defer body.Close()
	tmp, err := os.CreateTemp(filepath.Dir(path), "download-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	hash := sha512.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(body, limit+1))
	if err != nil || n == 0 || n > limit || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), m.SHA512) {
		return invalid
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		if !strings.HasSuffix(m.URL, ".exe") {
			return invalid
		}
		return write(path, tmp, n)
	}
	gz, err := gzip.NewReader(tmp)
	if err != nil {
		return err
	}
	defer gz.Close()
	archive := tar.NewReader(io.LimitReader(gz, limit))
	for {
		h, err := archive.Next()
		if err != nil {
			return invalid
		}
		if h.Name == "antigravity" && h.Typeflag == tar.TypeReg && h.Size > 0 && h.Size <= limit {
			return write(path, archive, h.Size)
		}
	}
}

func write(path string, src io.Reader, size int64) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return err
	}
	_, err = io.CopyN(out, src, size)
	return errors.Join(err, out.Close())
}
