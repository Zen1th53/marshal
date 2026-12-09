package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

func runPanel(id string, state marshal.RunState) *MarshalPanel {
	return &MarshalPanel{RunID: id, State: state, run: marshal.Run{State: state}}
}

// After a run closes and a new goal's run takes over, the cards of the
// finished run and of the goal that led to the new run are retired, so o,
// From you and the Web Home show the new run's decision first. A question
// raised after the new run took over is its own and stays.
func TestNewRunRetiresTheFinishedRunsCards(t *testing.T) {
	w := NewWorkspace(nil, "p", "s")
	t.Cleanup(w.Close)
	w.next.card = &nextCard{RunID: "RUN-old", Done: 3, Total: 3, At: time.Now()}
	w.ask.card = &askCard{Question: "All 8 requirement lines are filled. Confirm the card?", At: time.Now()}
	w.req.card = &reqCard{At: time.Now()}
	if got := len(w.v2OwnerCards()); got != 3 {
		t.Fatalf("fixture cards = %d", got)
	}

	w.retireSupersededCards(runPanel("RUN-old", marshal.Closed), runPanel("RUN-new", marshal.Drafting))
	if w.currentNext() != nil || w.currentAsk() != nil || w.currentReq() != nil {
		t.Fatalf("stale cards stayed: next=%v ask=%v req=%v", w.currentNext(), w.currentAsk(), w.currentReq())
	}
	if cards := w.v2OwnerCards(); len(cards) != 0 {
		t.Fatalf("o would open a stale card: %+v", cards[0].card.Title)
	}

	// The new run's own question, asked after it took over, stays through
	// its later publishes.
	w.ask.card = &askCard{Question: "Which sign rule?", At: time.Now()}
	w.retireSupersededCards(runPanel("RUN-new", marshal.Drafting), runPanel("RUN-new", marshal.Dispatching))
	if w.currentAsk() == nil {
		t.Fatal("a NEW ask of the running run was cleared")
	}
}

// A republish of the closed run, or of the same run, retires nothing: the
// "what next?" card of the run just closed is the live decision.
func TestClosedRunKeepsItsWhatNextCard(t *testing.T) {
	w := NewWorkspace(nil, "p", "s")
	t.Cleanup(w.Close)
	w.next.card = &nextCard{RunID: "RUN-old", At: time.Now()}
	w.ask.card = &askCard{Question: "open", At: time.Now()}
	w.retireSupersededCards(runPanel("RUN-old", marshal.Verifying), runPanel("RUN-old", marshal.Closed))
	w.retireSupersededCards(runPanel("RUN-old", marshal.Closed), runPanel("RUN-old", marshal.Closed))
	if w.currentNext() == nil || w.currentAsk() == nil {
		t.Fatal("the closed run's own cards were retired")
	}
	// An amendment that supersedes a running run keeps a live question:
	// only a run that took over from a finished one retires the goal's.
	w.retireSupersededCards(runPanel("RUN-a", marshal.Dispatching), runPanel("RUN-b", marshal.Drafting))
	if w.currentAsk() == nil {
		t.Fatal("a live question was retired when a running run was superseded")
	}
	if w.currentNext() != nil {
		t.Fatal("another run's what-next card stayed while a run is in progress")
	}
}

// A new goal given after the run closed retires that run's "what next?":
// the card asked for exactly that goal.
func TestNewGoalRetiresWhatNext(t *testing.T) {
	w := NewWorkspace(nil, "p", "s")
	t.Cleanup(w.Close)
	shown := time.Now()
	w.next.card = &nextCard{RunID: "RUN-old", At: shown}
	old := model.GoalContract{ID: "GOAL-old", OriginalRequest: "old goal", CreatedAt: shown.Add(-time.Hour)}
	if w.retireNextForGoal(old) || w.currentNext() == nil {
		t.Fatal("the goal the run delivered retired its own what-next card")
	}
	goal := model.GoalContract{ID: "GOAL-new", OriginalRequest: "add modulo", CreatedAt: shown.Add(time.Minute)}
	if !w.retireNextForGoal(goal) || w.currentNext() != nil {
		t.Fatal("a new goal left the finished run's what-next card on the Board")
	}
	in := flowIn{}
	in.v.next = w.currentNext()
	if line, _ := fromYou(in); strings.Contains(line, "the run is done") {
		t.Fatalf("From you still names the finished run: %q", line)
	}
}

