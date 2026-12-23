package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// recoveredRunActivity is the Activity line of a run taken on again after an
// unexpected stop.
const recoveredRunActivity = "Continuing the run after an unexpected stop."

// continueRecovered is continueRecoveredRun. A run is taken on, and the
// Activity says so, once per process, whichever startup path reaches it
// first: the chat's start (marshalChat) or the launch itself
// (continueStoredRunAtStart). A run something in this process already
// resumed before that still continues after an unexpected stop, and the
// line says so too: before, that case was silent.
func (w *Workspace) continueRecovered(ctx context.Context, runID string, run marshal.Run) bool {
	// An attached window does not run the work: the owner continues the run in
	// the background Marshal, where the Board offers it.
	if w.attachedWindow() || !recoveredRunContinues(run) {
		return false
	}
	if _, done := w.recovered.LoadOrStore(runID, true); done {
		return w.marshalDriving(runID)
	}
	if w.marshalDriving(runID) {
		w.RecordActivity(recoveredRunActivity)
		return true
	}
	if _, err := w.marshalResume(withAutomaticProposalContext(ctx)); err != nil {
		w.RecordActivity("The run stopped unexpectedly and could not continue by itself: " + err.Error())
		return false
	}
	w.RecordActivity(recoveredRunActivity)
	return true
}

// continueStoredRunAtStart takes on the project's latest run at launch when
// it was executing when Marshal stopped, whether or not the Marshal chat
// starts: a chat that cannot start, or a launch without a screen, used to leave
// the run standing without a word.
func (w *Workspace) continueStoredRunAtStart(ctx context.Context) {
	if w.runtime == nil || w.runtime.Store() == nil || ctx.Err() != nil {
		return
	}
	id, run, err := w.latestAdmittedMarshalRun(ctx)
	if err != nil {
		return
	}
	w.continueRecovered(ctx, id, run)
}
