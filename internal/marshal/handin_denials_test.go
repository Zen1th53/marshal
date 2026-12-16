package marshal

import "testing"

func TestDeniedCheckNote(t *testing.T) {
	const command = "composer install -q"
	task := Task{Checks: []Check{{Command: command}}}
	h := HandIn{Provider: "claude", FilesTouched: []string{"a"}, PermissionDenials: []string{"Read: b", "Bash: " + command}, CheckResults: []CheckResult{{Command: command, Passed: true}}}
	if got := HandInNote(task, h); got != "the worker was not allowed to run the check: "+command {
		t.Fatal(got)
	} else {
		t.Log(got)
	}
	h.PermissionDenials = nil
	if ManualSafeguardsOptional {
		if got := HandInNote(task, h); got != "the worker did not run the check itself: "+command {
			t.Fatal(got)
		}
		task.Checks[0].Command = "make && make test"
		h.CheckResults[0].Command = task.Checks[0].Command
		if got := HandInNoteWithScripts(task, h, []string{"sh check.sh"}); got != "the worker did not run the check itself: make && make test" {
			t.Fatal(got)
		}

		if got := HandInNote(task, h); got != "Marshal ran the check itself at hand-in; the worker could not run this compound command: make && make test" {
			t.Fatal(got)
		}
	}
}
