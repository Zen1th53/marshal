package tui

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/update"
)

// packedRelease is a release archive that holds binary, and its checksum.
func packedRelease(t *testing.T, binary string) ([]byte, string) {
	t.Helper()
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	a := tar.NewWriter(z)
	if err := a.WriteHeader(&tar.Header{Name: "marshal", Mode: 0o755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Write([]byte(binary)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(a.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	return packed.Bytes(), fmt.Sprintf("%x", sha256.Sum256(packed.Bytes()))
}

func TestConfirmedUpdateUsesOfferedRelease(t *testing.T) {
	if update.PrivateEdition() || runtime.GOOS != "darwin" && runtime.GOOS != "linux" || runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64" {
		t.Skip("no public release for this build")
	}
	const (
		running = "v0.6.1"
		target  = "v0.6.2"
		binary  = "new Marshal binary"
	)
	packed, sum := packedRelease(t, binary)
	archive := fmt.Sprintf("marshal_%s_%s_%s.tar.gz", target[1:], runtime.GOOS, runtime.GOARCH)
	download := "/" + update.Repository + "/releases/download/" + target + "/"
	oldVersion, oldChecker := BuildVersion, newUpdateChecker
	BuildVersion = running
	t.Cleanup(func() { BuildVersion, newUpdateChecker = oldVersion, oldChecker })

	for _, mode := range []string{"endpoint off", "saved opt-out", "telemetry on"} {
		t.Run(mode, func(t *testing.T) {
			var feedDown atomic.Bool
			var telemetry, assets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/" + update.Repository + "/releases/latest", "/" + update.Repository + "/releases/latest":
					if feedDown.Load() {
						http.Error(w, "release feed unavailable", http.StatusServiceUnavailable)
						return
					}
					fmt.Fprintf(w, `{"tag_name":%q}`, target)
				case download + archive:
					assets.Add(1)
					w.Write(packed)
				case download + "checksums.txt":
					assets.Add(1)
					fmt.Fprintf(w, "%s  %s\n", sum, archive)
				case "/v1/installations/register", "/v1/telemetry/events":
					telemetry.Add(1)
					fmt.Fprint(w, `{}`)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			if mode == "endpoint off" {
				t.Setenv(cloud.EnvEndpoint, "off")
			} else {
				t.Setenv(cloud.EnvEndpoint, server.URL)
			}
			if mode == "saved opt-out" {
				if _, _, err := cloud.SetTelemetry(t.Context(), dir, false, running); err != nil {
					t.Fatal(err)
				}
			}
			stop := cloud.StartInstallationTelemetry(t.Context(), cloud.LoadConfig(), dir, cloud.ClientVersion(running))
			defer stop()
			file := filepath.Join(dir, "marshal")
			if err := os.WriteFile(file, []byte("old Marshal binary"), 0o755); err != nil {
				t.Fatal(err)
			}
			newUpdateChecker = func() *update.Checker {
				c := update.NewChecker()
				c.BaseAPI, c.BaseDownload = server.URL, server.URL
				c.Executable = func() (string, error) { return file, nil }
				return c
			}
			h := NewCommandHandler(&Workspace{})
			for _, step := range []struct{ command, want string }{
				{"/update", "MARSHAL " + target + " is available"},
				{"/update install", "/update install confirm " + target},
			} {
				out, err := h.Handle(t.Context(), step.command)
				if err != nil || !strings.Contains(out, step.want) {
					t.Fatalf("%s: %s (%v)", step.command, out, err)
				}
			}
			if n := assets.Load(); n != 0 {
				t.Fatalf("downloaded %d assets before confirmation", n)
			}
			feedDown.Store(true)
			out, err := h.Handle(t.Context(), "/update install confirm "+target)
			if err != nil || !strings.Contains(out, "MARSHAL "+target+" installed") {
				t.Fatalf("confirmed install: %s (%v)", out, err)
			}
			got, err := os.ReadFile(file)
			if err != nil || string(got) != binary || assets.Load() != 2 {
				t.Fatalf("installed %q, fetched %d assets: %v", got, assets.Load(), err)
			}
			if n := telemetry.Load(); (n > 0) != (mode == "telemetry on") {
				t.Fatalf("%s sent %d telemetry requests", mode, n)
			}
		})
	}
}

func TestUpdateInstallRequiresConfirmation(t *testing.T) {
	if update.PrivateEdition() {
		t.Skip("public updater disabled")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/releases/latest") {
			t.Errorf("unexpected download: %s", r.URL.Path)
		}
		w.Write([]byte(`{"tag_name":"v9.9.9","schema_version":1}`))
	}))
	defer server.Close()
	t.Setenv(update.APIEnv, server.URL)
	old := BuildVersion
	BuildVersion = "v1.0.0"
	defer func() { BuildVersion = old }()
	h := NewCommandHandler(&Workspace{})
	got, err := h.handleUpdate(context.Background(), []string{"install"})
	if err != nil || !strings.Contains(got, "from v1.0.0 → to v9.9.9") || !strings.Contains(got, "/update install confirm v9.9.9") {
		t.Fatalf("%s: %v", got, err)
	}
	got, err = h.handleUpdate(context.Background(), []string{"install", "confirm", "v9.9.9"})
	if err != nil || !strings.Contains(got, "schema v1;") {
		t.Fatalf("%s: %v", got, err)
	}
}

func TestDevUpdateDoesNotContactFeed(t *testing.T) {
	old := BuildVersion
	BuildVersion = "dev"
	defer func() { BuildVersion = old }()
	t.Setenv(update.APIEnv, "http://127.0.0.1:1")
	got, err := NewCommandHandler(&Workspace{}).handleUpdate(context.Background(), []string{"install"})
	if update.PrivateEdition() {
		return
	}
	if err != nil || !strings.Contains(got, "dev build") {
		t.Fatalf("%s: %v", got, err)
	}
}
