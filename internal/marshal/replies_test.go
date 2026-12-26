package marshal

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// A message that is written during a reply waits, both windows show it, and it goes out
// by itself.
func TestMessageWaitsForTheReply(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Please ask")
	f = p.until("the question", asks)
	p.say(f, "Then the second")
	f = p.until("the waiting message", func(f frame) bool { return asks(f) && strings.Contains(f.raw, "Then the second") })
	list, err := r.conversation.Conversations()
	if err != nil || len(list) != 1 {
		t.Fatalf("not one conversation: %+v %v", list, err)
	}
	waits, err := r.needsOfTerminal(nil).Queue.List(t.Context(), list[0].ID)
	if err != nil || len(waits) != 1 || waits[0].Text != "Then the second" {
		t.Fatalf("the terminal window does not show it: %+v %v", waits, err)
	}
	p.decide(f, "Yes", "")
	f = p.until("both replies", ended(2))
	if f.Thread.Turns[1].Prompt != "Then the second" {
		t.Fatalf("not the waiting message: %+v", f.Thread)
	}
}

// Words that go with a No reach the engine.
func TestNoWithWords(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Please ask")
	next(t, engine.got)
	p.decide(p.until("the question", asks), "No", "Use the other file")
	if m := next(t, engine.got); !strings.Contains(m.Text, "Use the other file") {
		t.Fatalf("the engine does not get the words: %q", m.Text)
	}
}

// After a restart the engine goes on with its own session, a pinned conversation is
// still the first, and what a command printed can be read.
func TestKeptOverARestart(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, engine := begin(t, folder, state)
	p, f := startPage(t, r)
	p.say(f, "The first matter")
	f = p.until("the reply", complete)
	if o := next(t, engine.opened); o.Resume != "" || o.Services {
		t.Fatalf("not a new session without the account's services: %+v", o)
	}
	first := p.conversation(f, "sessions", "").Sessions[0].ID
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "pin", "target": first, "value": "on", "request": "pin"})
	p.conversation(f, "new", "")
	f = p.until("an empty conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	next(t, engine.got)
	p.say(f, "The second matter")
	f = p.until("the reply", complete)
	if m := next(t, engine.got); !strings.Contains(m.Text, "The first matter") {
		t.Fatalf("a new conversation does not know the last one: %q", m.Text)
	}
	r.close()

	r, engine = begin(t, folder, state)
	defer r.close()
	p, f = startPage(t, r)
	list := p.conversation(f, "sessions", "").Sessions
	found, err := r.needsOfTerminal(nil).Conversations(t.Context(), "matter")
	if err != nil || len(found) != 2 || found[0].Pinned == found[1].Pinned {
		t.Fatalf("the found ones do not say which is pinned: %+v %v", found, err)
	}
	if len(list) != 2 || list[0].Title != "The first matter" || !list[0].Pinned || list[1].Pinned {
		t.Fatalf("the pinned one is not the first: %+v", list)
	}
	p.conversation(f, "resume", list[0].ID)
	f = p.until("the kept turn", complete)
	if first := f.Thread.Turns[0].Blocks[0]; first.Kind != "thought" || first.Text != "Hm" {
		t.Fatalf("what the engine thought is not kept: %+v", f.Thread.Turns[0].Blocks)
	}
	for _, b := range f.Thread.Turns[0].Blocks {
		if got := p.get("/api/conversation/output?conversation=" + f.Conversation.ID + "&block=" + b.ID); b.State != "" && b.Kind != "text" && b.Kind != "thought" && !strings.Contains(got, "three lines of notes") {
			t.Fatalf("not what it printed: %+v %s", b, got)
		}
	}
	p.say(f, "Go on")
	p.until("the reply", ended(2))
	if o := next(t, engine.opened); o.Resume != "kept-1" {
		t.Fatalf("the engine does not go on with its session: %+v", o)
	}
}

// stepping is an engine that tells its list, that it tries again and that a command is
// quiet, before it says the rest.
type stepping struct {
	*playedEngine
	goOn chan struct{}
}

func (s stepping) Send(ctx context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		if m.Steps {
			out <- engines.Event{Kind: engines.KindTodo, Todo: []engines.TodoStep{{Text: "Look", State: engines.Done}, {Text: "Change", State: engines.Waiting}}}
			out <- engines.Event{Kind: engines.KindRetry, Retry: "The service is busy. It tries again."}
			<-s.goOn
			out <- engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{ID: "1", Title: "make all", State: engines.Started}}
			out <- engines.Event{Kind: engines.KindQuiet, Quiet: engines.Quiet{Activity: "1", Title: "make all", For: 2 * time.Minute}}
			<-s.goOn
		}
		for e := range s.playedEngine.Send(ctx, to, m) {
			out <- e
		}
	}()
	return out
}

