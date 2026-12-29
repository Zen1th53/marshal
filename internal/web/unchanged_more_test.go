package web_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

const (
	nothingChanged = "Nothing was changed in the folder."
	nothingWaits   = "Nothing waits on you."
)

// The adviser's end carries no word on the folder. Before or after that of the lead, it
// takes nothing from what the lead's end said.
func TestTheHeadingWhicheverOfTheTwoEndsLast(t *testing.T) {
	t.Parallel()
	lead := web.Event{Kind: web.Finished, Unchanged: true}
	for name, ends := range map[string][]web.Event{
		"the adviser last": {lead, finished(true)},
		"the lead last":    {finished(true), lead},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, p := discussing(t)
			o.say(words("I hold.", false), words("Hold.", true))
			o.say(ends...)
			o.end()
			p.shows("console.run", "ready")
			b, _ := drawn(t, p)
			b.says(consoleLead, nothingChanged)
		})
	}
}

// The sentence is of the last reply only: the next one takes it away while it runs, and
// after it when it did not say the same.
func TestTheHeadingAfterTheNextReply(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	o.say(words("I hold.", false), web.Event{Kind: web.Finished, Unchanged: true}, finished(true))
	o.end()
	p.shows("console.run", "ready")
	b, draw := drawn(t, p)
	b.says(consoleLead, nothingChanged)

	p.sendTo(o, "Do it now")
	draw()
	b.says(consoleLead, "Marshal is working.")
	o.say(words("Done.", false), finished(false), finished(true))
	o.end()
	p.shows("console.run", "ready")
	draw()
	b.says(consoleLead, nothingWaits)
}

// A window that only follows the reply of another one hears the same at its end.
func TestTheHeadingInAWindowThatFollows(t *testing.T) {
	t.Parallel()
	turn := keptOf([]web.Event{words("I hold.", false)})
	turn.State, turn.Second.State = web.TurnRunning, web.TurnRunning
	o := &pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, second: &web.Voice{Engine: "codex", Model: "gpt"}, known: true}
	needs := o.needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) { return []web.Turn{turn}, nil }
	var followed atomic.Bool
	needs.Conversation.Follow = func(context.Context, string) (<-chan web.Event, bool) {
		if followed.Swap(true) {
			return nil, false
		}
		out := make(chan web.Event, 3)
		out <- web.Event{Conversation: "kept-1", Kind: web.TextPiece, Text: "I hold."}
		out <- web.Event{Conversation: "kept-1", Kind: web.Finished, Unchanged: true}
		out <- web.Event{Conversation: "kept-1", Kind: web.Finished, Second: true}
		close(out)
		return out, true
	}
	_, p := openWith(t, needs)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.unchanged", true)
	p.shows("console.run", "ready")
	b, _ := drawn(t, p)
	b.says(consoleLead, nothingChanged)
}

// The reply has one line of its own that Marshal sees no change. What is saved below it
// was done later, such as a press on Accept, so the heading no longer speaks of the folder.
func TestTheHeadingAfterSomethingWasDoneLater(t *testing.T) {
	t.Parallel()
	turn := keptOf([]web.Event{words("I hold.", false)})
	turn.Unchanged, turn.After = true, []string{"Marshal sees no change in the folder."}
	var accepted atomic.Bool
	updates := make(chan string, 1)
	needs := (&pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, known: true}).needs()
	needs.Conversation.Remarked = func(context.Context) <-chan string { return updates }
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		now := turn
		if accepted.Load() {
			now.After = append(slices.Clone(turn.After), "The work was accepted into main.")
		}
		return []web.Turn{now}, nil
	}
	_, p := openWith(t, needs)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.unchanged", true)
	b, draw := drawn(t, p)
	b.says(consoleLead, nothingChanged)

	accepted.Store(true)
	updates <- "kept-1"
	p.shows("thread.turns.0.after.1", "The work was accepted into main.")
	draw()
	b.says(consoleLead, nothingWaits)
}

// What really waits is said first.
func TestTheHeadingSaysWhatWaitsBeforeWhatDidNotChange(t *testing.T) {
	t.Parallel()
	turn := keptOf([]web.Event{words("I hold.", false)})
	turn.Unchanged = true
	needs := (&pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, known: true}).needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) { return []web.Turn{turn}, nil }
	needs.Memory.Waiting = func() ([]web.Candidate, error) {
		return []web.Candidate{{Memory: web.Memory{ID: "m", Title: "Port"}}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("places.memory.waiting.0.id", "m")
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.unchanged", true)
	b, _ := drawn(t, p)
	b.says(consoleLead, "One memory waits for your word.")
}

// Also what waits without asking a question, such as finished work.
func TestTheHeadingCountsFinishedWorkBeforeWhatDidNotChange(t *testing.T) {
	t.Parallel()
	turn := keptOf([]web.Event{words("I hold.", false)})
	turn.Unchanged = true
	needs := (&pairs{lead: web.Voice{Engine: "claude", Model: "opus"}, known: true}).needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) { return []web.Turn{turn}, nil }
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "r", Task: web.Task{Title: "Shop"}, State: web.RunFinished}}, nil
		},
		Accept: func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil },
	}
	_, p := openWith(t, needs)
	p.shows("waits.0.id", "r")
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.unchanged", true)
	b, _ := drawn(t, p)
	b.says(consoleLead, "One thing waits for your word.")
}
