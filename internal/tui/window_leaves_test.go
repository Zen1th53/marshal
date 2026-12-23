//go:build linux

package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
)

// reviewInHost has a Manual hand-in in the host's Board and a reviewer that
// works until it is stopped.
func reviewInHost(t *testing.T) (attachedPair, string, chan struct{}) {
	t.Helper()
	pair := attachedWindows(t)
	w := pair.board.workspace
	window, _ := pair.open(true)
	if got := typed(t, window, "/goal create Review the docs"); !strings.Contains(got, "Goal saved.") {
		t.Fatal(got)
	}
	goal, err := w.manualGoal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const runID = "RUN-attached-review"
	p := plan.ExecutionPlan{ID: "PLAN-attached-review", ProjectID: w.runtime.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateApproved, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(t.Context(), p, 0); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Reviewing, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.HandedIn, ResultCommit: "result"}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	started := make(chan struct{}, 2)
	service, _ := seedMarshalRunForReceiptTest(t, w, runID, run)
	if _, err := w.store.SetMarshalHandIn(t.Context(), runID, "docs", 1, marshal.HandIn{ResultCommit: "result"}); err != nil {
		t.Fatal(err)
	}
	service.Model = blockingManualReviewer{started: started}
	return pair, runID, started
}

// onlyAttempt is the one Manual step of the run.
func onlyAttempt(t *testing.T, w *Workspace, runID string) marshal.ManualAttempt {
	t.Helper()
	all := w.manualAttempts(t.Context(), runID)
	if len(all) != 1 {
		t.Fatalf("%d steps are recorded: %+v", len(all), all)
	}
	return all[0]
}

// orderReview types the review in a window, as its command line does.
func orderReview(t *testing.T, window *Workspace, started chan struct{}) {
	t.Helper()
	window.uiEvents = make(chan func(), 64)
	window.commandBusy.Store(true)
	window.startCommand(window.workers.context(), "/marshal review docs", func(ctx context.Context) (string, error) {
		return window.cmd.Handle(ctx, "/marshal review docs")
	})
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatalf("the review did not start: %s", window.GetUIState().LastOutput)
	}
}

// The owner's Ctrl+C in an attached terminal stops the planning step that the
// host runs for it. A window that only closes leaves the step running.
func TestCtrlCInAnAttachedWindowStopsTheStepInTheHost(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop bool
		end  func(*Workspace)
	}{
		{"Ctrl+C", true, func(w *Workspace) { w.handleTerminalKey(context.Background(), KeyEvent{Type: KeyCtrlC}) }},
		// As Close begins. Close then waits for the connection, which here is a
		// plain call into the host that nothing can cut.
		{"the window closes", false, func(w *Workspace) { w.workers.stop() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair := attachedWindows(t)
			host := pair.board.workspace
			window, _ := pair.open(true)
			typed(t, window, "/goal create Describe the interface")
			calls := manualTestModel(t, host)
			dir := filepath.Dir(calls)
			planner := strings.TrimSuffix(calls, ".calls")
			script, err := os.ReadFile(planner)
			if err != nil {
				t.Fatal(err)
			}
			const reads = "prompt=$(cat)\n"
			if !strings.Contains(string(script), reads) {
				t.Fatal("the stand-in planner reads its prompt another way now")
			}
			waits := reads + "echo x > '" + dir + "/began'\nwhile [ ! -e '" + dir + "/go' ]; do sleep 0.05; done\n"
			if err := os.WriteFile(planner, []byte(strings.Replace(string(script), reads, waits, 1)), 0o700); err != nil {
				t.Fatal(err)
			}
			release := func() { _ = os.WriteFile(filepath.Join(dir, "go"), nil, 0o600) }
			t.Cleanup(release) // a failure does not leave the host waiting
			exists := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }

			window.uiEvents = make(chan func(), 64)
			window.runCommand(window.workers.context(), "/marshal plan")
			waitForWorker(t, "the planner", func() bool { return exists("began") && host.manualStage.Load() != nil })
			tc.end(window)
			if tc.stop {
				waitForWorker(t, "the step to end", func() bool { return host.manualStage.Load() == nil })
				if exists("codex.calls") {
					t.Fatal("the planner went on after Ctrl+C")
				}
				return
			}
			if host.manualStage.Load() == nil {
				t.Fatal("the step ended with the window")
			}
			release()
			waitForWorker(t, "the plan", func() bool { return exists("codex.calls") && host.manualStage.Load() == nil })
		})
	}
}

