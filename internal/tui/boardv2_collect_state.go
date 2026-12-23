package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// The run record keeps its last transition. These steps make what the Board
// shows agree with what is true now.

// settleRunState stops a finished merge from being shown as one in progress:
// the record says "merging" from the moment a merge ends with tasks left
// until its next transition. A pause keeps that word as the state to resume.
func (w *Workspace) settleRunState(in *flowIn) {
	if !in.hasRun {
		return
	}
	if in.run.State == marshal.Merging && !w.mergeRunning(in.panel, in.run, in.now) {
		in.run.State, in.v.board.Run.State = marshal.Dispatching, marshal.Dispatching
	}
	if p := in.run.Pause; p != nil && p.ResumeState == marshal.Merging && in.run.Operation == nil && !allReviewed(in.run.Tasks) {
		pause := *p // the panel shares the original
		pause.ResumeState = marshal.Dispatching
		in.run.Pause = &pause
	}
}

// allReviewed reports that only merges are left.
func allReviewed(tasks []marshal.Task) bool {
	for _, t := range tasks {
		if t.State != marshal.Accepted && t.State != marshal.Merged && t.State != marshal.Cancelled {
			return false
		}
	}
	return true
}

// mergeRunning reports whether a merge of the run on p runs now.
func (w *Workspace) mergeRunning(p *MarshalPanel, run marshal.Run, now time.Time) bool {
	if op := run.Operation; op != nil && op.Kind == "merge" {
		return true
	}
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		// Auto merges an accepted task without waiting for anyone.
		for _, t := range run.Tasks {
			if t.State == marshal.Accepted {
				return true
			}
		}
		return false
	}
	if p == nil {
		return false
	}
	if w.manualMergeRunning(p.RunID) {
		return true
	}
	// A detached host's merge is known by its open attempt only.
	attempts, _ := w.displayAttempts(p.RunID)
	for _, a := range attempts {
		if a.Stage == "merge" && w.manualAttemptRunning(a, now) {
			return true
		}
	}
	return false
}

// settleStages takes back a tick from every stage that is not finished: a
// build or a review that some task has not been through, an architecture
// that is not accepted, a delivery that did not happen.
func settleStages(in flowIn, stages []vm.Stage) {
	if !in.hasRun || len(stages) != len(stageNames) {
		return
	}
	undelivered := runUndelivered(in)
	open := runState(in.run, in.v.board) != marshal.Closed
	var total, built, accepted, merged int
	for _, t := range in.v.board.Tasks {
		if t.State == boardmodel.TaskCancelled {
			continue
		}
		total++
		switch t.State {
		case boardmodel.TaskMerged:
			merged++
			accepted++
			built++
		case boardmodel.TaskAccepted:
			accepted++
			built++
		case boardmodel.TaskReview:
			built++
		}
	}
	partly := func(s *vm.Stage, n int) {
		if s.State != "done" || total > 0 && n == total {
			return
		}
		switch {
		case open && total > 0:
			s.State = "current"
		case undelivered:
			s.State, s.Note = "todo", fmt.Sprintf("%d/%d", n, total)
		}
	}
	partly(&stages[stageBuild], built)
	partly(&stages[stageRev], accepted)

	if s := &stages[stageArch]; s.State == "done" {
		switch {
		case open && (in.archPending || in.archReviewFailed != "" || in.archAnswering):
			s.State, s.Note = "current", "waits for your Accept"
			switch {
			case in.archAnswering:
				s.Note = "the Marshal is answering your request"
			case !in.archPending:
				s.Note = "review not open"
			}
			if in.archRev > 0 {
				s.Note = fmt.Sprintf("rev %d %s", in.archRev, s.Note)
			}
		case undelivered && !in.archAccepted && (in.archRev > 0 || !in.manual):
			s.State, s.Note = "todo", ""
			if in.archRev > 0 {
				s.Note = "not accepted"
			}
		}
	}
	if s := &stages[stageMerge]; undelivered && s.State == "done" {
		s.State = "todo"
		if merged > 0 {
			s.Note = fmt.Sprintf("%d/%d merged, not delivered", merged, total)
		}
	}
}

// runUndelivered reports a run the owner closed without delivering, also
// when it merged nothing and so has no branch to name.
func runUndelivered(in flowIn) bool {
	return in.hasRun && in.run.State == marshal.Closed && ownerClosedUndelivered(in.run) && !cancelledTaskRun(in.run)
}

// autoDeliveryChecked needs the close's own record that the final check
// passed. The run carries the commit; a run closed by an older version has
// only the event. A delivery without either is not known to be checked.
func autoDeliveryChecked(in flowIn) bool {
	run := in.run
	if !in.hasRun || run.State != marshal.Closed || run.Settings.EffectiveWorkMode() != marshal.WorkModeAuto ||
		run.DeliveryKind != "" || run.FinalCheckSkipped || run.OwnerDeliveryException != "" || run.DeliveredOverCheck != nil {
		return false
	}
	if run.FinalCheckCommit != "" {
		return true
	}
	evs := in.v.board.Events
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type == events.EventTypeMarshalRunClosed {
			return evs[i].Data["final_check"] == "passed"
		}
	}
	return false
}

// runGoalText is the goal the run itself is bound to, so a newer goal never
// stands over an older run.
func runGoalText(in flowIn) string {
	if !in.hasRun {
		return ""
	}
	return goalSummaryText(model.GoalContract{OriginalRequest: strings.TrimSpace(in.run.GoalBinding)})
}

// settleReply drops a planning reply once Auto moved on: after the run
// started, or once the requirements it asked about were confirmed.
func (w *Workspace) settleReply(b *vm.Board, in flowIn) {
	if b.MarshalSays.Text == "" || b.NowLine.ChatAsked || in.manual || in.lastRun ||
		in.hasRun && in.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return
	}
	if started := in.v.board.Run.Started; in.hasRun && !started.IsZero() {
		if b.MarshalSays.At.Before(started) {
			b.MarshalSays = vm.MarshalSays{}
		}
		return
	}
	w.req.mu.Lock()
	confirmed := w.req.confirmed != nil && w.req.card == nil
	w.req.mu.Unlock()
	if confirmed && b.MarshalSays.Answered && (in.hasRun || in.planning || in.goalGiven) {
		b.MarshalSays = vm.MarshalSays{}
	}
}
