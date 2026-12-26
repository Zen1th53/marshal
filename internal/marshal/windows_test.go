package marshal

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
)

// A second Web window, which shares nothing with the first but the root, gets the
// reply of a turn that the first one started, and can answer its question. The
// terminal window hears of the same turn.
func TestAnotherWindowFollows(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Begin")
	f = p.until("the first reply", ended(1))

	window, err := r.web.Serve(0, r.needsOfWeb())
	if err != nil {
		t.Fatal(err)
	}
	defer window.Close()
	other := visitWindow(t, window)
	g := other.until("an empty page", func(f frame) bool { return f.Conversation.ID != "" })
	other.conversation(g, "resume", other.conversation(g, "sessions", "").Sessions[0].ID)
	other.until("the first reply in the other window", ended(1))
	news := r.needsOfTerminal(nil).News(t.Context())

	p.say(f, "Please ask")
	g = other.until("the question in the other window", func(f frame) bool { return len(f.Thread.Turns) == 2 && f.Decision != nil })
	yes := g.Decision.Choices[0]
	other.act(g, "choice:"+yes.ID+"/"+yes.Value, map[string]any{"action": "decide", "choice": yes.ID, "value": yes.Value})
	for name, one := range map[string]*page{"first": p, "other": other} {
		last := one.until("the reply in the "+name+" window", ended(2)).Thread.Turns[1]
		text := ""
		for _, b := range last.Blocks {
			if b.Kind == "text" {
				text += b.Text
			}
		}
		if last.Prompt != "Please ask" || text != "You chose y.All done." {
			t.Fatalf("not the reply in the %s window: %+v", name, last)
		}
	}
	for _, kind := range []terminal.NewsKind{terminal.ReplyBegan, terminal.ReplyAsks, terminal.ReplyGoesOn, terminal.ReplyEnded} {
		if n := next(t, news); n.Kind != kind || n.Conversation == "" {
			t.Fatalf("the terminal window hears %+v, not %v", n, kind)
		}
	}
}
