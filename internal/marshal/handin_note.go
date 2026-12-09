package marshal

import (
	"encoding/json"
	"strings"
)

// HandInNote says what a hand-in lacks that "handed in" alone would hide:
// commands the worker's CLI refused, a hand-in with no changes, and (in the
// default edition, where workers run checks themselves) required checks
// the worker never ran. Empty when there is nothing to say.
func HandInNote(task Task, h HandIn) string {
	var notes []string
	for _, d := range h.PermissionDenials {
		notes = append(notes, "worker could not run: "+strings.TrimPrefix(d, "Bash: ")+" (permission)")
	}
	if strings.TrimSpace(h.Diff) == "" && len(h.FilesTouched) == 0 {
		notes = append(notes, "no changes handed in")
	}
	if ManualSafeguardsOptional {
		var missing []string
		for _, c := range task.Checks {
			if cmd := strings.TrimSpace(c.Command); cmd != "" && !workerRan(h.WorkerReported, cmd) {
				missing = append(missing, cmd)
			}
		}
		if len(missing) > 0 {
			notes = append(notes, "the worker did not run its check: "+strings.Join(missing, "; "))
		}
	}
	return strings.Join(notes, "; ")
}

// workerRan reports whether the worker's own reported actions include the
// command, as typed or as it appears JSON-encoded in a tool call.
func workerRan(reported []CommandRecord, command string) bool {
	encoded, _ := json.Marshal(command)
	quoted := strings.Trim(string(encoded), `"`)
	for _, r := range reported {
		if strings.Contains(r.Command, command) || strings.Contains(r.Command, quoted) {
			return true
		}
	}
	return false
}
