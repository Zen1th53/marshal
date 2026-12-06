//go:build !governed

package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func (s *MarshalService) taskArchitecture(ctx context.Context, t marshal.Task) (string, bool) {
	text, required, err := s.taskArchitectureSlice(ctx, t)
	if err != nil {
		return "ARCHITECTURE FOR THIS TASK: refused: " + err.Error() + "\n", true
	}
	return text, required
}

// taskArchitectureSlice is the task's architecture slice, or
// archconform.ErrTaskScopeTooBroad when the rules the task is held to do not
// fit whole.
func (s *MarshalService) taskArchitectureSlice(ctx context.Context, t marshal.Task) (string, bool, error) {
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		return "ARCHITECTURE FOR THIS TASK: no accepted contract available.\n", false, nil
	}
	accepted, err := s.runtime.store.ReadAcceptedProjectContract(ctx, s.runtime.ProjectContractBinding())
	if err != nil {
		return "ARCHITECTURE FOR THIS TASK: no accepted contract available.\n", false, nil
	}
	text, err := archconform.TaskSlice(accepted.Contract, taskArchitectureParts(archconform.NewMap(accepted.Contract), t))
	return text, true, err
}
