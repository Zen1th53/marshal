package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// manualTree is the commit of the hand-in a Manual step is about, "" when the
// task has none.
func (in flowIn) manualTree(t *manualTurn) string {
	for _, task := range in.run.Tasks {
		if task.PlanTaskID == t.task {
			return task.ResultCommit
		}
	}
	return ""
}

// loadManualEvidence reads the files of the hand-in a painted Manual step
// names. A hand-in replaced since then has another tree and is not shown.
func (w *Workspace) loadManualEvidence(ctx context.Context, id console.AttentionID) attentionEvidence {
	service, runID, run := w.webDetailRun(ctx)
	if service == nil {
		return attentionEvidence{}
	}
	for _, task := range run.Tasks {
		if task.ResultCommit != id.Tree {
			continue
		}
		if h, _, ok := latestAttempt(ctx, service, runID, task); ok && h.ResultCommit == id.Tree {
			return w.attentionFiles(id.Revision, h)
		}
	}
	return attentionEvidence{}
}
