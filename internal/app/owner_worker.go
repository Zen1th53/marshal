package app

import (
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// OwnerWorkerError is a build refused because the provider the owner gave
// the task with a reassignment cannot run it now. MARSHAL never replaces
// that choice on its own: the task keeps its worker, and the refusal says
// why the provider cannot run and which providers can.
type OwnerWorkerError struct {
	Task     string
	Provider string
	// Reason completes "<provider> ...": "is not installed", "is not signed
	// in", "has no limit left for <model>".
	Reason string
	// Choices are the providers that can run the task now, best first.
	Choices []string
}

// Error starts with "task <id>", so the Manual stage shows it as written.
func (e *OwnerWorkerError) Error() string {
	reason, next := e.StopReason()
	return fmt.Sprintf("task %s was not started: %s %s", e.Task, reason, next)
}

// StopReason implements the Board's stop reason.
func (e *OwnerWorkerError) StopReason() (string, string) {
	provider := providerHealthKey(e.Provider)
	reason := fmt.Sprintf("You gave task %s to %s, and %s %s. MARSHAL did not move it.", e.Task, provider, provider, strings.TrimSuffix(e.Reason, "."))
	if len(e.Choices) == 0 {
		return reason, "No other provider can run it now. Fix that, then build again."
	}
	next := fmt.Sprintf("Fix that and build again, or choose another: /marshal reassign %s %s", e.Task, e.Choices[0])
	if len(e.Choices) > 1 {
		next += " (also usable: " + strings.Join(e.Choices[1:], ", ") + ")"
	}
	return reason, next + "."
}

// ownerChoseWorker reports a task whose current worker is the provider the
// owner gave it with a reassignment.
func ownerChoseWorker(t marshal.Task) bool {
	return t.OwnerWorker != "" && marshalHarnessName(t.OwnerWorker) == marshalHarnessName(t.Worker)
}

// unassignableDraftWorkers refuses a task list that still has a task on a
// provider that is spent or that the owner turned off: no other provider
// could take it. why says what is wrong with a provider.
func unassignableDraftWorkers(draft MarshalDraft, out func(string) bool, why func(string) string) error {
	for _, task := range draft.Tasks {
		provider := reassignProviderName(task.Worker)
		if provider == "" || !out(provider) {
			continue
		}
		return fmt.Errorf("task %s cannot be given to %s: %s, and no other installed provider is turned on with limit left. Wait for a limit to reset or turn a provider on in Settings, then save the tasks again", task.PlanTaskID, provider, why(provider))
	}
	return nil
}
