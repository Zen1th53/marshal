package console

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// An Enter that comes too soon answers nothing, and the next one answers.
func TestAttentionNumberThenEnter(t *testing.T) {
	card := AttentionItem{Card: vm.Decision{Kind: "ask", Revision: "colour", Title: "Which colour?", Choices: []vm.Choice{
		{ID: "card.choose", Value: "ask:0", Key: "1", Label: "blue"}, {ID: "card.choose", Value: "ask:1", Key: "2", Label: "green"},
	}}}
	h := newAttentionHarness()
	h.show(card)
	h.press("2")
	h.Handle(AttentionKey{Key: "enter", Target: h.Target(), Early: true})
	h.draw()
	if len(h.answers) != 0 || !h.Asks() {
		t.Fatal("an early Enter answered or closed the question", h.answers)
	}
	h.press("enter")
	if len(h.answers) != 1 || h.answers[0].Choice.Value != "ask:1" {
		t.Fatal(h.answers)
	}

	// The message box answers only the card the number was typed for.
	h = newAttentionHarness()
	h.show(card)
	target := h.Target()
	card.Card.Revision = "size"
	h.show(card)
	if h.Choose(target, "1") || len(h.answers) != 0 {
		t.Fatal("a number answered another question")
	}
	if !h.Choose(h.Target(), "1") || len(h.answers) != 1 {
		t.Fatal(h.answers)
	}
}
