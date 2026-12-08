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
		{"Bash available", "carry out the owner's plain order yourself if the tools it requires are available and permitted"},
		{"Bash denied", "If a required tool is unavailable or denied, tell the owner which tool was blocked and why, if known"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := ErrManualChatProposal.Error()
			for _, want := range []string{tt.want, `{"action":"order",...} only when the owner explicitly asks for a worker`, `{"action":"stage","stage":"..."} only for a MARSHAL function the owner names`} {
				if !strings.Contains(text, want) {
					t.Errorf("refusal missing %q: %s", want, text)
				}
			}
		})
	}
}
