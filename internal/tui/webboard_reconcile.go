package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// reconcileWebRequests only observes journals, including after authority expires.
func (w *Workspace) reconcileWebRequests(ctx context.Context) {
	w.reconcileWebWork(ctx)
	w.mu.RLock()
	st, runtime, project := w.store, w.runtime, w.settingsProjectLocked()
	w.mu.RUnlock()
	if st == nil || runtime == nil {
		return
	}
	intents, err := st.UnfinishedWebRequests(ctx, project)
	if err != nil {
		return
	}
	// A memory command that committed while the Board lost its Web
	// receipt is finished as applied, so the page stops blocking new
	// changes. One that did not commit is left alone: it may still be
	// running, and it is never replayed here.
	for _, i := range intents {
		if !webboard.IsMemoryOp(i.Op) {
			continue
		}
		if committed, err := runtime.OwnerMemoryRequestCommitted(ctx, i.RequestID); err == nil && committed {
			_ = st.FinishWebRequest(ctx, i, store.WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Revision: i.Revision, Effects: []string{"memory"}, Result: "Applied; reload the memory list to see the result."})
		}
	}
}
