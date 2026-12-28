package marshal

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
)

// working is scripted, and its lead changes a file before the words of a line with "changes: ".
type working struct{ *scripted }

func (w *working) Send(ctx context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		for e := range w.scripted.Send(ctx, to, m) {
			if text, changes := strings.CutPrefix(e.Text, "changes: "); changes {
				out <- engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{ID: text, Title: "Change price.txt", State: engines.Done, Change: "+ 5"}}
				e.Text = text
			}
			out <- e
		}
	}()
	return out
}

// The look, the repair and the second look are on the page as they came, and so they are after a
// restart. The open objection goes to the lead alone with one click.
func TestALookIsOnThePage(t *testing.T) {
	alone(t)
	w := &working{&scripted{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}, lines: map[string][]string{
		"codex":  {"VERDICT: NOTHING TO ADD", "It is not rounded.\n\nVERDICT: OBJECT", "It still is not.\n\nVERDICT: OBJECT"},
		"claude": {"changes: The price is there.", "changes: Now it is rounded.", "I looked again."}}}}
	folder, state := t.TempDir(), t.TempDir()
	r := beginWith(t, w, folder, state)
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Add a price")
	f, turn := p.both("the end", 1)
	check := func(when string, turn shownTurn) {
		t.Helper()
		var lead, second []string
		for _, b := range turn.Blocks {
			lead = append(lead, strings.TrimSpace(b.Text))
		}
		for _, b := range turn.Second.Blocks {
			second = append(second, strings.TrimSpace(b.Text))
		}
		t.Logf("%s\nlead:\n%s\n\nadviser:\n%s", when, strings.Join(lead, "\n"), strings.Join(second, "\n"))
		if all := strings.Join(lead, "\n"); !strings.Contains(all, "The price is there.") || strings.Count(all, "Change price.txt") != 2 || !strings.Contains(all, "4 · ") || !strings.HasSuffix(all, "Now it is rounded.") || turn.State != "complete" {
			t.Errorf("%s: the lead", when)
		}
		if all := strings.Join(second, "\n"); !strings.Contains(all, "3 · ") || !strings.Contains(all, "It is not rounded.") || !strings.Contains(all, "5 · ") || !strings.Contains(all, "It still is not.") || strings.Contains(all, "VERDICT") {
			t.Errorf("%s: the adviser", when)
		}
	}
	check("live", turn)
	var known struct{ Conversation struct{ Kept string } }
	_ = json.Unmarshal([]byte(p.last.raw), &known)
	r.close()
	r = beginWith(t, w, folder, state)
	defer r.close()
	p, f = startPage(t, r)
	p.conversation(f, "resume", known.Conversation.Kept)
	f, turn = p.both("the kept one", 1)
	check("after a restart", turn)
	p.press(f, map[string]any{"action": "act-on", "turn": turn.Second.ID})
	if _, turn = p.both("the lead acts", 2); turn.Second != nil || !strings.HasSuffix(turn.text(), "I looked again.") {
		t.Errorf("%+v", turn)
	}
}
