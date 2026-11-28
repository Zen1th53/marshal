package tui

import (
	"context"
	"github.com/Zen1th53/marshal/internal/app/control"
)

func (w *Workspace) presentHostContinuations(ctx context.Context, state control.MarshalExecutionState) {
	for _, id := range state.Continuations {
		if !w.pendingProcess05Approval(ctx, state.Run, id) {
			continue
		}
		if err := w.queueMarshalRunProposal(marshalProposal{action: "approve-task", id: id, who: "MARSHAL runtime"}); err != nil {
			w.RecordActivity("Process 05 approval question refused: " + err.Error())
		}
	}
}
