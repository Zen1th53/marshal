//go:build !governed

package app

import (
	"strings"
	"testing"
)

// A new check whose first word is no command is refused with that word, and the
// task keeps the check it had.
func TestNewCheckNamesTheWordThatIsNoCommand(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	before := manualTaskOf(t, ctx, service, order.RunID, order.TaskID)
	_, err := r.ManualEditTask(ctx, service, order.RunID, order.TaskID, ManualTaskEdit{Check: "LIMIT=1 checkthefile order-1.txt"})
	if want := "'checkthefile' is not a command, so the check of " + order.TaskID + " was not changed. Give the check as a shell command"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("the refusal: %v", err)
	}
	if after := manualTaskOf(t, ctx, service, order.RunID, order.TaskID); TaskCommandDigest(after) != TaskCommandDigest(before) || len(after.Checks) != len(before.Checks) || after.Checks[0].Command != before.Checks[0].Command {
		t.Errorf("the refused edit changed the task: %+v", after.Checks)
	}
	// A program that is there and only reports a missing file is no such case.
	_, err = r.ManualEditTask(ctx, service, order.RunID, order.TaskID, ManualTaskEdit{Check: "ls no-such-file"})
	if err != nil && strings.Contains(err.Error(), "is not a command") {
		t.Errorf("a command that exists: %v", err)
	}
}
