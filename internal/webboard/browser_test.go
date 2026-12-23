package webboard

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// browserInput is what a browser gets from the Board: its files, its policy and
// one frame of a Manual project whose conversation has three waiting messages.
func browserInput(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "preferences.json")
	if _, err := settingscatalog.ApplyPreference(path, "notifications", "off", "owner", 0); err != nil {
		t.Fatal(err)
	}
	board := demoBoard("running", time.Now())
	board.Top.WorkMode = "manual"
	s, _, _ := startActing(t, board)
	if err := s.ConfigureSettings(SettingsConfig{Store: settingsStoreAt(t, filepath.Join(t.TempDir(), "settings.db")), Source: func() SettingsState {
		state := SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{}}
		state.EnableConsole(path, 0)
		return state
	}}); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Minute)
	s.ConfigureThread(func() (ThreadSource, bool) {
		return ThreadSource{Session: "chat-1", Conversation: "chat-1",
			Records: []vm.ThreadRecord{},
			Queue: &control.MessageQueue{Messages: []control.QueuedMessage{
				{ID: "m1", Text: "Look at the parser first and say what you would change.", State: "intent", Revision: 1},
				{ID: "m2", Text: "Then run the tests of the package.", State: "intent", Revision: 1},
				{ID: "m3", Text: "a-long-word-without-a-place-to-break-" + "abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789", State: "intent", Revision: 1},
			}},
			Facts: &control.SessionFacts{Provider: "codex", Model: control.Choices{Current: "big"}, SignedIn: new(true), Context: &control.ContextReading{Used: new(int64(50_000)), Size: new(int64(200_000)), At: at}},
		}, true
	})
	r := get(t, s, "GET", "/api/board", "", s.token)
	defer r.Body.Close()
	var frame json.RawMessage
	if r.StatusCode != http.StatusOK || json.NewDecoder(r.Body).Decode(&frame) != nil {
		t.Fatalf("the Board answered %d", r.StatusCode)
	}
	files := map[string][2]string{}
	for at, f := range static {
		files[at] = [2]string{f.name, f.contentType}
	}
	input, err := json.Marshal(map[string]any{"policy": contentSecurityPolicy, "files": files, "frame": frame})
	if err != nil {
		t.Fatal(err)
	}
	return input
}

// findBrowser gives a Chromium that is installed here and starts, or "".
func findBrowser() string {
	if named := os.Getenv("MARSHAL_TEST_BROWSER"); named != "" {
		return named
	}
	for _, name := range []string{"chrome-headless-shell", "headless_shell", "chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		found, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		// A package can leave its command behind when the browser itself is gone.
		if exec.Command(found, "--version").Run() == nil {
			return found
		}
	}
	const chrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	if _, err := os.Stat(chrome); err == nil {
		return chrome
	}
	return ""
}

func TestPageInABrowser(t *testing.T) {
	input := browserInput(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for the browser checks")
	}
	browser := findBrowser()
	if browser == "" {
		t.Skip("no Chromium is installed; MARSHAL_TEST_BROWSER can name one")
	}
	cmd := exec.Command(node, "testdata/browser.cjs", browser)
	cmd.Stdin = strings.NewReader(string(input))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
