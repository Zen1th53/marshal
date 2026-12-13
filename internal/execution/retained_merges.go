package execution

import (
	"context"
	"encoding/hex"
	"fmt"

	"github.com/Zen1th53/marshal/internal/hostgit"
)

// RetainedPlanWork is supplied by Marshal from its checked integration branch.
type RetainedPlanWork struct {
	BaseCommit string
	Merges     map[string]string
}

func fullMergeResult(commit string) bool {
	if len(commit) != 40 && len(commit) != 64 {
		return false
	}
	_, err := hex.DecodeString(commit)
	return err == nil
}

func (e *Engine) verifyRetainedDependencies(ctx context.Context, run ExecutionRun, task TaskExecution, base string) error {
	if len(run.RetainedMerges) == 0 {
		return nil
	}
	if !fullMergeResult(base) {
		return ErrRunInvalid
	}
	seen := make(map[string]bool)
	todo := append([]string(nil), task.Dependencies...)
	for len(todo) != 0 {
		id := todo[0]
		todo = todo[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		if commit := run.RetainedMerges[id]; commit != "" {
			cmd, err := hostgit.Command(ctx, e.cfg.ProjectRoot, "merge-base", "--is-ancestor", commit, base)
			if err != nil || cmd.Run() != nil {
				return fmt.Errorf("%w: retained merge of %s is missing from the task base", ErrRunBlocked, id)
			}
			continue
		}
		todo = append(todo, run.Tasks[id].Dependencies...)
	}
	return nil
}
