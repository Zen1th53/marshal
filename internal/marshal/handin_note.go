package marshal

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/redaction"
)

// HandInNote says what a hand-in lacks that "handed in" alone would hide:
// commands the worker's CLI refused, a hand-in with no changes, and (in the
// default edition, where workers run checks themselves) required checks
// the worker never ran. Empty when there is nothing to say.
func HandInNote(task Task, h HandIn) string {
	return HandInNoteWithScripts(task, h, nil)
}

// HandInNoteWithScripts distinguishes an unavailable wrapper from one
// that was provided but the worker never invoked.
func HandInNoteWithScripts(task Task, h HandIn, scripts []string) string {
	var notes []string
	if len(h.SkippedBuildOutputs) > 0 {
		notes = append(notes, "build output left by the worker was not recorded: "+strings.Join(h.SkippedBuildOutputs, ", "))
	}
	if h.OwnerFilesLeftOut != "" {
		notes = append(notes, h.OwnerFilesLeftOut)
	}
	if strings.TrimSpace(h.Diff) == "" && len(h.FilesTouched) == 0 {
		for _, d := range h.PermissionDenials {
			notes = append(notes, "the worker was not allowed to use "+redaction.Private(d))
		}
		notes = append(notes, "no changes handed in")
	}
	for i, c := range task.Checks {
		cmd := strings.TrimSpace(c.Command)
		if cmd == "" {
			continue
		}
		shown := redaction.Private(cmd)
		switch {
		case DeniedCheck(h.PermissionDenials, cmd) != "":
			notes = append(notes, "the worker was not allowed to run the check: "+shown)
		case !ManualSafeguardsOptional || workerRan(h.WorkerReported, cmd):
			continue
		case (h.Provider == "agy" || h.Provider == "claude") && compoundCheck(cmd) && (i >= len(scripts) || scripts[i] == "") &&
			h.RanCheck(cmd):
			notes = append(notes, "Marshal ran the check itself at hand-in; the worker could not run this compound command: "+shown)
		default:
			notes = append(notes, "the worker did not run the check itself: "+shown)
		}
	}
	return strings.Join(notes, "; ")
}

// RanCheck distinguishes a recorded check from one Marshal could not start.
func (h HandIn) RanCheck(command string) bool {
	start := len(h.RuntimeObserved) - len(h.CheckResults)
	for i, result := range h.CheckResults {
		if result.Command == command {
			return start < 0 || !h.RuntimeObserved[start+i].CheckCouldNotRun()
		}
	}
	return false
}

// WorkerDenialReason is why a worker's CLI would not run its check, in words
// for a secondary note: "not allowed (it contains ';')" when the command has
// a shell operator a worker cannot run, "not allowed" otherwise.
func WorkerDenialReason(_, command string) string {
	if op := checkOperator(command); op != "" {
		return "not allowed (it contains '" + op + "')"
	}
	return "not allowed"
}

func compoundCheck(command string) bool { return checkOperator(command) != "" }

func checkOperator(command string) string {
	for _, op := range []string{";", "&&", "||", "|", "$(", "`"} {
		if strings.Contains(command, op) {
			return op
		}
	}
	return ""
}

// AffectingDenials are the recorded denials worth showing: all of them when
// the worker handed in no changes, otherwise only those that refused one of
// the task's own checks. A denied read the worker worked around changed
// nothing and is left out (it stays in h.PermissionDenials).
func AffectingDenials(task Task, h HandIn) []string {
	if len(h.PermissionDenials) == 0 {
		return nil
	}
	if strings.TrimSpace(h.Diff) == "" && len(h.FilesTouched) == 0 {
		return h.PermissionDenials
	}
	var out []string
	for _, c := range task.Checks {
		if d := DeniedCheck(h.PermissionDenials, c.Command); d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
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
	for _, r := range reported {
		if r.WorkerCheck != "" && r.WorkerCheck == redaction.Private(command) || matchesWorkerCommand(r.Command, command) {
			return true
		}
	}
	return false
}

// DeniedCheck returns the recorded CLI denial for an approved check.
func DeniedCheck(denials []string, command string) string {
	command = strings.Join(strings.Fields(command), " ")
	if command == "" {
		return ""
	}
	for _, denial := range denials {
		denied, ok := strings.CutPrefix(denial, "Bash: ")
		if !ok || denied == "[command] …" {
			continue
		}
		// Manual CLIs can store only an executable and subcommands.
		if matchesWorkerCommand(denied, command) ||
			denied == DisplayDeniedCommand(command, "") ||
			denied == DisplayDeniedCommand(command, command) {
			return denial
		}
	}
	return ""
}

func matchesWorkerCommand(record, command string) bool {
	masked := redaction.Private(command)
	forms := []string{command, JSONInner(command), masked, JSONInner(masked)}
	for _, f := range forms {
		if strings.Contains(record, f) {
			return true
		}
	}
	return false
}
