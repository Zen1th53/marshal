package fetch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	maxArchive = 256 << 20
	maxProgram = 512 << 20
	// silence is how long a download may deliver nothing before it is given up.
	// A slow download that still delivers is never stopped.
	silence = 30 * time.Second
)

// Program downloads the archive of a release for one system, checks it against
// the checksums of the release and returns the program in it. pages is the
// address of the repository on the website. An error is one plain sentence.
func Program(ctx context.Context, pages, version, system, processor string, line func(string)) ([]byte, error) {
	name := fmt.Sprintf("marshal_%s_%s_%s.tar.gz", strings.TrimPrefix(version, "v"), system, processor)
	base := pages + "/releases/download/" + version + "/"

	sums, err := download(ctx, base+"checksums.txt", 1<<20, nil)
	if err != nil {
		return nil, fmt.Errorf("The checksums of %s could not be downloaded, so nothing was changed.", version)
	}
	want := checksumOf(string(sums), name)
	if want == "" {
		return nil, fmt.Errorf("The release %s has no checksum for this computer's program, so nothing was changed.", version)
	}
	line("Downloading Marshal " + version + ".")
	archive, err := download(ctx, base+name, maxArchive, line)
	if err != nil {
		return nil, fmt.Errorf("Marshal %s could not be downloaded, so nothing was changed.", version)
	}
	line("Checking the download.")
	have := sha256.Sum256(archive)
	if !strings.EqualFold(hex.EncodeToString(have[:]), want) {
		return nil, errors.New("The download does not match its checksum, so nothing was changed.")
	}
	program, err := unpack(archive)
	if err != nil {
		return nil, errors.New("The downloaded file has no Marshal program in it, so nothing was changed.")
	}
	return program, nil
}

func download(ctx context.Context, address string, limit int64, line func(string)) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watch := time.AfterFunc(silence, cancel)
	defer watch.Stop()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New(response.Status)
	}
	in := &counted{in: response.Body, total: response.ContentLength, line: line, alive: func() { watch.Reset(silence) }}
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("too large")
	}
	return data, err
}

// counted tells how far a download is, at most once for each quarter.
type counted struct {
	in          io.Reader
	total, done int64
	told        int64
	line        func(string)
	alive       func()
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.in.Read(p)
	if n > 0 {
		c.alive()
		c.done += int64(n)
		if c.line != nil && c.total > 0 {
			if quarter := c.done * 4 / c.total; quarter > c.told {
				c.told = quarter
				c.line(fmt.Sprintf("Downloaded %d%%.", quarter*25))
			}
		}
	}
	return n, err
}

// checksumOf finds the line of one file in a list made by sha256sum.
func checksumOf(sums, name string) string {
	for _, line := range strings.Split(sums, "\n") {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return f[0]
		}
	}
	return ""
}

func unpack(archive []byte) ([]byte, error) {
	unzipped, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	files := tar.NewReader(unzipped)
	for {
		file, err := files.Next()
		if err != nil {
			return nil, err // also at the end: there was no program
		}
		if file.Typeflag != tar.TypeReg || path.Clean(file.Name) != "marshal" {
			continue
		}
		if file.Size == 0 || file.Size > maxProgram {
			return nil, errors.New("not the size of a program")
		}
		return io.ReadAll(files)
	}
}
