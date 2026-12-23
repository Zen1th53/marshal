package webboard

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

// The page gets the same words as the terminal for an answer the owner stopped.
func TestPageNamesAStoppedAnswer(t *testing.T) {
	records := syntheticAnswer("half an answer")[:2]
	records = append(records, vm.ThreadRecord{SessionID: "sample-session", Seq: 3, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "inspect"}, State: vm.ThreadInterrupted, CutBy: vm.CutByOwner})
	turn := encodedThreadReplay(t, records, []string{}).Turns[0]
	if !strings.Contains(turn.Cut, "Stopped by you") || turn.Advice != "" || turn.Blocks[0].Text != "half an answer" {
		t.Fatalf("the page says %q, advice %q", turn.Cut, turn.Advice)
	}
}
