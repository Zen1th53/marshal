package antigravity

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestInstall(t *testing.T) {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	out := tar.NewWriter(gz)
	out.WriteHeader(&tar.Header{Name: "antigravity", Size: 3})
	out.Write([]byte("agy"))
	out.Close()
	gz.Close()
	sum := sha512.Sum512(archive.Bytes())
	client := http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if deadline, ok := r.Context().Deadline(); ok && time.Until(deadline) < 26*time.Minute {
			t.Fatal("too little time for the download")
		}
		var body io.Reader = bytes.NewReader(archive.Bytes())
		if strings.HasSuffix(r.URL.Path, ".json") {
			body = strings.NewReader(fmt.Sprintf(`{"url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/test.tar.gz","sha512":"%x"}`, sum))
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
	})}
	path := filepath.Join(t.TempDir(), "agy")
	sum[0] ^= 1
	if Install(context.Background(), client, path) == nil {
		t.Fatal("accepted damaged archive")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("published damaged download")
	}
	sum[0] ^= 1
	if err := Install(t.Context(), client, path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "agy" {
		t.Fatal(string(b))
	}
}
