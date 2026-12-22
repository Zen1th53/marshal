package vm

import (
	"strings"
	"testing"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
)

func ownerWordsReply(text string) string {
	got := ProjectThread([]ThreadRecord{ownerRecord(1, "a", ThreadRunning), textRecord(2, ct.EventText, text)})
	return got.Turns[0].Blocks[0].Text
}

// Sentences Marshal is told to say to the owner are ordinary messages.
func TestThreadShowsOwnerWords(t *testing.T) {
	for _, text := range []string{
		"The architecture is ready. Press w on the Board to open the Web Board, then select Accept under Architecture.",
		"The design has no blockers.\n\nThe architecture is ready. Press w on the Board to open\nthe Web Board, then select Accept under Architecture.",
		"Done: 1 task verified and merged. The work is ready to deliver. Use the Deliver card under From you on the Board.",
		"Choose Deliver on the card under From you on the Board.",
		"Done: 4 tasks verified and merged. go test ./... passed. Not done: nothing.",
		"Review the approval card under From you on the Board.",
		"Plan ready — 4 tasks, 2 models. Starting now.",
	} {
		if got := ownerWordsReply(text); got != text {
			t.Errorf("withheld %q as %q", text, got)
		}
		checkThreadMask(t, text[:len(text)-9], text[len(text)-9:], text, true)
	}
}

// The same sentences never carry private text past the masks.
func TestThreadOwnerWordsKeepMasks(t *testing.T) {
	const ready = "The architecture is ready. Press w on the Board to open the Web Board, then select Accept under Architecture."
	const card = "Use the Deliver card under From you on the Board."
	key := "sk-" + strings.Repeat("Qz9", 12)
	for _, sentence := range []string{ready, card} {
		for name, text := range map[string]string{
			"token":       sentence + " " + key,
			"assignment":  "password=" + key + " " + sentence,
			"private key": sentence + "\n-----BEGIN PRIVATE KEY-----\n" + key,
		} {
			if got := ownerWordsReply(text); strings.Contains(got, key) || !strings.Contains(got, redaction.Marker) {
				t.Errorf("%s survived beside an owner sentence: %q", name, got)
			}
		}
		for name, text := range map[string]string{
			"instruction":  sentence + "\n- Never ask twice. What the person decided is saved and stays decided.",
			"title":        sentence + " MARSHAL PROTOCOL",
			"own proposal": "- Open it with an architecture proposal, then say: \"" + sentence,
		} {
			if got := ownerWordsReply(text); got != redaction.Marker {
				t.Errorf("%s survived beside an owner sentence: %q", name, got)
			}
		}
	}
	if got := ownerWordsReply("card under From you on the Board. You may say the work is ready to deliver. Only the owner may confirm that card."); marshal.ManualSafeguardsOptional && got != redaction.Marker {
		t.Errorf("a private instruction survived: %q", got)
	}
}
