//go:build !governed

package app

import (
	"strings"
	"testing"
)

func TestManualChatProposalRefusalFollowsToolAvailability(t *testing.T) {
	for _, tt := range []struct {
		name string
		want string
	}{
		{"Bash available", "Use your own tools for inspection, existing commands, or edits the owner expressly asks you to make directly"},
		{"Bash denied", "If a required tool is unavailable or denied, tell the owner which tool was blocked and why, if known"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := ErrManualChatProposal.Error()
			for _, want := range []string{tt.want, `{"action":"order",...} for the owner's project code changes`, `{"action":"stage","stage":"..."} for a MARSHAL function the owner requests`, "the owner clicks [Return <task>]"} {
				if !strings.Contains(text, want) {
					t.Errorf("refusal missing %q: %s", want, text)
				}
			}
		})
	}
}
