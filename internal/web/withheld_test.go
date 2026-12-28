package web_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

const noLongerTold = "This part is no longer told to engines."

// forgetful is a project with one memory and one kept conversation. From a Forget on, what
// was said there before is withheld.
type forgetful struct {
	forgot  kept[bool]
	changes chan struct{}
}

func (g *forgetful) needs() web.Needs {
	needs := newOutside().needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		said := func(id, text string, withheld bool) web.Turn {
			return web.Turn{ID: id, Text: text, Withheld: withheld, Engine: "claude", Model: "opus", State: web.TurnFinished, Reply: []web.Part{{Text: "Reply to " + text}}}
		}
		one := said("1", "The port is 80.", g.forgot.get())
		one.Second = &web.Turn{Engine: "codex", Model: "gpt", State: web.TurnFinished, Reply: []web.Part{{Text: "I agree."}}}
		return []web.Turn{one, said("2", "Hello again.", false)}, nil
	}
	needs.Memory = web.MemoryNeeds{
		Waiting: func() ([]web.Candidate, error) { return nil, nil },
		Search: func(string) ([]web.Memory, error) {
			if g.forgot.get() {
				return nil, nil
			}
			return []web.Memory{{ID: "m1", Title: "Port", Body: "80", Kind: web.MemoryFact}}, nil
		},
		Forget: func(string, string, time.Time) error { g.forgot.set(true); return nil },
		Changed: func(ctx context.Context) <-chan struct{} {
			out := make(chan struct{})
			go func() {
				defer close(out)
				for {
					select {
					case <-ctx.Done():
						return
					case <-g.changes:
						out <- struct{}{}
					}
				}
			}()
			return out
		},
	}
	return needs
}

// marks are the words beside each message of the user, and how often the mark stands in the
// whole conversation.
const marks = `[...document.querySelectorAll("#console-thread .ct-prompt").map(n => n.querySelector(".ct-withheld:not([hidden])")?.textContent || "-"),
	document.querySelector("#console-thread").textContent.split("no longer told").length - 1].join("|")`

// After a Forget the words stay in the open conversation, with one mark beside each turn
// that engines are no longer told, whichever window it was clicked in.
func TestForgottenTurnsAreMarked(t *testing.T) {
	for name, forget := range map[string]func(*forgetful, *page){
		"on this page": func(_ *forgetful, p *page) { p.says(p.do("memory", "delete", fields{"id": "m1"}), "done") },
		"in another window": func(g *forgetful, _ *page) {
			g.forgot.set(true)
			g.changes <- struct{}{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := &forgetful{changes: make(chan struct{})}
			_, p := openWith(t, g.needs())
			p.shows("places.memory.ready", true)
			p.tell(fields{"action": "resume", "target": "kept-1"})
			b, draw := drawn(t, p)
			b.says(marks, "-|-|0")
			forget(g, p)
			p.shows("thread.turns.0.withheld", true)
			draw()
			b.says(marks, noLongerTold+"|-|1")
			b.says(`document.querySelector("#console-thread").textContent`, "The port is 80.", "Reply to The port is 80.", "I agree.", "Hello again.")
			b.calm()

			// It is there from the first moment when the conversation is opened again.
			again, _ := drawn(t, p)
			again.says(marks, noLongerTold+"|-|1")
		})
	}
}

// A conversation whose reply is on its way stays in this window while another one is open.
// Its turns are marked too.
func TestForgottenBesideARunningReply(t *testing.T) {
	g := &forgetful{changes: make(chan struct{})}
	_, p := openWith(t, g.needs())
	p.shows("places.memory.ready", true)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.tell(fields{"action": "send", "text": "wait"})
	p.shows("console.run", "working")
	p.tell(fields{"action": "new"})
	p.shows("thread.turns.0", nil)
	p.says(p.do("memory", "delete", fields{"id": "m1"}), "done")
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.2.prompt", "wait")
	p.shows("thread.turns.0.withheld", true)
	p.tell(fields{"action": "stop"})
}

// The earlier messages that the page has loaded before the Forget are marked as well.
func TestForgottenEarlierMessagesAreMarked(t *testing.T) {
	g := &forgetful{changes: make(chan struct{})}
	needs := g.needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		all := make([]web.Turn, 40)
		for i := range all {
			all[i] = web.Turn{ID: strconv.Itoa(i + 1), Text: "Message " + strconv.Itoa(i+1), Withheld: g.forgot.get(), Engine: "claude", State: web.TurnFinished, Reply: []web.Part{{Text: "Yes."}}}
		}
		return all, nil
	}
	_, p := openWith(t, needs)
	p.shows("places.memory.ready", true)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	b, draw := drawn(t, p)
	b.run(`press(document.querySelector("#console-shell"), "Load earlier messages")`)
	draw()
	marked := `[document.querySelectorAll("#console-thread .ct-prompt").length, document.querySelectorAll("#console-thread .ct-withheld").length].join()`
	b.says(marked, "40,0")
	p.says(p.do("memory", "delete", fields{"id": "m1"}), "done")
	p.shows("thread.turns.0.withheld", true)
	draw()
	b.says(marked, "40,40")
	b.calm()
}

// A message whose reply ran while something was forgotten gets the mark with the end of the
// reply: until then nobody says that it is withheld.
func TestForgottenDuringAReplyIsMarkedAtItsEnd(t *testing.T) {
	g := &forgetful{changes: make(chan struct{})}
	needs := g.needs()
	open := needs.Conversation.Open
	var ended kept[bool]
	needs.Conversation.Open = func(id string) ([]web.Turn, error) {
		turns, err := open(id)
		last := web.Turn{ID: "3", Text: "wait", Engine: "claude", State: web.TurnRunning}
		if ended.get() {
			last.State, last.Withheld = web.TurnStopped, g.forgot.get()
		}
		return append(turns, last), err
	}
	send := needs.Conversation.Send
	needs.Conversation.Send = func(ctx context.Context, m web.Message) <-chan web.Event {
		out := make(chan web.Event)
		go func() {
			defer close(out)
			for e := range send(ctx, m) {
				if e.Kind == web.Finished {
					ended.set(true)
				}
				out <- e
			}
		}()
		return out
	}
	first := true
	inner := needs.Conversation.Open
	needs.Conversation.Open = func(id string) ([]web.Turn, error) {
		turns, err := inner(id)
		if first { // before the message was sent
			first, turns = false, turns[:2]
		}
		return turns, err
	}
	_, p := openWith(t, needs)
	p.shows("places.memory.ready", true)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.tell(fields{"action": "send", "text": "wait"})
	p.shows("console.run", "working")
	p.says(p.do("memory", "delete", fields{"id": "m1"}), "done")
	p.shows("thread.turns.0.withheld", true)
	if board := p.json("GET", "/api/board", nil); at(board, "thread.turns.2.withheld") != nil {
		t.Error("the running message is marked already")
	}
	p.tell(fields{"action": "stop"})
	p.shows("thread.turns.2.withheld", true)
}
