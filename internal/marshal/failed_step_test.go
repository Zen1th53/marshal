package marshal

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// What an engine tells of a step that failed and of a reply that was stopped, in both
// windows. Only the engine is played.

// A step that printed nothing says in the engine's own words why it failed.
func TestFailedStepSaysWhy(t *testing.T) {
	const title, why = "Look for the old pages", "There are no old pages in this project"
	r, p := playedHere(t, walk(t, "# What the user can say.\n", "# What the user can say.\n\nwhen: old\n  use: "+title+"\n    fails: "+why+"\n  say: Nothing is there.\n"))
	defer r.close()
	p.say(p.until("the played engine", usesModel("large")), "old")
	f := p.until("the end", ended(1))
	said := ""
	for _, b := range f.Thread.Turns[0].Blocks {
		if b.Text == title && b.State == "failed" { // the page asks for this when the step is opened
			said = p.get("/api/conversation/output?conversation=" + f.Conversation.ID + "&block=" + b.ID)
		}
	}
	if !strings.Contains(said, why) {
		t.Errorf("the page says %q of the step: %+v", said, f.Thread.Turns[0].Blocks)
	}

	var step terminal.Event
	for ev := range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "old", Engine: "played"}) {
		if ev.Title == title {
			step = ev
		}
	}
	if step.State != terminal.ActivityFailed || step.Output != why {
		t.Errorf("the terminal hears %+v", step)
	}
}

// A reply that is stopped tells the tokens that the engine counted.
func TestStoppedReplyTellsItsTokens(t *testing.T) {
	r, p := playedHere(t, filepath.Join(t.TempDir(), "walk.play"))
	defer r.close()
	f := p.until("the played engine", usesModel("large"))
	p.say(f, "long")
	f = p.until("some text", rawHas("Part 2 of 80"))
	p.post("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "stop", "turn": f.Thread.Turns[0].ID, "request": "stop"})
	f = p.until("the stop", func(f frame) bool {
		return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].State != "running" && f.Thread.Turns[0].InputTokens > 0
	})
	if turn := f.Thread.Turns[0]; turn.InputTokens != 6000 || turn.OutputTokens != 5200 || strings.Contains(f.raw, "Part 80 of 80") {
		t.Errorf("%+v", turn)
	}

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var last terminal.Event
	for ev := range r.needsOfTerminal(nil).Send(ctx, terminal.Message{Text: "long", Engine: "played"}) {
		if ev.Kind == terminal.TextPiece {
			stop()
		}
		last = ev
	}
	if !last.Stopped || last.Facts.TokensIn != 6000 || last.Facts.TokensOut != 5200 {
		t.Errorf("the terminal hears %+v", last)
	}
}

// A step that failed after it had printed something says both, in a reply and of a worker.
func TestFailedStepSaysBoth(t *testing.T) {
	for _, one := range []struct{ printed, why, want string }{
		{"FAIL one\n", "It ended with exit code 1.", "FAIL one\nIt ended with exit code 1."},
		{"", "There is no such page.", "There is no such page."},
		{"There is no such page.\n", "There is no such page.", "There is no such page.\n"},
		{"done\n", "", "done\n"},
	} {
		told := engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{State: engines.Broken, Output: one.printed, Why: one.why}}
		reply, worker := fromEngine(told), toWorkEvent(told)
		if a, b, c := reply.Activity.Output, toWebWorkEvent(worker).Activity.Output, (&root{}).toTerminalWorkEvent(worker).Output; a != one.want || b != one.want || c != one.want {
			t.Errorf("%q and %q: %q, %q, %q", one.printed, one.why, a, b, c)
		}
	}
}
