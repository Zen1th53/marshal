//go:build linux

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/usage"
)

// quotaUnknown is a provider whose limit cannot be read.
func quotaUnknown(provider string) usage.Quota {
	return usage.Quota{Provider: provider, Reason: usage.NotExposed}
}

func TestPickerSkippedForReturningUser(t *testing.T) {
	installPickerStubs(t, "codex", "claude")
	reset := time.Now().Add(3 * time.Hour)
	w := pickerWorkspace(t, quotaLeft("codex", 42, reset), quotaLeft("claude", 94, reset))
	if err := saveDefaultProvider(w.providerRoot(), "codex"); err != nil {
		t.Fatal(err)
	}
	if w.decideMarshalPicker(t.Context()) {
		t.Fatal("picker opened for a saved provider with quota left")
	}
	if w.pickerOpen() {
		t.Fatal("picker is open")
	}
}

// Even when only one of several installed engines is ready, the owner chooses.
func TestFirstRunNeverChoosesInSilence(t *testing.T) {
	installPickerStubs(t, "codex", "claude")
	reset := time.Now().Add(3 * time.Hour)
	several := pickerWorkspace(t, quotaLeft("codex", 94, reset), quotaLeft("claude", 50, reset))
	if several.decideMarshalPicker(t.Context()) || !several.plannerAsked().asked || loadDefaultProvider(several.providerRoot()) != "" {
		t.Fatal("Marshal chose between two ready engines")
	}
	if got, note := several.chooseMarshalProvider(t.Context()); got != "" || !strings.Contains(note, "Choose your engine in the Console") || loadDefaultProvider(several.providerRoot()) != "" {
		t.Fatalf("a chat start chose %q: %q", got, note)
	}
	one := pickerWorkspace(t, quotaLeft("codex", 94, reset), quotaLeft("claude", 0, reset))
	if one.decideMarshalPicker(t.Context()) || !one.plannerAsked().asked || loadDefaultProvider(one.providerRoot()) != "" {
		t.Fatal("the available engine was taken without asking")
	}
	one.sayPlanner("codex", []pickerCand{{provider: "codex"}, {provider: "claude", out: true}})
	one.showPlannerSaid()
	if !strings.Contains(one.answer, "Codex is your Marshal") || !strings.Contains(one.answer, "Claude Code is at its limit") {
		t.Fatalf("the choice was not said: %q", one.answer)
	}
	// A check that makes an engine ready answers before or after its engine is taken.
	one.recordCommandResultAt("", "/harness verify codex", "codex is ready", nil, nil)
	after := one.answer
	one.recordCommandResultAt("", "/harness verify codex", "codex is ready\nchecked", nil, nil)
	one.sayPlanner("codex", nil)
	one.showPlannerSaid()
	for _, got := range []string{after, one.answer} {
		if !strings.Contains(got, "codex is ready") || !strings.Contains(got, "Codex is your Marshal") {
			t.Fatalf("one answer replaced the other: %q", got)
		}
	}
	// An answer that the owner closed stays closed.
	one.closeBoardAnswer()
	one.sayPlanner("codex", nil)
	one.showPlannerSaid()
	if got := one.boardAnswerText(); got != "" {
		t.Fatalf("a closed answer opened again: %q", got)
	}
}

// The owner's engine cannot work at a later start: Marshal asks, and changes
// nothing until the owner answers, also with the same engine.
func TestLaterStartAsksInsteadOfSwitching(t *testing.T) {
	installPickerStubs(t, "codex", "claude")
	reset := time.Now().Add(3 * time.Hour)
	w := pickerWorkspace(t, quotaLeft("codex", 94, reset), quotaLeft("claude", 0, reset))
	root := w.providerRoot()
	if err := w.savePlannerChoice(root, "claude"); err != nil {
		t.Fatal(err)
	}
	if w.decideMarshalPicker(t.Context()) || project.SavedPlanner(root) != "claude" {
		t.Fatal("Marshal switched the owner's engine by itself")
	}
	if q := w.plannerAsked(); !q.asked || !strings.Contains(q.why, "Claude Code is at its limit") {
		t.Fatalf("the owner was not asked: %+v", q)
	}
	// An engine that cannot run does not block the start while another is installed.
	report := doctor.Report{Results: []doctor.Result{{Name: "execution.readiness", Verdict: doctor.Fail, Detail: "Your planner claude can't run: install `claude` on PATH."}}}
	leavePlannerToOwner(report, root)
	if blockers, _ := launchLines(report, project.Layout{}); len(blockers) != 0 {
		t.Fatalf("the start is blocked before the question: %q", blockers)
	}
	if err := w.savePlannerProvider(root, "claude"); err != nil || w.plannerAsked().asked {
		t.Fatal("the question stayed after the owner kept the engine")
	}
}

