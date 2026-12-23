//go:build linux

package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// A diff that is not there at the first look appears on the card later, and
// never while the owner is answering it.
func TestConsoleDiffThatComesLate(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "late-diff")
	t.Cleanup(w.Close)
	w.screen = NewScreen(nil)
	w.boardSettings.workMode = "manual"
	p := demoStallPanel(marshal.Reviewing)
	p.run.PlanVersion, p.run.Settings.WorkMode = 1, marshal.WorkModeManual
	task := &p.run.Tasks[0]
	task.State, task.BaseCommit, task.ResultCommit = marshal.HandedIn, "base", "result"
	if _, err := rt.Store().SetMarshalRun(t.Context(), rt.ProjectID(), p.RunID, p.run, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Store().SetMarshalTask(t.Context(), p.RunID, *task, 0); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = p.RunID
	m.mu.Unlock()
	w.mu.Lock()
	w.state.Marshal = p
	w.mu.Unlock()
	w.permissions.inbox = []permission.Request{{Kind: "marshal-command", RunID: p.RunID, Object: "/marshal accept " + task.PlanTaskID, ApprovalBinding: app.TaskCommandDigest(*task)}}
	c := mountTestAttention(w)
	if c.attention.dock.Target().Tree != "result" {
		t.Fatalf("the card is not shown: %+v", c.attention.dock.Target())
	}
	if w.sampleConsoleEvidence(t.Context()) {
		t.Fatal("a diff before the hand-in")
	}
	if _, err := rt.Store().SetMarshalHandIn(t.Context(), p.RunID, task.PlanTaskID, 1, marshal.HandIn{BaseCommit: "base", ResultCommit: "result", Diff: "diff --git a/example b/example\n+reviewed line\n"}); err != nil {
		t.Fatal(err)
	}
	c.looked = time.Now()
	if w.sampleConsoleEvidence(t.Context()) {
		t.Fatal("looked again without a pause")
	}
	c.looked = time.Time{}
	c.attention.arm.armed = true
	if w.sampleConsoleEvidence(t.Context()) {
		t.Fatal("the diff replaced an answer in progress")
	}
	c.attention.arm.armed = false
	if !w.sampleConsoleEvidence(t.Context()) || len(c.attention.evidence.files) != 1 {
		t.Fatal("the late diff was not found")
	}
	c.looked = time.Time{}
	if w.sampleConsoleEvidence(t.Context()) {
		t.Fatal("a diff that is there was read again")
	}
}

// While y and t answer the usage counts question, the Console shows it.
func TestConsoleShowsUsageCountsQuestion(t *testing.T) {
	w := consoleStatusWorkspace(t)
	ask := func(open bool) {
		w.v2m.mu.Lock()
		w.v2m.running, w.v2m.at = true, time.Now() // no probe replaces the reading
		w.v2m.probe = v2Probe{TelemetryOn: true, Told: !open}
		w.v2m.mu.Unlock()
	}
	ask(true) // before the first paint, which would start a probe
	c := mountTestAttention(w)
	c.focus = &consoleFocus{keys: true}
	panels := w.newConsolePanels("owner", nil)
	frame := func() string {
		return strings.Join(strings.Fields(StripANSI(strings.Join(w.paintHome(boardVisual{theme: w.theme}, 120, 40), "\n"))), " ")
	}
	if !w.usageAsked(w.boardV2()) {
		t.Fatal("the question is not open")
	}
	if text := frame(); !strings.Contains(text, "Nothing is sent until you answer: [y] keep them on") {
		t.Fatalf("y and t answer a question that is not shown:\n%s", text)
	}
	c.focus.keys = false
	if text := frame(); !strings.Contains(text, "until you answer: Tab, then [y]") {
		t.Fatalf("in the message box:\n%s", text)
	}
	c.focus.keys = true
	if took, _ := panels.Key(t.Context(), true, consolePanelsRune('t')); took {
		t.Fatal("the panels took t from the question")
	}
	ask(false)
	if text := frame(); strings.Contains(text, "usage counts") {
		t.Fatalf("still asked after the answer:\n%s", text)
	}
}

// The panels save under the name of who is attached, so the store refuses a
// visitor.
func TestConsolePanelsSaveAsTheAttachedPerson(t *testing.T) {
	w, _, path := consolePanelsWorkspace(t)
	for actor, saved := range map[string]bool{"visitor": false, "owner": true} {
		cp := w.newConsolePanels(actor, nil)
		cp.prefsPath = func() (string, error) { return path, nil }
		pref, revision, _ := cp.consoleAdvancedPreference()
		cp.setAdvanced(pref, revision, !pref.Advanced)
		if got, _ := consolePanelsPref(t, path); (got.Advanced != pref.Advanced) != saved {
			t.Errorf("%s: saved %v", actor, !saved)
		}
	}
}

func TestSettingsPinCommand(t *testing.T) {
	st, w := settingsWorkspace(t)
	key := ""
	for _, r := range settingscatalog.Registry() {
		if keys := pinnedKeys(pinRow(r.Key)); len(keys) == 1 {
			key = r.Key
			break
		}
	}
	if key == "" {
		t.Fatal("no single setting can be pinned")
	}
	held := func(key string) bool {
		t.Helper()
		intents, err := st.SettingIntents(t.Context(), w.projectID)
		if err != nil {
			t.Fatal(err)
		}
		i, ok := intents.Find(key)
		return ok && i.Reason == store.SettingIntentKept
	}
	// Only the owner pins.
	if _, err := w.marshalSettings(withAutomaticProposalContext(t.Context()), []string{key, "pin"}); err == nil || held(key) {
		t.Fatalf("the Marshal pinned %s: %v", key, err)
	}
	before, _ := st.GetMarshalSettings(t.Context(), w.projectID)
	if out, err := w.cmd.Handle(t.Context(), "/marshal settings "+key+" pin"); err != nil || !strings.HasPrefix(out, "Pinned: "+key+".") || !held(key) {
		t.Fatalf("%q %v", out, err)
	}
	after, _ := st.GetMarshalSettings(t.Context(), w.projectID)
	if fmt.Sprint(before.Value) != fmt.Sprint(after.Value) {
		t.Fatal("a pin changed a value")
	}
	// A model and its effort are one choice.
	if _, err := w.marshalSettings(t.Context(), []string{settingscatalog.MarshalEffortKey, "pin"}); err != nil || !held(settingscatalog.MarshalModelKey) || !held(settingscatalog.MarshalEffortKey) {
		t.Fatalf("model and effort: %v", err)
	}
	// A setting that is the owner's anyway takes no pin.
	if out, err := w.marshalSettings(t.Context(), []string{"work-mode", "pin"}); err == nil {
		t.Fatalf("work-mode: %q", out)
	}
}

// Codex takes trust from the computer's configuration too, the person's own over it.
func TestCodexTrustFromSystemConfiguration(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	old := codexSystemConfig
	t.Cleanup(func() { codexSystemConfig = old })
	codexSystemConfig = filepath.Join(t.TempDir(), "config.toml")
	ruleWrite(t, codexSystemConfig, fmt.Sprintf("[projects.%q]\ntrust_level = \"trusted\"\n", root))
	if got := codexProjectTrust(root, home, nil); got != "trusted" {
		t.Fatalf("system configuration: %q", got)
	}
	ruleWrite(t, filepath.Join(home, "config.toml"), fmt.Sprintf("[projects.%q]\ntrust_level = \"untrusted\"\n", root))
	if got := codexProjectTrust(root, home, nil); got != "untrusted" {
		t.Fatalf("the person's own configuration: %q", got)
	}
}
