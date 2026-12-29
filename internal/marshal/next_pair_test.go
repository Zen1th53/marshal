package marshal

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/conversation"
)

// Two models are chosen on the page for a conversation that has no message yet. A new
// conversation in the terminal begins with both of them. The one after it begins with one again,
// because the pair was chosen for that conversation only.
func TestAPairChosenOnThePageIsInTheTerminal(t *testing.T) {
	g, r, _ := inTerminal(t, t.TempDir(), t.TempDir())
	g.sees("Ready")
	p := visit(t, r)
	f := p.until("the engine", func(f frame) bool { return f.Conversation.Facts.Model.Current != "" })
	p.press(f, map[string]any{"action": "second", "value": "add"})
	p.until("the second", func(f frame) bool { return drawn(f).Conversation.Facts.Second != nil })
	soonTrue(t, "the choice in Marshal", func() bool { m, is := r.next.now(r.start()); return is && m.Second != nil })
	talk := func(text string) (seconds int) {
		t.Helper()
		before, _ := r.conversation.Conversations()
		g.pressesTo("[ Actions ]", "  New conversation")
		g.presses("  New conversation", "the new conversation", func() bool { _, _, open := g.find("  New conversation"); return !open })
		g.writes(text, "[ Send ]")
		soonTrue(t, "the reply to "+text, func() bool {
			all, _ := r.conversation.Conversations()
			if len(all) != len(before)+1 {
				return false
			}
			for _, s := range all {
				c, err := r.conversation.Open(s.ID)
				if err != nil || len(c.Turns) != 1 || c.Turns[0].Text != text {
					continue
				}
				if c.Turns[0].Second != nil {
					seconds = 1
				}
				return c.Turns[0].State != conversation.TurnRunning
			}
			return false
		})
		return seconds
	}
	if talk("The first one") != 1 {
		t.Errorf("the second model that was chosen on the page did not answer:\n%s", g.shown())
	}
	if talk("The one after") != 0 {
		t.Error("the pair is still there for the conversation after")
	}
}
