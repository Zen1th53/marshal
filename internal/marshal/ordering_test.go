package marshal

import (
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// afterwards are the lines below the messages of a conversation.
func (w *wood) afterwards(id string) (all []string) {
	w.Helper()
	c, err := w.r.conversation.Open(id)
	if err != nil {
		w.Fatal(err)
	}
	for _, t := range c.Turns {
		all = append(all, t.After...)
	}
	return all
}

// talks are the IDs of the conversations by their first words.
func (w *wood) talks() map[string]string {
	w.Helper()
	all, err := w.r.conversation.Conversations()
	if err != nil {
		w.Fatal(err)
	}
	ids := map[string]string{}
	for _, s := range all {
		c, err := w.r.conversation.Open(s.ID)
		if err != nil || len(c.Turns) == 0 {
			w.Fatal(err)
		}
		ids[c.Turns[0].Text] = s.ID
	}
	return ids
}

// Work that a conversation ordered tells its merge there, wherever the user accepted it: with
// another conversation open on the page, and in the terminal, also after a restart. Only when that
// conversation is deleted does the one get the line in which the user clicked.
func TestMergeIsToldWhereItWasOrdered(t *testing.T) {
	for _, from := range []string{"page", "terminal", "deleted"} {
		t.Run(from, func(t *testing.T) {
			w := keptAsTree(t)
			w.say("Please refund")
			w.p.decide(w.p.until("the question", asks), "Grow this branch", "")
			k := w.run("the work", "Give refunds", finished)
			w.p.until("the reply", ended(1))
			w.p.conversation(w.p.shows("the page", func(f frame) bool { return f.Conversation.ID != "" }), "new", "")
			w.p.shows("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
			w.say("Hello")
			w.p.until("the other reply", ended(1))
			ids := w.talks()
			ordered, other := ids["Please refund"], ids["Hello"]
			if len(ids) != 2 || ordered == "" || other == "" {
				t.Fatalf("%v", ids)
			}
			w.restart()
			k = w.run("the work after a restart", "Give refunds", finished)
			at := ordered
			if from == "deleted" {
				at = other
				if err := w.r.conversation.Delete(ordered); err != nil {
					t.Fatal(err)
				}
			}
			line := "The work of “" + k.Task.Title + "” was accepted into main."
			if from == "terminal" {
				glass := w.r.needsOfTerminal(nil).Work
				runs, err := glass.Runs()
				i := slices.IndexFunc(runs, func(r terminal.Run) bool { return r.ID == k.ID })
				if err != nil || i < 0 || runs[i].Conversation != ordered {
					t.Fatalf("the terminal does not know who ordered it: %+v %v", runs, err)
				}
				if _, err := glass.Accept(t.Context(), k.ID, runs[i].Decision, runs[i].Conversation); err != nil {
					t.Fatal(err)
				}
			} else if got := w.p.ask("/api/do", map[string]any{"section": "work", "action": "accept", "id": k.ID, "decision": k.Decision, "conversation": other}); got["status"] != "done" {
				t.Fatalf("%v", got)
			}
			w.run("the merged work", "Give refunds", func(k web.Run) bool { return k.State == web.RunAccepted })
			if got := w.afterwards(at); !slices.Equal(got, []string{line}) {
				t.Fatalf("where it was ordered: %q", got)
			}
			if at != other && len(w.afterwards(other)) != 0 {
				t.Fatalf("in the other conversation: %q", w.afterwards(other))
			}
			f := w.p.shows("the page", func(f frame) bool { return f.Conversation.ID != "" })
			w.p.conversation(f, "resume", at)
			w.p.shows("the line on the page", func(f frame) bool {
				return slices.ContainsFunc(remarks(f), func(below []string) bool { return slices.Equal(below, []string{line}) })
			})
		})
	}
}

// An engine that wants to merge with its tool merges nothing: the user is asked for the click, and
// only what the user has accepted is told, once in the conversation that ordered it, also after a
// restart.
func TestEngineMergesOnlyWithAClick(t *testing.T) {
	w := keptAsTree(t)
	w.say("Please refund")
	w.p.decide(w.p.until("the question", asks), "Grow this branch", "")
	k := w.run("the work", "Give refunds", finished)
	w.p.until("the reply", ended(1))
	if got := w.askTools("marshal-work", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"work_merge","arguments":{"run":"`+k.ID+`"}}}`); !strings.Contains(got, "Choose Accept in Tasks") {
		t.Fatal(got)
	}
	k = w.run("the waiting work", "Give refunds", finished)
	if strings.Contains(w.read("refunds/index.js"), "const refunds") {
		t.Fatal("merged without a click")
	}
	if why := w.accept(k); why != "" {
		t.Fatal(why)
	}
	w.run("the merged work", "Give refunds", func(k web.Run) bool { return k.State == web.RunAccepted })
	line := "The work of “" + k.Task.Title + "” was accepted into main."
	below := func(f frame) bool {
		return slices.ContainsFunc(remarks(f), func(below []string) bool { return slices.Equal(below, []string{line}) })
	}
	w.p.shows("the line on the page", below)
	w.restart()
	if got := w.afterwards(w.talks()["Please refund"]); !slices.Equal(got, []string{line}) {
		t.Fatalf("after a restart: %q", got)
	}
}
