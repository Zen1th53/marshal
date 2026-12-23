package vm

import (
	"fmt"
	"strings"
	"testing"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// Results of masking are kept. A text that was shown before a secret was known
// is masked as soon as it is.
func TestShownTextIsMaskedWhenASecretBecomesKnown(t *testing.T) {
	const text = "the colour is cobalt-lilac, then amber-violet, and more"
	records := []ThreadRecord{
		ownerRecord(1, "a", ThreadRunning),
		knownText(2, ct.EventText, "m", text),
		eventRecord(3, ct.Event{TurnID: "a", Kind: ct.EventResult}),
	}
	for _, tc := range []struct {
		known []string
		want  string
	}{
		{nil, text},
		{[]string{"cobalt-lilac"}, "the colour is " + redaction.Marker + ", then amber-violet, and more"},
		{[]string{"amber-violet"}, "the colour is cobalt-lilac, then " + redaction.Marker + ", and more"},
		{[]string{"cobalt-lilac", "amber-violet"}, "the colour is " + redaction.Marker + ", then " + redaction.Marker + ", and more"},
		{nil, text},
	} {
		if got := ProjectThreadWithSecrets(records, tc.known).Turns[0].Blocks[0].Text; got != tc.want {
			t.Errorf("known %q: %q, want %q", tc.known, got, tc.want)
		}
	}
}

// Many long answers and many known secrets are still shown, each secret masked.
func TestLongConversationWithManySecretsIsNotWithheld(t *testing.T) {
	var known []string
	for i := range 40 {
		known = append(known, fmt.Sprintf("synthetic-value-%02d-%s", i, strings.Repeat("z", 20)))
	}
	filler := strings.Repeat("plain words of an answer\n", 410) // about 10 KB
	var records []ThreadRecord
	for i := range 16 {
		id, seq := fmt.Sprintf("t%d", i), uint64(3*i+1)
		records = append(records, ownerRecord(seq, id, ThreadRunning),
			eventRecord(seq+1, ct.Event{TurnID: id, Kind: ct.EventText, MessageID: "m" + id, Text: filler + known[i] + "\n" + filler + "the end"}),
			eventRecord(seq+2, ct.Event{TurnID: id, Kind: ct.EventResult}))
	}
	got := ProjectThreadWithSecrets(records, known)
	if !got.Available || got.Resync || len(got.Turns) != 16 {
		t.Fatalf("available %v, resync %v, %d turns", got.Available, got.Resync, len(got.Turns))
	}
	want := filler + redaction.Marker + "\n" + filler + "the end"
	for i, turn := range got.Turns {
		if len(turn.Blocks) != 1 || turn.Blocks[0].Text != want {
			t.Fatalf("answer %d is not shown whole", i)
		}
	}
}
