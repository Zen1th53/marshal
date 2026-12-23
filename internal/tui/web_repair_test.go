package tui

import (
	"context"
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

	"github.com/Zen1th53/marshal/internal/update"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The page connects Marshal's own tools again with one press. The button is there
// only while they have failed, and the failure goes only when it worked.
func TestWebReconnectsMarshalsTools(t *testing.T) {
	w, _ := teamWorkspace(t, "team-tools")
	old := webStartChat
	t.Cleanup(func() { webStartChat = old })
	var starts int
	var fails error
	webStartChat = func(*Workspace, context.Context) error { starts++; return fails }
	const op = "team/tools.reconnect"
	if _, ok := teamCapability(w, op, ""); ok {
		t.Fatal("offered while the tools work")
	}
	_ = w.marshalMCPLaunchFailed(t.Context(), "codex", errors.New("synthetic failure"))
	c := mustTeamCapability(t, w, op, "marshal-tools")
	b := w.webBoardFrame()
	if b.System.MCPFailure == "" || strings.ContainsAny(b.System.MCPFailure, "/`") {
		t.Fatalf("the page reads %q", b.System.MCPFailure)
	}
	if d := w.webRunDetails(t.Context()); d.MCP != b.System.MCPFailure {
		t.Fatalf("the run details read %q", d.MCP)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.busy = true
	m.mu.Unlock()
	if _, ok := teamCapability(w, op, ""); ok {
		t.Fatal("offered in the middle of a step")
	}
	m.mu.Lock()
	m.busy = false
	m.mu.Unlock()

	fails = errors.New("still no connection")
	if r := w.webTeamCommand(runTestAction(t, w, c, "60112233445566778899aabbccddeeff", webboard.SettingPayload{})); r.Status != "refused" || !strings.Contains(r.Text, "Still no connection") && !strings.Contains(r.Text, "still no connection") || !w.mcpFailed() {
		t.Fatalf("failed: %+v", r)
	}
	fails = nil
	if r := w.webTeamCommand(runTestAction(t, w, c, "61112233445566778899aabbccddeeff", webboard.SettingPayload{})); r.Status != "done" || w.mcpFailed() {
		t.Fatalf("connected: %+v, failed %v", r, w.mcpFailed())
	}
	if r := w.webTeamCommand(runTestAction(t, w, c, "62112233445566778899aabbccddeeff", webboard.SettingPayload{})); r.Status != "refused" || starts != 2 {
		t.Fatalf("pressed again: %+v after %d starts", r, starts)
	}
}

// The page installs Marshal's own update with one press: exactly the release on
// the button, verified as the terminal's update is, and nothing when the feed
// offers another one by then.
func TestWebInstallsTheOfferedUpdate(t *testing.T) {
	const running, target, binary = "v0.6.1", "v0.6.2", "new Marshal binary"
	w, _ := teamWorkspace(t, "team-update")
	oldVersion, oldChecker := BuildVersion, newUpdateChecker
	BuildVersion = running
	t.Cleanup(func() { BuildVersion, newUpdateChecker = oldVersion, oldChecker })
	const op = "team/update.install"
	if _, ok := teamCapability(w, op, ""); ok {
		t.Fatal("offered without a newer release")
	}
	w.setUpdateAvailable(target)
	if update.PrivateEdition() {
		if _, ok := teamCapability(w, op, ""); ok {
			t.Fatal("this edition does not replace itself")
		}
		return
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" || runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64" {
		t.Skip("no public release for this build")
	}
	packed, sum := packedRelease(t, binary)
	archive := fmt.Sprintf("marshal_%s_%s_%s.tar.gz", target[1:], runtime.GOOS, runtime.GOARCH)
	download := "/" + update.Repository + "/releases/download/" + target + "/"
	var latest atomic.Value
	var assets atomic.Int32
	latest.Store("v0.6.3")
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/" + update.Repository + "/releases/latest":
			fmt.Fprintf(rw, `{"tag_name":%q}`, latest.Load())
		case download + archive:
			assets.Add(1)
			_, _ = rw.Write(packed)
		case download + "checksums.txt":
			assets.Add(1)
			fmt.Fprintf(rw, "%s  %s\n", sum, archive)
		default:
			http.NotFound(rw, r)
		}
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "marshal")
	if err := os.WriteFile(file, []byte("old Marshal binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	newUpdateChecker = func() *update.Checker {
		c := update.NewChecker()
		c.BaseAPI, c.BaseDownload = server.URL, server.URL
		c.Executable = func() (string, error) { return file, nil }
		return c
	}
	press := func(id string) webboard.Result {
		c := mustTeamCapability(t, w, op, "marshal")
		if len(c.Values) != 1 || c.Values[0] != w.GetUIState().UpdateAvailable {
			t.Fatalf("the button names %v", c.Values)
		}
		return w.webTeamCommand(runTestAction(t, w, c, id, webboard.SettingPayload{}))
	}
	if r := press("70112233445566778899aabbccddeeff"); r.Status != "refused" || assets.Load() != 0 || w.GetUIState().UpdateAvailable != "v0.6.3" {
		t.Fatalf("another release: %+v, %d downloads, on offer %q", r, assets.Load(), w.GetUIState().UpdateAvailable)
	}
	w.setUpdateAvailable(target)
	latest.Store(target)
	if r := press("71112233445566778899aabbccddeeff"); r.Status != "done" || !strings.Contains(r.Text, target+" is installed") || strings.Contains(r.Text, file) {
		t.Fatalf("install: %+v", r)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != binary {
		t.Fatalf("installed %q: %v", got, err)
	}
	if _, ok := teamCapability(w, op, ""); ok {
		t.Fatal("still offered after it was installed")
	}
}
