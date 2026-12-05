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
	} {
		if !strings.Contains(text, rule) {
			t.Errorf("default Manual protocol lacks %q", rule)
		}
	}
	for _, forced := range []string{"You do not edit project files yourself", "the worker does", "A code change:"} {
		if strings.Contains(text, forced) {
			t.Errorf("default Manual protocol still forces %q", forced)
		}
	}
	if manualPlanningProtocolDigest != "sha256:0a639336af5b0ab530e0de0f1041ab3a8a8b1f7abe0666b50193c159da1d7a52" {
		t.Fatalf("default Manual protocol digest = %s", manualPlanningProtocolDigest)
	}
}
