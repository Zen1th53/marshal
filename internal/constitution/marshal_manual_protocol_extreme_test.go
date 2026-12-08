//go:build !governed

package constitution

import (
	"strings"
	"testing"
)

// In the default edition's Manual mode the chat is as free as the
// provider's own CLI: plain orders are done directly, and an order or a
// MARSHAL function is used only when the owner asks for one.
func TestManualProtocolLetsTheChatActDirectly(t *testing.T) {
	text, err := ManualPlanningProtocol()
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{
		"as free here as the provider's own CLI",
		"Carry out the owner's plain orders yourself, directly",
		"edit files, run commands and tests, commit, and push only when he asks",
		"Never turn a plain order into a worker task",
		"only when the owner asks for one",
		`{"action":"order"`,
		`{"action":"stage"`,
		"Only instructions is required",
		"starts the order as its own run beside any others",
		"no provider check runs first",
		"nothing has to be reviewed, accepted or merged first",
		"merge accepts a hand-in and delivers it to the branch the owner's checkout was on when he gave the order",
		"review, check and close are optional",
		// An order without files covers the project, new files too, but
		// not agent or tool configuration.
		"Without files the worker may change any project file and add new ones",
		"name those in files when the order is about them",
		// Asking for tasks only plans: it never becomes orders that build.
		"When he asks only for tasks (a plan of the work), use the tasks stage, never orders",
		"no task is\n  built until he asks for its build",
		"never for your own edit",
		"is a worker\norder for that change",
		"they are plain orders, do them yourself",
		"If marshal_proposal_submit is not among your tools",
		"press / there",
		`"value":"again"`,
		"call task_get",
	} {
		if !strings.Contains(text, rule) {
			t.Errorf("default Manual protocol lacks %q", rule)
		}
	}
	for _, forced := range []string{"You do not edit project files yourself", "the worker does", "A code change:", "adds the task to the open run", "checks the worker's provider", "it never starts a new goal", "or for a task)"} {
		if strings.Contains(text, forced) {
			t.Errorf("default Manual protocol still forces %q", forced)
		}
	}
	if manualPlanningProtocolDigest != "sha256:7204a7a7e7c631c85682f8b1c85dbe39152767040e2c73b9fe78e19e29b60a60" {
		t.Fatalf("default Manual protocol digest = %s", manualPlanningProtocolDigest)
	}
}
