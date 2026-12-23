package webboard

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"testing"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func TestConsoleStatusController(t *testing.T) {
	asset := static["/console-status-controller.js"]
	if asset.name != "page/console-status-controller.js" || asset.contentType != "text/javascript; charset=utf-8" {
		t.Fatal("missing status controller asset")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	wholeFrames(t)
	owner, path, _ := consoleHarness(t, true)
	visitor, _, _ := consoleHarness(t, false)
	pref := settingscatalog.DefaultConsolePreference()
	pref.Advanced, pref.HideDots = true, true
	if _, err := settingscatalog.ApplyConsolePreference(path, pref, "owner", 1); err != nil {
		t.Fatal(err)
	}

	// Keep the two disposable Board sessions out of arguments and test output.
	input, err := json.Marshal([][]string{
		{owner.s.Addr(), owner.s.token},
		{visitor.s.Addr(), visitor.s.token},
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), node, "testdata/console-status-controller.cjs")
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Console status controller: %v\n%s", err, out)
	}
	saved, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := settingscatalog.ConsolePreferenceFor(saved)
	if err != nil || saved.Revision != 11 || saved.Values["notifications"] != "off" || !got.Advanced || !got.HideDots {
		t.Fatalf("unexpected saved Console record at revision %d: %v", saved.Revision, err)
	}
}