// One of two windows leaves. The step it ordered and the other window go on.
func TestOneOfTwoWindowsLeaves(t *testing.T) {
	pair, runID, started := reviewInHost(t)
	first, _ := pair.open(true)
	second, _ := pair.open(true)
	orderReview(t, first, started)
	first.homeBoard = true
	first.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	first.requestQuit(t.Context())
	if kind, hold := first.quitAsking(); kind != quitAskLeave || !slices.Contains(hold.running, "the review of docs") {
		t.Fatalf("the question: %v %+v", kind, hold)
	}
	if !answerQuitAfterSettle(t, first) {
		t.Fatal("Enter did not leave")
	}
	first.Close()

	host := pair.board.workspace
	if got := typed(t, second, "/status"); got == "" {
		t.Fatal("the other window gets no answer")
	}
	if a := onlyAttempt(t, host, runID); !a.Finished.IsZero() || a.Outcome != "" {
		t.Fatalf("the step ended with the window: %+v", a)
	}
	if got := quitAnswer(second); second.commandExitRequested() {
		t.Fatalf("the other window leaves too: %s", got)
	}
	second.requestQuit(t.Context())
	if _, hold := second.quitAsking(); !slices.Contains(hold.running, "the review of docs") {
		t.Fatalf("the other window does not see the step: %+v", hold)
	}
}

