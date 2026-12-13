package marshal

import "time"

// ReviewWait is the last blocked review request for a retained hand-in.
type ReviewWait struct {
	Commit   string
	Attempt  int
	Provider string
	Reason   string
	ResetAt  time.Time
}

func (w ReviewWait) Description() string {
	return "review waits (" + w.Provider + "): " + w.Detail()
}

func (w ReviewWait) Detail() string {
	line := w.Reason
	if !w.ResetAt.IsZero() {
		line += " · reset " + w.ResetAt.Local().Format("Jan 2 15:04 MST")
	}
	return line
}

// PendingReviewWait keeps a notice bound to the hand-in it described.
func (t Task) PendingReviewWait(attempt int) *ReviewWait {
	w := t.ReviewWait
	if w == nil || t.State != HandedIn || t.ResultCommit == "" || w.Commit != t.ResultCommit || w.Attempt != attempt {
		return nil
	}
	return w
}