// The list, the retry and the quiet command are shown and end nothing: the reply goes on.
func TestStepsDoNotEndTheReply(t *testing.T) {
	alone(t)
	engine := stepping{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{})}
	r := beginWith(t, engine, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Begin")
	p.until("the list and why it tries again", rawHas("The service is busy. It tries again.", `"Change"`))
	engine.goOn <- struct{}{}
	p.until("the quiet command", rawHas("This command has printed nothing for", "make all"))
	engine.goOn <- struct{}{}
	f = p.until("the reply", complete)
	if said(f) != "All done." || strings.Contains(f.raw, "has printed nothing") || strings.Contains(f.raw, "It tries again") {
		t.Fatalf("not only the reply: %+v", f.Thread)
	}

	var kinds []terminal.EventKind
	go func() { engine.goOn <- struct{}{}; engine.goOn <- struct{}{} }()
	for e := range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "Again"}) {
		kinds = append(kinds, e.Kind)
		if e.Kind == terminal.ToDo && (len(e.Steps) != 2 || e.Steps[1].Text != "Change") {
			t.Fatalf("not the list: %+v", e)
		}
	}
	has := map[terminal.EventKind]bool{}
	for _, k := range kinds {
		has[k] = true
	}
	if !has[terminal.ToDo] || !has[terminal.Retry] || !has[terminal.Quiet] || kinds[len(kinds)-1] != terminal.Finished {
		t.Fatalf("not in the terminal window: %v", kinds)
	}
}

// The engine's own list stands with its reply in the terminal after a restart too.
func TestToDoAfterARestartInTheTerminal(t *testing.T) {
	alone(t)
	folder, state := t.TempDir(), t.TempDir()
	engine := stepping{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{}, 2)}
	engine.goOn <- struct{}{}
	engine.goOn <- struct{}{}
	r, id := beginWith(t, engine, folder, state), ""
	for e := range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "Begin"}) {
		id = e.Conversation
	}
	r.close()

	r = beginWith(t, engine, folder, state)
	defer r.close()
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), id)
	if err != nil || len(past) != 2 {
		t.Fatalf("not the conversation: %+v %v", past, err)
	}
	if want := []terminal.ToDoStep{{Text: "Look", State: terminal.ActivityDone}, {Text: "Change"}}; !slices.Equal(past[1].Steps, want) {
		t.Fatalf("not the list: %+v", past[1].Steps)
	}
}

// A No is an answer: more of the reply follows, it ends well, and it is kept so.
func TestNoGoesOnAndIsKept(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, _ := begin(t, folder, state)
	p, f := startPage(t, r)
	p.say(f, "Please ask")
	f = p.until("the question", func(f frame) bool { return f.Decision != nil })
	no := f.Decision.Choices[1]
	p.act(f, "choice:"+no.ID+"/"+no.Value, map[string]any{"action": "decide", "choice": no.ID, "value": no.Value})
	f = p.until("the end of the reply and its lines in the journal", func(f frame) bool { return ended(1)(f) && len(f.Activity) == 2 })
	if said(f) != "You chose n.All done." {
		t.Fatalf("nothing followed the No: %+v", f.Thread)
	}
	if f.Activity[1].Text != "A turn with Claude Code started." || !strings.HasPrefix(f.Activity[0].Text, "The turn finished after ") {
		t.Fatalf("not the lines of this turn: %+v", f.Activity)
	}
	r.close()

	r, _ = begin(t, folder, state)
	defer r.close()
	all, err := r.conversations()
	if err != nil || len(all) != 1 {
		t.Fatalf("not kept: %+v %v", all, err)
	}
	turns, err := r.turns(all[0].ID)
	if err != nil || len(turns) != 1 || turns[0].State != "finished" || turns[0].Failure != "" || turns[0].Facts.ContextUsed != 250 {
		t.Fatalf("not kept as finished: %+v %v", turns, err)
	}
}

// An opened step shows what it changed, now and later, in both windows.
func TestStepShowsItsChange(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "change it")
	f, turn := p.both("the reply", 1)
	at := slices.IndexFunc(turn.Blocks, func(b shownBlock) bool { return b.Kind == "tool_use" })
	if at < 0 {
		t.Fatalf("no step: %+v", turn)
	}
	if got := p.get("/api/conversation/output?conversation=" + f.Conversation.ID + "&block=" + turn.Blocks[at].ID); !strings.Contains(got, "+ new line") {
		t.Fatalf("not on the page: %s", got)
	}
	all, _ := r.conversation.Conversations()
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), all[0].ID)
	if err != nil || !slices.ContainsFunc(past[1].Pieces, func(x terminal.PastPiece) bool {
		return x.Activity != nil && x.Activity.Change == "- old line\n+ new line"
	}) {
		t.Fatalf("not in the terminal: %+v %v", past, err)
	}
}

// Stop on the page ends a reply that was sent from the terminal window and writes already.
func TestPageStopsAReplyOfTheTerminal(t *testing.T) {
	r, e := beginPlanning(t, t.TempDir(), t.TempDir())
	defer r.close()
	needs := r.needsOfTerminal(nil)
	p, f := startPage(t, r)
	p.say(f, "Begin")
	f = p.until("the first reply", ended(1))
	all, _ := r.conversation.Conversations()
	over := make(chan terminal.Event, 1)
	go func() {
		var last terminal.Event
		for last = range needs.Send(context.Background(), terminal.Message{Conversation: all[0].ID, Text: "Go on for ever"}) {
		}
		over <- last
	}()
	next(t, e.begun)
	f = p.until("its text on the page", func(f frame) bool {
		return len(f.Thread.Turns) == 2 && f.Thread.Turns[1].State == "streaming" && strings.Contains(f.raw, "I begin.")
	})
	p.post("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "stop", "turn": f.Thread.Turns[1].ID, "request": "stop"})
	if last := next(t, over); !last.Stopped {
		t.Fatalf("not stopped: %+v", last)
	}
	p.until("the end on the page", func(f frame) bool { return len(f.Thread.Turns) == 2 && f.Thread.Turns[1].State != "streaming" })
}
