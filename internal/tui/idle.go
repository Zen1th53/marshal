package tui

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/store"
)

// Each follower has its own cursor. Read the stamp before collecting so a
// commit racing a collection is always visible on the next beat. Reconcile
// periodically too, for connection replacement and inputs outside SQLite.
type boardChanges struct {
	source *store.Store
	stamp  [2]int64
	at     time.Time
}

func (c *boardChanges) changed(ctx context.Context, st *store.Store) bool {
	if st == nil {
		return true
	}
	stamp, err := st.ChangeStamp(ctx)
	if err != nil {
		return true
	}
	if st == c.source && stamp == c.stamp && time.Since(c.at) < time.Minute {
		return false
	}
	c.source, c.stamp, c.at = st, stamp, time.Now()
	return true
}

// Even without a database write, a live lane can go quiet and a run
// expecting a worker can stall. Keep those time-based checks moving.
func (w *Workspace) boardNeedsProgress() bool {
	p := w.marshalPanel()
	return p != nil && !p.Stopped && boardDriving(p, p.State) && !p.run.StandaloneManual()
}
