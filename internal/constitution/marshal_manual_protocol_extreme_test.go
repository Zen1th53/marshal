//go:build !governed

package constitution

import (
	"strings"
	"testing"
)

// In the default edition's Manual mode the chat is as free as the
// provider's own CLI, with the project changes routed through Marshal tasks.
func TestManualProtocolRoutesProjectChangesThroughTasks(t *testing.T) {
	text, err := ManualPlanningProtocol()
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{
		"as free here as the provider's own CLI",
		"Use Marshal tasks for project code changes by default",
		"Further orders add tasks to that goal's run",
		"[Return <task>]; it asks him for the reason",
		"stop a task's running build, use stage stop with its task_id",
		"use stage stop without task_id",
		"when the owner expressly asks you to make the edit directly",
		`{"action":"order"`,
		`{"action":"stage"`,
		"Only instructions is required",
		`if the owner names a reviewer, send that provider in "provider"`,
		"After delivery, advise checking the delivered commit directly",
		"Review, check and close are optional",
		// An order without files covers the project, new files too, but
		// not agent or tool configuration.
		"Without files the worker may change any project file and add new ones",
		"name those in files when the order is about them",
		// Asking for tasks only plans: it never becomes orders that build.
		"When he asks only for tasks (a plan of the work), use the tasks stage, never orders",
		"no task is\n  built until he asks for its build",
		"never for your own edit",
		"is a worker\norder for that change",
		"If marshal_proposal_submit is not among your tools",
		"its button in Actions",
		`"value":"again"`,
		"call task_get",
		"use stage web",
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
	if manualPlanningProtocolDigest != "sha256:4626236194936ec2ea3555cc48c5dc4bbb911e353cd789746b0d6b12890a1f55" {
		t.Fatalf("default Manual protocol digest = %s", manualPlanningProtocolDigest)
	}
}
