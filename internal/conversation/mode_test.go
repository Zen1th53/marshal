package conversation

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestPermissionModeStaysWithTheConversation(t *testing.T) {
	var opened, set []string // engine:mode of each session, and each change of an open one
	var refuse error
	var says []Event
	sent := 0
	engine := scripted()
	engine.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		opened = append(opened, c.Engine+":"+c.PermissionMode)
		return "s", nil
	}
	engine.SetMode = func(_ context.Context, _ Session, mode string) error {
		set = append(set, mode)
		return refuse
	}
	engine.Send = func(context.Context, Session, EngineMessage) <-chan Event {
		sent++
		out := make(chan Event, len(says)+1)
		for _, ev := range says {
			out <- ev
		}
		out <- Event{Kind: Finished}
		close(out)
		return out
	}
	needs := Needs{Engine: engine, Store: memoryStore(),
		Start: func() EngineChoice { return EngineChoice{Engine: "claude"} },
		StartMode: func(engine string) (string, error) {
			if engine == "broken" {
				return "", errors.New("The settings could not be read.")
			}
			return map[string]string{"codex": "read-only"}[engine], nil
		},
	}
	h := connected(needs)
	id := ""
	// say sends a message and returns the modes the windows were told, and the last event.
	say := func(m Message) (modes []string, last Event) {
		t.Helper()
		m.Conversation, m.Text = id, "Go"
		for _, ev := range rest(t, h.Take(context.Background(), m)) {
			if ev.Kind == ModeChanged {
				modes = append(modes, ev.PermissionMode)
			}
			last, id = ev, ev.Conversation
		}
		return modes, last
	}
	// expect looks at what happened since it was called last, and at the saved mode.
	expect := func(wantOpened, wantSet []string, wantSent int, saved string) {
		t.Helper()
		c, err := h.Open(id)
		if err != nil {
			t.Fatal(err)
		}
		got := c.Turns[len(c.Turns)-1].PermissionMode
		if !reflect.DeepEqual(opened, wantOpened) || !reflect.DeepEqual(set, wantSet) || sent != wantSent || got != saved {
			t.Fatalf("opened %q, set %q, sent %d, saved %q", opened, set, sent, got)
		}
		opened, set, sent = nil, nil, 0
	}

	say(Message{}) // nothing chosen: the engine's own start mode
	expect([]string{"claude:"}, nil, 1, "")
	say(Message{PermissionMode: "plan"}) // the open session is changed
	expect(nil, []string{"plan"}, 1, "plan")

	// The engine leaves the mode by itself: the windows hear it and it stays.
	says = []Event{{Kind: ModeChanged}, {Kind: ModeChanged, PermissionMode: "acceptEdits"}}
	if modes, _ := say(Message{}); !reflect.DeepEqual(modes, []string{"acceptEdits"}) {
		t.Fatalf("the windows were told %q", modes)
	}
	says = nil
	say(Message{})
	expect(nil, nil, 2, "acceptEdits")

	// A mode that cannot be set: nothing is sent, and the next message sets it.
	refuse = &Failure{Text: "Not now.", Button: &Button{Title: "Help", Address: "https://example.org/"}}
	if _, last := say(Message{PermissionMode: "default"}); last.Kind != Failed || last.Text != "Not now." || last.Button == nil {
		t.Fatalf("a refused mode: %+v", last)
	}
	expect(nil, []string{"default"}, 0, "default")
	refuse = nil
	say(Message{PermissionMode: "acceptEdits"}) // what it was in before: nobody knows whether it still is
	expect(nil, []string{"acceptEdits"}, 1, "acceptEdits")

	// After two refusals in a row the next message gets a new session in that mode.
	refuse = errors.New("Not now.")
	say(Message{PermissionMode: "plan"})
	say(Message{})
	say(Message{})
	expect([]string{"claude:plan"}, []string{"plan", "plan"}, 1, "plan")
	refuse = nil

	h.Close()
	h = connected(needs) // Marshal is started again
	say(Message{Model: "opus"})
	expect([]string{"claude:plan"}, nil, 1, "plan")
	say(Message{Engine: "codex"}) // no mode goes over to another engine
	expect([]string{"codex:read-only"}, nil, 1, "read-only")

	if _, last := say(Message{Engine: "broken"}); last.Kind != Failed || last.Text != "The settings could not be read." {
		t.Fatalf("an unknown start mode: %+v", last)
	}
	expect(nil, nil, 0, "")

	// Without SetMode another mode opens another session.
	h.Close()
	needs.Engine.SetMode = nil
	h = connected(needs)
	say(Message{Engine: "codex"})
	say(Message{PermissionMode: "auto"})
	expect([]string{"codex:read-only", "codex:auto"}, nil, 2, "auto")
}