// Nothing has shown yet whether an engine is signed in: that alone does not take
// it from the owner. Any other cause, and an engine that is not there, does.
func TestOnlyAnUnknownSignInKeepsTheOwnersEngine(t *testing.T) {
	const unknown = "claude sign-in could not be confirmed"
	for name, tc := range map[string]struct {
		engine pickerCand
		want   bool
	}{
		"unknown sign-in":            {pickerCand{provider: "claude", failed: unknown}, true},
		"unknown, said by its check": {pickerCand{provider: "claude", readiness: unknown}, true},
		"unknown and at its limit":   {pickerCand{provider: "claude", failed: unknown, out: true}, false},
		"unknown and switched off":   {pickerCand{provider: "claude", failed: unknown, disabled: true}, false},
		"not signed in":              {pickerCand{provider: "claude", failed: "claude is not signed in"}, false},
		"ready":                      {pickerCand{provider: "claude"}, false},
		"not installed":              {pickerCand{provider: "agy", failed: unknown}, false},
	} {
		cands := []pickerCand{{provider: "codex", known: true, left: 94}, tc.engine}
		if got := onlyUnknown(cands, "claude"); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if why := plannerWhyNot("claude", []pickerCand{{provider: "claude", failed: unknown}}); why != "Claude Code has not shown yet that it is signed in." {
		t.Errorf("the owner reads %q", why)
	}
}

func TestFirstRunEnterContinuesWithoutPlanner(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	installPickerStubs(t, "codex")
	w := pickerWorkspace(t, quotaLeft("codex", 0, time.Now().Add(time.Hour)))
	if !w.decideMarshalPicker(t.Context()) || !w.pickerOpen() {
		t.Fatal("no setup screen when the only provider is out of limit")
	}
	if !w.handlePickerKey(KeyEvent{Type: KeyEnter}) || w.pickerOpen() {
		t.Fatal("Enter did not leave the first-run screen")
	}
	if _, err := os.Stat(filepath.Join(w.providerRoot(), ".marshal", "default-provider")); !os.IsNotExist(err) {
		t.Fatalf("Enter saved a provider: %v", err)
	}
}

func TestPickerSingleCandidateSkips(t *testing.T) {
	installPickerStubs(t, "codex")
	w := pickerWorkspace(t, quotaLeft("codex", 50, time.Now().Add(3*time.Hour)))
	if w.decideMarshalPicker(t.Context()) {
		t.Fatal("picker opened for a single usable candidate")
	}
	if got := loadDefaultProvider(w.providerRoot()); got != "codex" {
		t.Fatalf("single candidate was not saved: %q", got)
	}
}

func TestPickerTextShape(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false), now: time.Now()}
	v.first = firstRunView{rows: []firstRunRow{{"codex", "signed in"}, {"claude", "not signed in · run claude once in a terminal and sign in"}}}
	body := StripANSI(strings.Join(v.pickerBody(120, 12, 0), "\n"))
	for _, want := range []string{"codex", "signed in", "claude", "not signed in", "[r] check again"} {
		if !strings.Contains(body, want) {
			t.Fatalf("screen lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Who plans") {
		t.Fatalf("screen still asks who plans:\n%s", body)
	}
}

func TestAutomaticPlannerDoesNotHoldChatStart(t *testing.T) {
	root := newLaunchRepo(t)
	installPickerStubs(t, "codex", "claude")
	orig := launchDoctor
	launchDoctor = func(context.Context, string, doctor.Options) doctor.Report { return passReport() }
	defer func() { launchDoctor = orig }()

	reset := time.Now().Add(3 * time.Hour)
	w := &Workspace{workDir: root}
	w.provSource = fakePickerProviders{}
	w.usage.readFn = func(time.Time) []usage.Quota {
		return []usage.Quota{quotaLeft("codex", 0, reset), quotaLeft("claude", 94, reset)}
	}
	if err := saveDefaultProvider(root, "codex"); err != nil {
		t.Fatal(err)
	}

	ran := false
	w.afterLaunchCheck(func() { ran = true })
	w.runLaunchCheck(t.Context())

	// The saved provider is out of limit: the Console asks who goes on, and the
	// launch does not wait for the answer.
	if w.pickerOpen() {
		t.Fatal("the screen opened although claude can plan")
	}
	if !ran {
		t.Fatal("the start waited for the answer")
	}
	if got := loadDefaultProvider(root); got != "codex" || !w.plannerAsked().asked {
		t.Fatalf("planner = %q, want the owner's codex and a question", got)
	}
}

func TestMarshalModelSettlesLaunchPicker(t *testing.T) {
	installPickerStubs(t, "codex", "claude")
	w := pickerWorkspace(t)
	w.openPicker([]pickerCand{{provider: "codex"}, {provider: "claude"}}, 0, "")
	ran := false
	w.afterLaunchCheck(func() { ran = true })
	if _, err := w.marshalSetModel(t.Context(), []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	if w.pickerOpen() || !ran || w.decideMarshalPicker(t.Context()) {
		t.Fatal("explicit model choice did not settle the launch picker")
	}
}

// q quits while the picker waits: it is consumed and asks the workspace to exit.
func TestPickerQQuits(t *testing.T) {
	w := quitTestWorkspace(t)
	w.openPicker([]pickerCand{{provider: "codex", known: true, left: 40}, {provider: "claude"}}, 0, "")
	if !w.handlePickerKey(KeyEvent{Type: KeyRune, Rune: 'q'}) {
		t.Fatal("q was not consumed by the picker")
	}
	if !answerQuitAfterSettle(t, w) || !w.commandExitRequested() {
		t.Fatal("q then Enter did not exit")
	}
}

// At its start an attached window of the governed edition leaves the check of the
// chosen engine to its host: with a check in both, one sign-in is asked for
// twice. The default edition asks for none and checks at the start. An engine that is
// known to be out, or none chosen, is still this window's matter.
func TestAttachedWindowLeavesThePlannerCheckToItsHost(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour)
	for name, c := range map[string]struct {
		attached      bool
		saved, asked  string
		left          float64
		checks, opens bool
	}{
		"attached, chosen":           {attached: true, saved: "claude", left: 60, checks: editionExtreme},
		"own host":                   {saved: "claude", left: 60, checks: true},
		"attached, none chosen":      {attached: true, left: 60, checks: true},
		"attached, another asked":    {attached: true, saved: "claude", asked: "codex", left: 60, checks: true},
		"attached, chosen and spent": {attached: true, saved: "claude", checks: true, opens: true},
	} {
		t.Run(name, func(t *testing.T) {
			installPickerStubs(t, "claude")
			w := pickerWorkspace(t, quotaLeft("claude", c.left, reset))
			w.nativeStartupProvider = c.asked
			if c.attached {
				w.executionClient = struct{ control.Client }{}
			}
			if c.saved != "" {
				if err := saveDefaultProvider(w.providerRoot(), c.saved); err != nil {
					t.Fatal(err)
				}
			}
			w.permissions.signInAsked = []string{"synthetic"} // a check here begins by clearing it
			if opens := w.decideMarshalPicker(t.Context()); opens != c.opens {
				t.Errorf("the launch screen opens: %v", opens)
			}
			if checked := len(w.permissions.signInAsked) == 0; checked != c.checks {
				t.Errorf("this window checks the engines: %v", checked)
			}
		})
	}
}
