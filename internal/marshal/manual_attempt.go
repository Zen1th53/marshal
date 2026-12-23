package marshal

import (
	"strings"
	"time"
)

const ManualReviewQueued = "queued for a review slot"

type ManualAttempt struct {
	RequestID string    `json:"requestId"`
	RunID     string    `json:"runId"`
	TaskID    string    `json:"taskId"`
	Stage     string    `json:"stage"`
	Phase     string    `json:"phase"`
	Started   time.Time `json:"started"`
	Deadline  time.Time `json:"deadline"`
	Finished  time.Time `json:"finished"`
	Outcome   string    `json:"outcome,omitempty"`
}

// ManualInterrupted is the outcome of an attempt whose Marshal ended first.
const ManualInterrupted = "interrupted"

// ManualStopped is the outcome of an attempt that the owner stopped.
const ManualStopped = "stopped by owner"

const finishedWorkerNote = " · its worker had finished: "

// ManualFailed and ManualTimedOut are the outcomes of an attempt that ended by
// itself without a result.
const (
	ManualFailed   = "failed"
	ManualTimedOut = "timed out"
)

// ManualStarting is the phase of a build whose worker has not started.
const ManualStarting = "starting worker"

const keptCheckoutNote = "interrupted work kept at "

// KeepCheckout adds the checkout kept for the owner to the attempt's phase.
// It reports whether the phase changed.
func (a *ManualAttempt) KeepCheckout(path string) bool {
	if path == "" || strings.Contains(a.Phase, keptCheckoutNote+path) {
		return false
	}
	a.Phase += " · " + keptCheckoutNote + path
	return true
}

// KeptCheckout is the path KeepCheckout added last, "" for none.
func (a ManualAttempt) KeptCheckout() string {
	i := strings.LastIndex(a.Phase, keptCheckoutNote)
	if i < 0 {
		return ""
	}
	return a.Phase[i+len(keptCheckoutNote):]
}

// KeepReply adds to the attempt's phase that its worker had finished, with its
// last reply. It goes before the kept checkout.
func (a *ManualAttempt) KeepReply(reply string) bool {
	if _, finished := a.KeptReply(); finished {
		return false
	}
	reply = strings.ReplaceAll(strings.Join(strings.Fields(reply), " "), keptCheckoutNote, "")
	a.Phase += finishedWorkerNote + reply
	return true
}

// KeptReply is the reply KeepReply added; finished says whether it did.
func (a ManualAttempt) KeptReply() (reply string, finished bool) {
	_, reply, finished = strings.Cut(a.Phase, finishedWorkerNote)
	if i := strings.LastIndex(reply, " · "+keptCheckoutNote); i >= 0 {
		reply = reply[:i]
	}
	return reply, finished
}

// InterruptedBuild is task's newest build when Marshal ended before it did, or
// when the owner stopped it, read from the saved attempts, newest first. It is nil once a newer build was
// ordered or the task moved on.
func InterruptedBuild(task Task, attempts []ManualAttempt) *ManualAttempt {
	if task.ResultCommit != "" || task.State != Queued && task.State != Dispatched {
		return nil
	}
	for i, a := range attempts {
		if a.Stage != "build" || a.TaskID != task.PlanTaskID {
			continue
		}
		if a.Finished.IsZero() || a.Outcome != ManualInterrupted && a.Outcome != ManualStopped {
			return nil
		}
		return &attempts[i]
	}
	return nil
}
