package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// attachedCard is the card of this kind that window shows now, as it is told by
// its host.
func attachedCard(t *testing.T, window *Workspace, client *ownerClient, kind string) (v2Decision, bool) {
	t.Helper()
	window.readHostView(t.Context(), client)
	found, _ := window.v2Candidates(window.v2OwnerCards(), time.Now(), nil, nil, nil, "")
	i := slices.IndexFunc(found, func(d v2Decision) bool { return d.kind == kind })
	if i < 0 {
		return v2Decision{}, false
	}
	return found[i], true
}

// askOldRecords makes the host ask about the records of one worker of a closed run.
func askOldRecords(t *testing.T, host *Workspace) {
	t.Helper()
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Closed, Tasks: []marshal.Task{{PlanTaskID: "a"}}}
	if _, err := host.store.SetMarshalRun(t.Context(), host.projectID, "one", run, 0); err != nil {
		t.Fatal(err)
	}
	if err := app.SaveWorkerAttempt(host.runtime.ProjectRoot(), app.NativeAgentRecord{AttemptID: "ATTEMPT-one", RunID: "one", TaskID: "a", Role: "task", Outcome: "completed", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	host.readOldWorkers(t.Context(), host.runtime)
	s := host.v2CardState()
	s.mu.Lock()
	s.oldWorkers.read = true
	s.mu.Unlock()
}

// askMemories makes the host ask about two imported memories.
func askMemories(host *Workspace) {
	s := host.v2CardState()
	s.mu.Lock()
	s.imported.following, s.imported.waiting = true, 2
	s.mu.Unlock()
}

// Review opens the Memory view of the window it was pressed in. The host is not
// answered: the memories still wait.
func TestReviewOfImportedMemoriesOpensInTheAttachedWindow(t *testing.T) {
	pair := attachedWindows(t)
	host := pair.board.workspace
	askMemories(host)
	window, client := pair.open(true)
	waitForCrashReport(t, "the memories card", func() bool {
		_, ok := attachedCard(t, window, client, decisionImportedMemories)
		return ok
	})
	d, ok := window.v2HomeDecisionNow(time.Now())
	if !ok || d.kind != decisionImportedMemories {
		t.Fatalf("the window shows %+v", d)
	}
	before := client.calls.Load()
	window.answerFromYouKey(runeKey('y'), window.decisionRevision(d))
	if !window.memView.Load() || host.memView.Load() {
		t.Fatalf("the Memory view is open in the window: %v, in the host: %v", window.memView.Load(), host.memView.Load())
	}
	if _, waits := host.importedMemoriesNow(); !waits || client.calls.Load() != before {
		t.Fatal("Review was sent to the host as an answer")
	}
	window.closeMemoryView()
	window.answerFromYouKey(runeKey('n'), window.decisionRevision(d))
	if _, waits := host.importedMemoriesNow(); waits || window.memView.Load() {
		t.Fatal("n did not put the memories off in the host")
	}
}

// One window opens the list while the other presses Remove on the card as it was
// before: nothing is removed.
func TestRemoveOfOldRecordsWhileAnotherWindowOpensTheList(t *testing.T) {
	pair := attachedWindows(t)
	host := pair.board.workspace
	askOldRecords(t, host)
	one, first := pair.open(true)
	two, second := pair.open(true)
	var before v2Decision
	waitForCrashReport(t, "the card in both windows", func() bool {
		_, here := attachedCard(t, one, first, decisionOldWorkers)
		d, there := attachedCard(t, two, second, decisionOldWorkers)
		before = d
		return here && there
	})
	record := func() bool {
		all, err := app.WorkerAttempts(host.runtime.ProjectRoot())
		if err != nil {
			t.Fatal(err)
		}
		return len(all) == 1
	}

	d, _ := attachedCard(t, one, first, decisionOldWorkers)
	if _, err := one.decideOldWorkers(one.decisionRevision(d), oldWorkersList); err != nil {
		t.Fatal(err)
	}
	_, err := two.decideOldWorkers(two.decisionRevision(before), oldWorkersRemove)
	if err == nil || !strings.Contains(err.Error(), "The card changed since this window showed it. Nothing was done") {
		t.Fatalf("the old card was answered: %v", err)
	}
	if _, asks := host.oldWorkersNow(); !asks || !record() {
		t.Fatal("the records were removed")
	}
	var now v2Decision
	waitForCrashReport(t, "the list in the other window", func() bool {
		now, _ = attachedCard(t, two, second, decisionOldWorkers)
		return now.listed && len(now.card.Lines) == 1
	})
	if _, err := two.decideOldWorkers(two.decisionRevision(now), oldWorkersRemove); err != nil {
		t.Fatal(err)
	}
	waitForCrashReport(t, "the card to leave both windows", func() bool {
		_, here := attachedCard(t, one, first, decisionOldWorkers)
		_, there := attachedCard(t, two, second, decisionOldWorkers)
		return !here && !there
	})
	if record() {
		t.Fatal("Remove of the card as shown left the record")
	}
}

// A window crashed. The host that goes on asks, and one answer closes the
// question in the host and in every window.
func TestOneAnswerClosesTheCrashCardEverywhere(t *testing.T) {
	_, sender, rec := crashTUIFixture(t)
	pair := attachedWindows(t)
	host := pair.board.workspace
	one, first := pair.open(true)
	two, second := pair.open(true)
	host.crashAskNow()
	rec.ProjectRoot = host.providerRoot()
	data, err := json.Marshal([]bugreport.FailureRecord{rec})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sender.Dir, "failures.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	host.readCrashQuestion(crashAskParts.sender()) // what followCrashQuestion does at its next look
	host.publishHostBoardSoon()
	var d v2Decision
	waitForCrashReport(t, "the question in both windows", func() bool {
		var here, there bool
		d, here = attachedCard(t, one, first, decisionCrash)
		_, there = attachedCard(t, two, second, decisionCrash)
		return here && there
	})
	if d.key != crashCardPrefix+rec.ID {
		t.Fatalf("the card asks about %q", d.key)
	}
	if _, err := one.decideFromYou(t.Context(), d, false, ""); err != nil {
		t.Fatal(err)
	}
	waitForCrashReport(t, "the card to leave", func() bool {
		_, here := attachedCard(t, one, first, decisionCrash)
		_, there := attachedCard(t, two, second, decisionCrash)
		return !here && !there && host.crashAskNow() == "" && sender.Consent() == settingscatalog.CrashReportsNever
	})
	if _, err := two.decideFromYou(t.Context(), d, true, ""); err == nil {
		t.Fatal("the closed question was answered a second time")
	}
	if got := sender.Consent(); got != settingscatalog.CrashReportsNever {
		t.Fatalf("the second answer changed the choice to %s", got)
	}
}

// goneHost is the connection to a host that has died.
type goneHost struct{ *ownerClient }

func (goneHost) SessionOperation(context.Context, control.SessionCommand) (control.SessionReply, error) {
	return control.SessionReply{}, fmt.Errorf("%w: %w: connection refused", model.ErrUnavailable, api.ErrNotSent)
}

// The host is gone while its card is on the screen. The work it showed is not
// shown as running, and a press ends with words and does nothing.
func TestACarriedCardAfterItsHostIsGone(t *testing.T) {
	silence := hostSilence
	hostSilence = 100 * time.Millisecond
	t.Cleanup(func() { hostSilence = silence })
	pair := attachedWindows(t)
	host := pair.board.workspace
	askOldRecords(t, host)
	window, client := pair.open(true)
	var d v2Decision
	waitForCrashReport(t, "the card", func() bool {
		var ok bool
		d, ok = attachedCard(t, window, client, decisionOldWorkers)
		return ok
	})

	window.executionClient = goneHost{ownerClient: client}
	window.attached.mu.Lock()
	window.attached.lost = time.Now().Add(-2 * hostGoneAfter)
	window.attached.mu.Unlock()
	view := host.hostViewNow()
	view.Running, view.Building, view.Merging, view.Stage = true, true, true, "build"
	view.Workers = []boardmodel.Worker{{}}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.store.RecordMarshalProposalMarker(t.Context(), host.projectID, markerHostBoard, string(raw), ""); err != nil {
		t.Fatal(err)
	}
	window.readHostView(t.Context(), client)
	if now := window.attached.now(); now.Running || now.Building || now.Merging || now.Stage != "" || len(now.Workers) != 0 {
		t.Fatalf("the work of a host that is gone is shown as running: %+v", now)
	}

	text, err := window.decideOldWorkers(window.decisionRevision(d), oldWorkersRemove)
	if err == nil || text != "" {
		t.Fatalf("the press said %q, %v", text, err)
	}
	if words := plainCommandError("That", err); words == "" || strings.Contains(words, "context") {
		t.Fatalf("the owner reads %q", words)
	}
	if _, asks := host.oldWorkersNow(); !asks {
		t.Fatal("the records were removed")
	}
}

// A card from the host does not take the owner's keys while the Marshal asks
// something in the chat; it is there again after the answer.
func TestACarriedCardWaitsBehindTheChatQuestion(t *testing.T) {
	pair := attachedWindows(t)
	askOldRecords(t, pair.board.workspace)
	window, client := pair.open(true)
	waitForCrashReport(t, "the card", func() bool {
		_, ok := attachedCard(t, window, client, decisionOldWorkers)
		return ok
	})
	if d, ok := window.v2HomeDecisionNow(time.Now()); !ok || d.kind != decisionOldWorkers {
		t.Fatalf("the window shows %+v, %v", d, ok)
	}
	window.chat.mu.Lock()
	window.chat.tr = newFakeChatTransport()
	window.chat.mu.Unlock()
	window.marshalSaid.Store(&marshalSaid{text: "Which database do you want?", at: time.Now()})
	if !window.nativeChatAsked() {
		t.Fatal("the chat does not ask")
	}
	if d, ok := window.v2HomeDecisionNow(time.Now()); ok {
		t.Fatalf("the card takes the keys of the chat question: %+v", d)
	}
	if got := selectFromYou(window.flowInputs(), nil); got.rank != fromYouQuestion {
		t.Fatalf("From you says %q", got.line)
	}
	window.marshalSaid.Store(&marshalSaid{text: "Which database do you want?", at: time.Now(), answered: true})
	if d, ok := window.v2HomeDecisionNow(time.Now()); !ok || d.kind != decisionOldWorkers {
		t.Fatalf("after the answer the window shows %+v, %v", d, ok)
	}
}

// The run is paused: its card comes first, and the host's card after it.
func TestACarriedCardWaitsBehindAPause(t *testing.T) {
	pair := attachedWindows(t)
	askOldRecords(t, pair.board.workspace)
	window, client := pair.open(true)
	waitForCrashReport(t, "the card", func() bool {
		_, ok := attachedCard(t, window, client, decisionOldWorkers)
		return ok
	})
	run := marshal.Run{State: marshal.AwaitingUser, PlanID: "PLAN-1", Settings: marshal.DefaultSettings(),
		Pause: &marshal.Pause{Reason: "operator requested stop", Code: marshal.CodeOperatorIntervention, Action: marshal.PauseResume},
		Tasks: []marshal.Task{{PlanTaskID: "T01", Title: "store", State: marshal.Queued}}}
	window.setMarshalPanel(newMarshalPanel("R-9", "claude", run, "paused"))
	if _, paused := window.v2PauseNow(time.Now()); !paused {
		t.Fatal("the run is not paused")
	}
	if d, ok := window.v2HomeDecisionNow(time.Now()); ok {
		t.Fatalf("the card takes the keys of the pause: %+v", d)
	}
	run.State, run.Pause = marshal.Closed, nil
	window.setMarshalPanel(newMarshalPanel("R-9", "claude", run, ""))
	if d, ok := window.v2HomeDecisionNow(time.Now()); !ok || d.kind != decisionOldWorkers {
		t.Fatalf("after the pause the window shows %+v, %v", d, ok)
	}
}

// The host refuses to go on with a task that the owner has taken over, and the
// attached window says it in the same words.
func TestAttachedWindowSaysThatTheTaskIsTakenOver(t *testing.T) {
	pair := attachedWindows(t)
	host := pair.board.workspace
	hostedFake(t, host)
	if err := launchHostedFake(t, host); err != nil { // a host has conversations once its chat is open
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Dispatching, Tasks: []marshal.Task{{PlanTaskID: "order-1", State: marshal.Queued}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	if _, err := host.store.SetMarshalRun(t.Context(), host.projectID, "one", run, 0); err != nil {
		t.Fatal(err)
	}
	start := app.HostSessionStart{ID: "own", Provider: "claude", Again: true,
		Driver: sessiontest.TransportDriver("claude", func(string) (chattransport.Transport, error) { return newFakeChatTransport(), nil })}
	start.Work.RunID, start.Work.TaskID = "one", "order-1"
	if _, err := pair.host.Sessions().Open(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	host.cmd.stoppedManual = append(host.cmd.stoppedManual, marshal.ManualAttempt{RunID: "one", TaskID: "order-1", Stage: "build"})
	window, _ := pair.open(true)
	_, err := window.cmd.Handle(t.Context(), "/continue")
	const want = "You have taken over order-1: finish or close your conversation with Claude first. /claude shows it, and /end in it closes it."
	if err == nil || plainCommandError("/continue", err) != want {
		t.Fatalf("the window says %v", err)
	}
}
