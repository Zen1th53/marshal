package conversation

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/conversation/pair"
)

// What is given up and written anew stands once also where a line for the other model, or a
// verdict, was taken out of it.
func TestWrittenAnewInADiscussion(t *testing.T) {
	for name, c := range map[string]struct {
		lead              bool
		first, again, end string // given up, and what comes in its place
	}{
		"to the adviser": {true, "TO THE ADVISER:\nWhy ro", "TO THE ADVISER:\nWhy round?", "Why round?"},
		"a verdict":      {false, "It is right.\nVERDICT: AGREED\n", "It is wrong.\nVERDICT: OBJECTION", "It is wrong."},
		"a held line":    {false, "It is right.\nVERD", "It is right.\nVERDICT: AGREED", "It is right."},
		"plain":          {true, "Done wi", "Done with it.", "Done with it."},
	} {
		t.Run(name, func(t *testing.T) {
			in, hold := make(chan Event, 9), pair.NewHold(c.lead)
			in <- Event{Kind: TextPiece, Text: c.first}
			in <- Event{Kind: WrittenAnew, Text: c.first}
			in <- Event{Kind: TextPiece, Text: c.again}
			in <- Event{Kind: Finished}
			close(in)
			shown := ""
			for ev := range holding(in, hold) {
				switch ev.Kind {
				case TextPiece:
					shown += ev.Text
				case WrittenAnew:
					shown = strings.TrimSuffix(shown, ev.Text)
				}
			}
			if strings.TrimSpace(shown) != c.end {
				t.Errorf("shown %q, not %q", shown, c.end)
			}
			if words, _ := hold.Asked(); name == "to the adviser" && words != c.end {
				t.Errorf("told the adviser %q", words)
			}
		})
	}
}
