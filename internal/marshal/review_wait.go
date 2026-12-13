package marshal

import "time"

// ReviewWait records why a requested review could not finish.
type ReviewWait struct {
	Commit     string
	Attempt    int
	Provider   string
	Reason     string
	ResetAt    time.Time
	Superseded bool `json:",omitempty"`
}

func (w ReviewWait) Description() string {
	if w.Superseded || w.Provider == "" {
		return "review stopped: " + w.Detail()
	}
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
	w := t.RequestedReviewWait(attempt)
	if w == nil || w.Superseded || t.State != HandedIn || t.ResultCommit == "" {
		return nil
	}
	return w
}

// RequestedReviewWait includes stopped requests whose original hand-in was replaced.
func (t Task) RequestedReviewWait(attempt int) *ReviewWait {
	w := t.ReviewWait
	if w != nil && (w.Superseded || w.Commit == t.ResultCommit && w.Attempt == attempt) {
		return w
	}
	return nil
}
