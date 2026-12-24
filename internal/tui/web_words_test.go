package tui

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

var typedOrKey = regexp.MustCompile(`/marshal|/view|[a-z]_[a-z]|\bpress\b|Ctrl\+K`)

// Activity and Logs of the page say what happened in plain words, and the
// terminal's own rows stay as they are.
func TestWebEventsArePlainWords(t *testing.T) {
	for line, want := range map[string]string{
		"Run handed_in: Task order-1 was handed in and waits for review; it is not complete yet.":                                                              "Task order-1 was handed in and waits for review; it is not complete yet.",
		"Run worker_exited: The worker for task order-1 exited; its hand-in is being checked.":                                                                 "The worker for task order-1 exited; its hand-in is being checked.",
		"Approval requested: Allow the plan.":                                                                                                                  "Approval requested: Allow the plan.",
		"The owner started /marshal merge order-1 on the Web Board.":                                                                                           "You started: merge order-1.",
		"The owner gave /marshal merge order-1 on the Board; it failed: The branch moved.":                                                                     "You started: merge order-1. It failed: The branch moved.",
		"Next: merge it to put it on your branch (ask the Marshal to merge order-1, or type /marshal merge order-1 in this chat). A review first is optional.": "Next: merge it to put it on your branch. A review first is optional.",
		"order-1 waits for your merge · type /marshal merge order-1":                                                                                           "order-1 waits for your merge",
		"Waiting for you to Accept the architecture (revision 2)" + webOpenArch:                                                                                "Waiting for you to Accept the architecture (revision 2). Open Architecture and accept it there.",
		"If you want one more check over the whole run, you can set it in /marshal settings.":                                                                  "If you want one more check over the whole run, you can set it in Settings.",
		"From the web: Close (The Claude Code adapter needs Node.js).":                                                                                         "You pressed Close (The Claude Code adapter needs Node.js).",
		"Task order-1 was returned by local-uid:1001. Say it in capital letters.":                                                                              "Task order-1 was returned by you. Say it in capital letters.",
		"From the web: a message to the Marshal (sent).":                                                                                                       "You wrote to the Marshal (sent).",
		"Task order-1 was merged on the owner's command.":                                                                                                      "Task order-1 was merged on your command.",
		"run closed · to main 3d3c84f":                                                                                                                         "The run is finished, and its work is on main (commit 3d3c84f).",
		"run closed":                                                                                                                                           "The run is finished.",
		"run closed · to main 3d3c84f · previous tip 1234567 · final check not accepted":                                                                       "The run is finished, and its work is on main (commit 3d3c84f) · the commit before it was 1234567 · final check not accepted",
		"run closed · 3d3c84f":                 "The run is finished (commit 3d3c84f).",
		"run closed without delivery":          "run closed without delivery",
		"order-1 accepted · your check passed": "order-1 accepted · your check passed",
	} {
		if got := webEventWords(line); got != want || typedOrKey.MatchString(got) {
			t.Errorf("%q\n got %q\nwant %q", line, got, want)
		}
	}
	rows := []vm.Event{{Text: "Run handed_in: Task order-1 was handed in."}}
	b := vm.Board{Activity: slices.Clone(rows)}
	shared := b.Activity
	webEvents(&b)
	if b.Activity[0].Text != "Task order-1 was handed in." || shared[0].Text != rows[0].Text {
		t.Fatalf("page %q, terminal %q", b.Activity[0].Text, shared[0].Text)
	}
	if got := webManualResult("manual/merge", "order-1 merged. If you want one more check over the whole run, you can set it in /marshal settings."); typedOrKey.MatchString(got) {
		t.Errorf("the answer to a merge names a command: %q", got)
	}
}

// What a run can count on is said without the words of the programs, whatever
// is turned off.
func TestWebChecksArePlainWords(t *testing.T) {
	hard := regexp.MustCompile(`(?i)guarantee|hand-in|provider|receipt|closure|dispatch|binding|session|model`)
	for _, cross := range []marshal.CrossReviewPolicy{"required", marshal.CrossReviewOff} {
		for _, only := range []bool{false, true} {
			policy := marshal.DefaultSettings().ReviewPolicy
			policy.CrossReview = cross
			r := marshal.ComputeReadiness("claude", nil, policy)
			if only {
				r.Guarantee = strings.Split(r.Guarantee, ".")[0] + ". Checks-only delivery: executable checks run; no independent final model check or verified-delivery receipt."
			}
			b := vm.Board{Ready: vm.Readiness{Checks: []vm.Check{{Label: "Guarantee", Text: r.Guarantee}}}}
			webChecks(&b)
			if c := b.Ready.Checks[0]; c.Label != "Checking" || c.Text == "" || hard.MatchString(c.Label+" "+c.Text) {
				t.Errorf("review %s, only checks %v: %+v", cross, only, c)
			}
		}
	}
}

// A Manual run parks a task that was sent back, so the answer names the step
// that starts its build.
func TestWebReturnNamesTheNextStep(t *testing.T) {
	if got := returnedTaskText("order-1", true); got != "order-1 is sent back. To build it, press Build again in Tasks." {
		t.Fatalf("manual: %q", got)
	}
	if got := returnedTaskText("order-1", false); got != "Task sent back for another build." {
		t.Fatalf("auto: %q", got)
	}
}
