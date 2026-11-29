//go:build !governed

package app

import "github.com/Zen1th53/marshal/internal/marshal"

// Execution observations schedule approval questions; a client presents them
// through its authenticated decision UI. No decision is synthesized here.
func executionContinuations(run marshal.Run) []string {
	if run.State != marshal.AwaitingUser && !run.Process05Parallel {
		return nil
	}
	var ids []string
	for _, task := range run.Tasks {
		if task.State == marshal.Queued && task.Process05WaitApprovalID != "" {
			ids = append(ids, task.Process05WaitApprovalID)
		}
	}
	return ids
}
