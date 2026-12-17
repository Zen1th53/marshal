//go:build !governed

package constitution

import (
	"strings"
	"testing"
)

func TestExtremeProtocolOperationalChoicesAreMarshals(t *testing.T) {
	text, err := MarshalProtocol()
	if err != nil {
		t.Fatal(err)
	}
	text = strings.Join(strings.Fields(text), " ")
	for _, rule := range []string{
		"Ordinary operational choices are yours within the approved limits and enabled providers.",
		"Record the evidence and reason with decided_by=marshal.",
		"Never retry an Escalated task, continue past a limit, or use a provider the owner switched off on your own.",
		"Only the owner can loosen a project setting or change the working mode or execution rights.",
		"Only the goal, the requirements card, architecture acceptance, risky actions, delivery, publishing, force-push, deletions and stop stay with the owner.",
	} {
		if !strings.Contains(text, rule) {
			t.Fatal(rule)
		}
	}
}
