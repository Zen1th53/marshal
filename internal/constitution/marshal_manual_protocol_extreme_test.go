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
		"merge accepts a hand-in and delivers it to the owner's branch; review, check and close are optional",
	} {
		if !strings.Contains(text, rule) {
			t.Errorf("default Manual protocol lacks %q", rule)
		}
	}
	for _, forced := range []string{"You do not edit project files yourself", "the worker does", "A code change:", "adds the task to the open run", "checks the worker's provider", "it never starts a new goal"} {
		if strings.Contains(text, forced) {
			t.Errorf("default Manual protocol still forces %q", forced)
		}
	}
	if manualPlanningProtocolDigest != "sha256:475a8d21528b3ceb3120d3892e32781b4e17738e13f26fad7e45ef567fdbd7d9" {
		t.Fatalf("default Manual protocol digest = %s", manualPlanningProtocolDigest)
	}
}
