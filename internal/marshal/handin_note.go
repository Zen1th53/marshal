package marshal

import (
	"encoding/json"
	"strings"

	"github.com/Zen1th53/marshal/internal/redaction"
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

// JSONInner is text as encoding/json writes it inside a string, without the
// quotes: the form a Claude tool-call record carries.
func JSONInner(text string) string {
	encoded, _ := json.Marshal(text)
	return string(encoded[1 : len(encoded)-1])
}

// workerRan reports whether the worker's own reported actions include the
// command, as typed or JSON-encoded in a tool call, or in the masked form a
// Manual hand-in stores.
func workerRan(reported []CommandRecord, command string) bool {
	masked := redaction.Private(command)
	forms := []string{command, JSONInner(command), masked, JSONInner(masked)}
	for _, r := range reported {
		for _, f := range forms {
			if strings.Contains(r.Command, f) {
				return true
			}
		}
	}
	return false
}
