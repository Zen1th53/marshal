package webboard

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

func syntheticAnswer(text string) []vm.ThreadRecord {
	return []vm.ThreadRecord{
		{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "inspect"}, State: vm.ThreadRunning},
		{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: "sample-message", Text: text}},
		{SessionID: "sample-session", Seq: 3, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventResult}},
	}
}

// A secret early in a long answer is masked, and all that follows it stays.
func TestLongAnswerKeepsTheTextAfterAMaskedWord(t *testing.T) {
	line := "some words of a long answer\n"
	for _, before := range []int{1, 150, 400} { // the last two begin past the first 4,096 bytes
		head, tail := strings.Repeat(line, before), strings.Repeat(line, 300)+"the end"
		got := encodedThreadReplay(t, syntheticAnswer(head+"it is amber-violet, she said\n"+tail), []string{"amber-violet"}, "amber", "violet")
		text := got.Turns[0].Blocks[0].Text
		if got.Truncated || !strings.HasPrefix(text, head+"it is ") || !strings.HasSuffix(text, ", she said\n"+tail) {
			t.Errorf("a secret after %d lines: %d of %d bytes are shown", before, len(text), len(head)+len(tail))
		}
	}
}

// What the page has shown is masked as soon as a secret in it is known.
func TestShownAnswerIsMaskedWhenASecretBecomesKnown(t *testing.T) {
	records := syntheticAnswer("the colour is amber-violet today")
	if got := encodedThreadReplay(t, records, []string{}).Turns[0].Blocks[0].Text; !strings.Contains(got, "amber-violet") {
		t.Fatalf("nothing is secret yet, but the page shows %q", got)
	}
	got := encodedThreadReplay(t, records, []string{"amber-violet"}, "amber", "violet").Turns[0].Blocks[0].Text
	if !strings.HasPrefix(got, "the colour is ") || !strings.HasSuffix(got, " today") {
		t.Fatalf("the page shows %q", got)
	}
}