// When the mode to start in cannot be told, nothing is sent in a wrong one, and
// the new conversation is there to go on with.
func TestUnknownStartModeIsAskedForAgain(t *testing.T) {
	var opened []EngineChoice
	engine := scripted(Event{Kind: Finished})
	engine.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		opened = append(opened, c)
		return "s", nil
	}
	for _, named := range []string{"", "default"} {
		opened = nil
		unread := errors.New("The settings could not be read.")
		h := connected(Needs{Engine: engine, Store: memoryStore(),
			StartMode: func(string) (string, error) { return "plan", unread }})
		all := rest(t, h.Take(context.Background(), Message{Text: "Go", Engine: "claude", Model: "opus"}))
		last := all[len(all)-1]
		id := last.Conversation
		c, err := h.Open(id)
		if last.Kind != Failed || last.Text != unread.Error() || len(opened) != 0 || err != nil ||
			len(c.Turns) != 1 || c.Turns[0].Text != "Go" || c.Turns[0].State != TurnFailed || c.Turns[0].PermissionMode != "" {
			t.Fatalf("last %+v, opened %+v, saved %+v %v", last, opened, c, err)
		}
		want := "default"
		if named == "" {
			unread, want = nil, "plan"
		}
		all = rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "Again", PermissionMode: named}))
		if last = all[len(all)-1]; last.Kind != Finished || len(opened) != 1 || opened[0].PermissionMode != want || opened[0].Model != "opus" {
			t.Fatalf("the next message: %+v, opened %+v", last, opened)
		}
	}
}

func TestSilentModeChangeBetweenReplies(t *testing.T) {
	for _, requested := range []string{"read", ""} {
		e := scripted(Event{Kind: Finished})
		mode := "read"
		e.Modes = func(Session) Modes { return Modes{Now: mode} }
		e.SetMode = func(_ context.Context, _ Session, next string) error {
			mode = next
			return nil
		}
		var sent []string
		send := e.Send
		e.Send = func(ctx context.Context, s Session, m EngineMessage) <-chan Event {
			sent = append(sent, mode)
			return send(ctx, s, m)
		}
		h := connected(Needs{Engine: e, Store: memoryStore()})
		first := rest(t, h.Take(context.Background(), Message{Engine: "a", Text: "one", PermissionMode: requested}))
		mode = "write"
		rest(t, h.Take(context.Background(), Message{Conversation: first[0].Conversation, Text: "two"}))
		h.Close()
		if !reflect.DeepEqual(sent, []string{"read", "read"}) {
			t.Errorf("requested %q, sent in %q", requested, sent)
		}
	}
}

func TestAdviserRetryKeepsLeadMode(t *testing.T) {
	d := newDuo()
	// The lead starts in Auto without a click. A resumed adviser starts in Plan.
	d.StartMode = nil
	d.Engine.Reads = func(string) Reading { return Reading{Modes: d.modes, Holds: true} }
	open := d.Engine.OpenTelling
	d.Engine.OpenTelling = func(ctx context.Context, c EngineChoice, tell func(string)) (Session, error) {
		if c.PermissionMode == "" && !c.Advises {
			c.PermissionMode = "auto"
		}
		return open(ctx, c, tell)
	}
	h := connected(d.Needs)
	events := h.Take(t.Context(), Message{
		Text:   "What is our gate code word, and who keeps it? Say where you know it from.",
		Engine: "claude", Model: "haiku",
		Second: &Voice{Engine: "claude", Model: "sonnet"},
	})
	d.speaks(t, "second claude", 1, "I do")
	d.speaks(t, "lead claude", 1, "I don't know the gate code word or who keeps it.")
	first := rest(t, events)[0]
	must(t, h.changeLast(first.Conversation, func(t *Turn) error { // only the adviser was cut off
		sideBySide(t)
		t.SecondReply.State, t.SecondReply.CutOff, t.SecondReply.EndedByMarshal = TurnStopped, true, true
		return nil
	}))
	h.Close()

	h = connected(d.Needs)
	defer h.Close()
	id := first.Conversation
	if got := last(t, h, id).PermissionMode; got != "auto" {
		t.Errorf("before retry: %q", got)
	}
	must(t, h.SendAgain(id, first.Turn))
	sent, adviser := d.got(t, "second claude", 2)
	contains(t, sent, "second claude in plan", "Give your advice anew")
	adviser.reply("I have no source for either one.")
	eventually(t, "advice is saved", func() bool {
		now := last(t, h, id)
		return now.ID != first.Turn && now.State == TurnFinished
	})
	c, err := h.Open(id)
	must(t, err)
	if got := c.GoesOn.PermissionMode; got != "auto" {
		t.Errorf("after adviser retry: %q", got)
	}
	events = h.Take(t.Context(), Message{Engine: "claude", Model: "haiku", Text: "Remember this fact."})
	sent, next := d.got(t, "lead claude", 2)
	next.reply("I proposed a note.")
	rest(t, events)
	contains(t, sent, "lead claude in auto")
}
