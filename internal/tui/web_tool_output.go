package tui

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// toolOutput is the end of what the call of one journal record printed: record
// is the ID of a tool row, vm.ThreadBlock.ID. With record 0 it is the diff of
// the newest turn. model.ErrNotFound means that there is none.
func (w *Workspace) toolOutput(ctx context.Context, conversation string, record uint64) (control.CallOutput, error) {
	reply, err := w.conversationOperation(ctx, conversation, "", control.ReadOutput{Record: record})
	switch {
	case err != nil:
		return control.CallOutput{}, err
	case reply.Output == nil:
		return control.CallOutput{}, fmt.Errorf("%w: the host gave no output", model.ErrUnavailable)
	}
	return *reply.Output, nil
}