// Two windows answer one card at the same moment: the host does it once, and the
// other window reads that the card is gone.
func TestTwoWindowsAnswerOneCard(t *testing.T) {
	pair := attachedWindows(t)
	host := pair.board.workspace
	root := host.runtime.ProjectRoot()
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Closed, Tasks: []marshal.Task{{PlanTaskID: "a"}}}
	if _, err := host.store.SetMarshalRun(t.Context(), host.projectID, "one", run, 0); err != nil {
		t.Fatal(err)
	}
	if err := app.SaveWorkerAttempt(root, app.NativeAgentRecord{AttemptID: "ATTEMPT-one", RunID: "one", TaskID: "a", Role: "task", Outcome: "completed", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	host.readOldWorkers(t.Context(), host.runtime)

	card := func(w *Workspace, client control.Client) (v2Decision, bool) {
		w.readHostView(t.Context(), client)
		found, _ := w.v2Candidates(w.v2OwnerCards(), time.Now(), nil, nil, nil, "")
		i := slices.IndexFunc(found, func(d v2Decision) bool { return d.kind == decisionOldWorkers })
		if i < 0 {
			return v2Decision{}, false
		}
		return found[i], true
	}
	type side struct {
		w      *Workspace
		client *ownerClient
		card   v2Decision
		choice string
		text   string
		err    error
	}
	sides := []*side{{choice: oldWorkersKeep}, {choice: oldWorkersRemove}}
	for _, s := range sides {
		s.w, s.client = pair.open(true)
		waitForCrashReport(t, "the card", func() (ok bool) { s.card, ok = card(s.w, s.client); return ok })
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, s := range sides {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			s.text, s.err = s.w.decideOldWorkers(s.w.decisionRevision(s.card), s.choice)
		}()
	}
	close(start)
	wg.Wait()
	won, lost := sides[0], sides[1]
	if won.err != nil {
		won, lost = lost, won
	}
	if won.err != nil || lost.err == nil {
		t.Fatalf("keep: %q %v; remove: %q %v", sides[0].text, sides[0].err, sides[1].text, sides[1].err)
	}
	kept := func() bool { _, err := app.LoadWorkerAttempt(root, "ATTEMPT-one"); return err == nil }
	switch {
	case !strings.Contains(plainCommandError("That", lost.err), "changed since"):
		t.Fatalf("the late window reads: %v", lost.err)
	case won.choice == oldWorkersKeep && (!strings.HasPrefix(won.text, "Kept the old records of 1 worker") || !kept()):
		t.Fatalf("keep won: %q, kept %v", won.text, kept())
	case won.choice == oldWorkersRemove:
		waitForCrashReport(t, "the records to go", func() bool { return !kept() })
	}
	for _, s := range sides {
		waitForCrashReport(t, "the card to leave", func() bool { _, ok := card(s.w, s.client); return !ok })
	}
}

// hungHost takes every request and answers none.
type hungHost struct {
	control.Client
	asked chan struct{}
}

func (h *hungHost) hang(ctx context.Context) error {
	select {
	case h.asked <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

func (h *hungHost) Subscribe(ctx context.Context, _ control.Cursor) (control.Subscription, error) {
	return nil, h.hang(ctx)
}

func (h *hungHost) Snapshot(ctx context.Context, _ control.Query) (control.Snapshot, error) {
	return control.Snapshot{}, h.hang(ctx)
}

func (h *hungHost) Submit(ctx context.Context, _ control.Command) (control.Receipt, error) {
	return control.Receipt{}, h.hang(ctx)
}

func (h *hungHost) SessionOperation(ctx context.Context, _ control.SessionCommand) (control.SessionReply, error) {
	return control.SessionReply{}, h.hang(ctx)
}

// A host that hangs neither makes the question lie nor keeps the window.
func TestWindowLeavesAHostThatHangs(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-hung-host", false)
	w.homeBoard = true
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	host := &hungHost{asked: make(chan struct{}, 1)}
	w.AttachExecutionClient(host)
	select {
	case <-host.asked:
	case <-time.After(10 * time.Second):
		t.Fatal("the window did not ask its host")
	}
	statusPress(t, w, "q")
	kind, hold := w.quitAsking()
	if s := quitAskStatus(kind, hold); kind != quitAskLeave || !hold.unknown || !strings.Contains(s, "not known") || strings.Contains(s, "keeps running") {
		t.Fatalf("question %v %q", kind, s)
	}
	if text := frameText(w, 170, 45); !strings.Contains(text, "Marshal's host does not answer") {
		t.Fatalf("the screen does not say it:\n%s", text)
	}
	if !answerQuitAfterSettle(t, w) {
		t.Fatal("Enter did not leave")
	}
	closed := make(chan struct{})
	go func() { w.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(20 * time.Second):
		t.Fatal("the window waits for the host that hangs")
	}
}

// Leaving names a message that was typed and not sent, wherever it stands, and
// not a command.
func TestLeavingNamesAnUnsentMessage(t *testing.T) {
	const lost = "The message you did not send is lost."
	for name, tc := range map[string]struct {
		console bool
		text    string
		want    bool
	}{
		"console message": {true, "please add a test", true},
		"console nothing": {true, "", false},
		"chat message":    {false, "please add a test", true},
		"chat command":    {false, "/status", false},
		"chat nothing":    {false, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			var w *Workspace
			if tc.console {
				w, _ = waitingConsole(t, true)
				statusPress(t, w, "\t")
			} else {
				w = emptyBoardWorkspace(t)
				t.Cleanup(w.Close)
				withDrawnChat(t, w)
				w.focusNativeChat(true)
			}
			for _, r := range tc.text {
				statusPress(t, w, string(r))
			}
			if tc.console {
				statusPress(t, w, "\t")
			} else {
				statusPress(t, w, "\x1b[23~") // F11: back to the Board
			}
			statusPress(t, w, "q")
			lines, _, _ := w.frameLinesFull(170, 45)
			text := StripANSI(strings.Join(lines, "\n"))
			if !strings.Contains(text, "Leave this terminal?") || strings.Contains(text, lost) != tc.want {
				t.Fatalf("the question on leaving:\n%s", text)
			}
		})
	}
}
