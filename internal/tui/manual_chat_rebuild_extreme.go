//go:build !governed

package tui

import "context"

// manualBuiltAlready says, for a chat "build <task>" on a task whose hand-in
// exists and was not reviewed, that it is already built (and what can be done
// next) instead of building it again.
func (w *Workspace) manualBuiltAlready(ctx context.Context, taskID string) (string, bool) {
	_, service, runID, _, err := w.marshalActive(ctx)
	if err != nil || service == nil {
		return "", false
	}
	if owner, ok := w.manualTaskRun(ctx, runID, taskID); ok {
		runID = owner
	}
	if runID == "" {
		return "", false
	}
	return service.ManualBuiltUnreviewed(ctx, runID, taskID)
}
