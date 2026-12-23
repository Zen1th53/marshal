//go:build governed

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestGovernedChatOrderIsAnsweredWithTheCommand(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-no-order", false)
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	line, refusal, handled := w.terminalSentenceCommand(t.Context(), manualSentence{op: "manual/review", task: "order-1"})
	if line != "" || !handled || !strings.Contains(refusal, "There is no order-1") || !strings.Contains(refusal, "/goal") {
		t.Fatalf("%q %q %v", line, refusal, handled)
	}
}
