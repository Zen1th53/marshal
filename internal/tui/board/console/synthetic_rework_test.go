package console

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestReworkApprovalClickAndKeys(t *testing.T) {
	approve := vm.Choice{ID: "pause.rework", Key: "y", Label: "Approve amended plan and resume"}
	item := AttentionItem{Card: vm.Decision{Kind: "paused", Revision: "draft", Title: "Paused", Choices: []vm.Choice{approve}}}
	for _, mouse := range []bool{true, false} {
		h := newAttentionHarness()
		h.show(item)
		if mouse {
			h.ClickRework(AttentionID{}, "y")
			if len(h.answers) != 0 {
				t.Fatal("accepted a stale click")
			}
			h.ClickRework(item.ID(), "y")
		} else {
			h.press("y")
			if len(h.answers) != 0 {
				t.Fatal("missing keyboard confirmation")
			}
			h.draw()
			h.press("enter")
		}
		if len(h.answers) != 1 || h.answers[0].Choice != approve || h.answers[0].ID != item.ID() {
			t.Fatalf("mouse=%v answers=%+v", mouse, h.answers)
		}
	}
}
