package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// What became of an owner's command. A refusal is a result, not an error, so
// that the terminal shows the same sentence as the host's own Board.
const (
	OwnerCommandDone    = "done"
	OwnerCommandRefused = "refused"
	// OwnerCommandLost is a command from before this host started. Whether the
	// host before it carried it out is not known, so it is not run.
	OwnerCommandLost = "lost"
)

// HostOwnerCommands carries out a command that the owner gave in a terminal
// without the work: the Board of the host runs it as its own. request names this
// one press. ctx ends only with the host.
type HostOwnerCommands func(ctx context.Context, request string, op control.OwnerCommand) (control.OwnerCommandResult, error)

// BindOwnerCommands installs the Board that this host serves.
func (h *ExecutionHost) BindOwnerCommands(run HostOwnerCommands) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.ownerCommands != nil || run == nil {
		return model.ErrUnavailable
	}
	h.ownerCommands = run
	return nil
}

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.OwnerCommand) (control.SessionReply, error) {
		// The terminal's word is not enough: the credential that the host gave
		// the owner is, and only while this process has the project.
		if _, err := h.runtime.requireLocalLifecycleOwner(ctx); err != nil {
			return control.SessionReply{}, err
		}
		h.mu.Lock()
		run := h.ownerCommands
		h.mu.Unlock()
		if run == nil {
			return control.SessionReply{}, fmt.Errorf("%w: this Marshal host takes no commands from other terminals", model.ErrUnavailable)
		}
		result, err := run(ctx, c.RequestID, op)
		if err != nil {
			return control.SessionReply{}, err
		}
		result.Text = control.Text(strings.TrimSpace(string(result.Text)))
		return control.SessionReply{Command: &result}, nil
	})
}