// The Web offers Pause and Stop only for a run that is running; a run that
// waits for its plan approval or for the owner has nothing to pause.
func TestWebPauseStopOnlyForARunningRun(t *testing.T) {
	for _, state := range []marshal.RunState{marshal.Approved, marshal.AwaitingUser, marshal.Dispatching} {
		t.Run(string(state), func(t *testing.T) {
			w, _ := receiptTestWorkspace(t, "browser-run-"+string(state))
			run := marshal.Run{State: state, Tasks: []marshal.Task{{PlanTaskID: "one", Worker: "codex", State: marshal.Queued}}}
			if state == marshal.AwaitingUser {
				run.Pause = &marshal.Pause{Reason: "your question", Action: marshal.PauseResume}
			}
			seedMarshalRunForReceiptTest(t, w, "work", run)
			_, pause := runCapability(w, "run/pause")
			_, stop := runCapability(w, "run/stop")
			if running := state == marshal.Dispatching; pause != running || stop != running {
				t.Fatalf("pause %t stop %t for a %s run", pause, stop, state)
			}
		})
	}
}

// While the architecture waits for the Accept, From you names the real next
// step: the plan approval when it waits first, and that building goes on
// while only delivery waits for the Accept.
func TestArchitectureFromYouSaysTheRealNextStep(t *testing.T) {
	in := flowIn{archPending: true}
	if line, _ := fromYou(in); line != archAcceptFromYou {
		t.Fatalf("plain wait: %q", line)
	}
	// Auto approves its own plan: an Accept drafted before the plan is
	// approved is valid (the owner may accept early), and the line never
	// claims the owner must approve a plan.
	auto := in
	auto.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(permission.Request{Kind: "marshal-command", Object: "/marshal approve"})}
	if line, _ := fromYou(auto); line != archAcceptFromYou || strings.Contains(strings.ToLower(line), "plan") {
		t.Fatalf("Auto before its plan: %q", line)
	}
	// Manual: the plan approval is the owner's and comes first.
	plan := auto
	plan.manual = true
	if line, _ := fromYou(plan); line != archAfterPlan {
		t.Fatalf("plan waits first: %q", line)
	}
	// Auto with an approval at reduced review: the owner chooses it first.
	reduced := in
	reduced.v.board.Inbox = []boardmodel.InboxItem{boardmodel.NewInboxItem(permission.Request{Kind: "marshal-command", Object: "/marshal approve", OwnerConfirmation: true})}
	want := archAcceptFromYou
	if reduced.v.board.Inbox[0].PlanReviewChoice() {
		want = archAfterPlan
	}
	if line, _ := fromYou(reduced); line != want {
		t.Fatalf("Auto with a reduced-review approval: %q, want %q", line, want)
	}
	building := in
	building.hasRun = true
	building.run = marshal.Run{State: marshal.Dispatching, Settings: marshal.DefaultSettings()}
	building.run.Settings.WorkMode = marshal.WorkModeAuto
	building.v.board.Tasks = []boardmodel.TaskRow{{State: boardmodel.TaskWorking}}
	if line, _ := fromYou(building); line != archWhileBuilding {
		t.Fatalf("building while the Accept waits: %q", line)
	}
	// The first goal's revision is named there too, like every later one.
	building.archRev = 1
	if line, _ := fromYou(building); line != "Accept the architecture (rev 1) · building continues; delivery waits for your Accept" {
		t.Fatalf("building while rev 1 waits: %q", line)
	}
}
