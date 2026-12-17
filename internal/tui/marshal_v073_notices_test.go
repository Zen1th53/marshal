package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

// A revision MARSHAL drafted for delivery and waiting for the owner's Accept
// reaches the Marshal chat once, so the planner can say so.
func TestArchitectureAcceptWaitReachesTheMarshalChatOnce(t *testing.T) {
	w, told := runNoticeFixture(t)
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-1"
	m.mu.Unlock()
	publish := func(p *MarshalPanel) { w.marshalPublish(m, "RUN-1", p) }
	verifying := func(progress string) *MarshalPanel {
		p := runNoticePanel("RUN-1", marshal.Verifying, marshal.WorkModeAuto, nil)
		p.run.ArchitectureProgress = progress
		return p
	}
	publish(runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeAuto, nil))
	publish(verifying("Drafting revision 3"))
	publish(verifying(archAcceptProgress + "3"))
	got := nextRunNotice(t, told)
	if got == runStartedNotice(2) {
		got = nextRunNotice(t, told)
	}
	// Since v0.9.3 Home's keys are few (o is a Ctrl+K action): the notice
	// sends the owner to the Web Board with w (architectureAcceptHint).
	for _, want := range []string{"Accept architecture revision 3", architectureAcceptHint} {
		if !strings.Contains(got, want) {
			t.Fatalf("Accept wait notice lacks %q: %q", want, got)
		}
	}
	publish(verifying(archAcceptProgress + "3"))
	noRunNotice(t, told, "the same wait was published again")
}

// A review or final check moved to another provider is told to the Marshal
// chat once per move.
func TestMovedCheckToldToThePlannerOnce(t *testing.T) {
	w, told := runNoticeFixture(t)
	w.tellPlannerOnce("The review of task t1 moved from Antigravity to Codex.")
	if got := nextRunNotice(t, told); got != marshalNotePrefix+"The review of task t1 moved from Antigravity to Codex." {
		t.Fatalf("told %q", got)
	}
	w.tellPlannerOnce("The review of task t1 moved from Antigravity to Codex.")
	noRunNotice(t, told, "the same move was told twice")
}

// The moved-check Activity lines put what moved and where first, so the
// reason is the part a narrow row loses, never the news.
func TestMovedCheckActivityImportantWordsFirst(t *testing.T) {
	line := app.ReviewMovedActivity("t1", "Antigravity", "Codex", "the model refused the request because of a long policy text")
	if !strings.HasPrefix(line, "Moved the review of task t1 to Codex: Antigravity could not review (") {
		t.Fatalf("review move line: %q", line)
	}
	if line := app.FinalCheckMovedActivity("Claude", "Codex", "limit"); !strings.HasPrefix(line, "Moved the final check to Codex: Claude could not do it (") {
		t.Fatalf("final check move line: %q", line)
	}
}

// A long Activity line on the home wraps under itself instead of being cut,
// so the reason stays readable; a short one stays one row.
func TestHomeActivityWrapsLongLine(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true)}
	reason := "the provider refused the request: quota exhausted for the model gemini until the weekly reset on Monday at noon"
	long := vm.Event{At: time.Now(), Kind: "note", Text: app.ReviewMovedActivity("t1", "Antigravity", "Codex", reason)}
	rows := v.homeActivity(long, 100)
	if len(rows) < 2 || len(rows) > homeActivityRows {
		t.Fatalf("long line in %d rows: %q", len(rows), rows)
	}
	joined := strings.Join(strings.Fields(StripANSI(strings.Join(rows, " "))), " ")
	if !strings.Contains(joined, "weekly reset on Monday at noon") {
		t.Fatalf("the reason was cut: %q", joined)
	}
	for _, r := range rows {
		if VisibleLen(r) > 100 {
			t.Fatalf("row wider than the pane: %q", r)
		}
	}
	short := vm.Event{At: time.Now(), Kind: "merge", Text: "t1 merged"}
	if rows := v.homeActivity(short, 100); len(rows) != 1 {
		t.Fatalf("short line wrapped: %q", rows)
	}
}

// A run that something in this process already resumed before the chat's
// start reached it still says, once, that it continues after an unexpected
// stop; before, that path was silent.
func TestRecoveredRunActivityOnceWhenAlreadyDriving(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	t.Cleanup(w.Close)
	m := w.marshalSession()
	_, cancel, err := m.reserve()
	if err != nil {
		t.Fatal(err)
	}
	defer m.finish(cancel)
	m.mu.Lock()
	m.runID = "RUN-1"
	m.mu.Unlock()
	run := marshal.Run{State: marshal.Dispatching, Settings: marshal.DefaultSettings()}
	run.Settings.WorkMode = marshal.WorkModeAuto
	if !w.continueRecoveredRun(context.Background(), "RUN-1", run) {
		t.Fatal("a run already driven here was not reported as continuing")
	}
	if !w.continueRecoveredRun(context.Background(), "RUN-1", run) {
		t.Fatal("the second startup path lost the driving run")
	}
	count := 0
	for _, n := range w.noteList() {
		if n.Text == recoveredRunActivity {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("recovered-run line recorded %d times: %+v", count, w.noteList())
	}
}

// At launch the latest stored run that was executing is taken on even when
// the Marshal chat did not start; the Activity says so.
func TestLaunchContinuesInterruptedRunWithoutChat(t *testing.T) {
	ctx := context.Background()
	repo := testgit.New(t)
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	binding, found := projectid.LoadBinding(filepath.Join(repo.Path(), projectid.StateDirName))
	if !found {
		t.Fatal("no project identity")
	}
	ws := NewWorkspace(runtime.Store(), runtime.ProjectID(), "recover-session")
	ws.workDir = repo.Path()
	t.Cleanup(ws.Close)
	ws.AttachRuntime(runtime, binding.ID)
	run := marshal.Run{PlanID: "PLAN-1", PlanVersion: 1, State: marshal.Dispatching, Settings: marshal.DefaultSettings(), Repository: ws.workDir, TargetRef: "refs/heads/main"}
	run.Settings.WorkMode = marshal.WorkModeAuto
	if _, err := ws.runtime.Marshal().Store.SetMarshalRun(ctx, ws.runtime.Marshal().ProjectID, "RUN-crashed", run, 0); err != nil {
		t.Fatal(err)
	}
	ws.continueStoredRunAtStart(ctx)
	var texts []string
	for _, n := range ws.noteList() {
		texts = append(texts, n.Text)
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, recoveredRunActivity) {
		t.Fatalf("launch said nothing about the interrupted run: %q", joined)
	}
}
