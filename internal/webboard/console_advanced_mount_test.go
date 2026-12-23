package webboard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// The page gets the settings of a live server, and the edits it confirms go
// back through that server, so the switch and the saved record agree.
func TestConsoleAdvancedMount(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	h, path, _ := consoleHarness(t, true)
	before := boardFrame(t, h.s).SettingsActions
	if before.Console.Preference.Advanced {
		t.Fatal("Advanced must be off by default")
	}
	input, output := filepath.Join(t.TempDir(), "settings.json"), filepath.Join(t.TempDir(), "edits.json")
	raw, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "testdata/console-advanced-mount.cjs", input, output).CombinedOutput(); err != nil {
		t.Fatalf("console advanced mount: %v\n%s", err, out)
	}

	var edits []Command
	raw, err = os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &edits); err != nil {
		t.Fatal(err)
	}
	if len(edits) != 2 {
		t.Fatalf("the page confirmed %d edits, want on and off", len(edits))
	}
	for i, on := range []bool{true, false} {
		state := boardFrame(t, h.s).SettingsActions
		edit := edits[i]
		edit.Confirmation, edit.Preview = nil, false
		req := h.preview(t, actRequest{Action: "cmd", Token: state.Capabilities[0].Token, Command: edit})
		w := h.send(req, "http://"+h.s.addr)
		var receipt store.WebReceipt
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &receipt) != nil || receipt.Status != "applied" {
			t.Fatal(w.Code, w.Body.String())
		}
		saved, err := settingscatalog.ReadPreferences(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := settingscatalog.ConsolePreferenceFor(saved)
		want := before.Console.Preference
		want.Advanced = on
		if err != nil || !reflect.DeepEqual(got, want) || saved.Values["notifications"] != "off" {
			t.Fatalf("saved %+v, want %+v (%v)", got, want, err)
		}
	}
}
