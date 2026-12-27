package conversation

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMissingReplayPermission(t *testing.T) {
	s := newStage()
	h := New()
	h.Connect(Needs{Engine: s.Engine, Store: memoryStore(), KnownFor: func(string, string) string { return "private title" }})
	defer h.Close()
	id := ""
	for _, engine := range []string{"a", "b"} {
		events := h.Take(t.Context(), Message{Conversation: id, Engine: engine, Text: map[string]string{"a": "private turn", "b": "next"}[engine]})
		s.ends <- Event{Kind: Finished}
		id = rest(t, events)[0].Conversation
	}
	if strings.Contains(s.full[1], "private") || !strings.HasSuffix(s.full[1], "next") {
		t.Fatal(s.full[1])
	}
}

func TestReplayCopyAndHandover(t *testing.T) {
	d := newDuo()
	denied := ""
	d.ReplayFor = func(engine string) Replay {
		return Replay{Revision: "current", Allow: func(ids []string, _ time.Time, texts ...string) bool {
			return engine == "a" || len(ids) > 0 && !slices.Contains(ids, denied)
		}}
	}
	d.KnownFor = func(string, string) string { return "private title" }
	d.Work = func() string { return "private work" }
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "a", Text: "private original", Before: []Said{{User: "private import"}}})
	_, s := d.got(t, "lead a", 1)
	s.reply("echo in another wording")
	first := rest(t, events)[0]
	denied = first.Turn
	events = h.Take(t.Context(), Message{Conversation: first.Conversation, Text: "unrelated"})
	s.reply("allowed")
	rest(t, events)
	copy, err := h.Copy(first.Conversation, "")
	must(t, err)
	for i, id := range []string{copy.ID, first.Conversation} {
		events = h.Take(t.Context(), Message{Conversation: id, Engine: "b", Text: "next", About: "private summary"})
		text, s := d.got(t, "lead b", i+1)
		s.reply("done")
		if !slices.ContainsFunc(rest(t, events), func(event Event) bool {
			return event.Kind == Note && event.Text == "Another engine goes on here after A."
		}) {
			t.Error("missing handover notice for filtered history")
		}
		if strings.Contains(text, "private") || strings.Contains(text, "echo") || !strings.Contains(text, "unrelated") || !strings.Contains(text, "allowed") {
			t.Error(text)
		}
		c, err := h.Open(id)
		must(t, err)
		if c.Turns[0].Text != "private original" || c.Turns[0].ID != denied {
			t.Fatal("lost source")
		}
	}
}

func TestReplayBothSessions(t *testing.T) {
	for _, restart := range []bool{false, true} {
		d := newDuo()
		revision := "before"
		d.ReplayFor = func(engine string) Replay {
			return Replay{Revision: revision, Allow: func(ids []string, _ time.Time, texts ...string) bool {
				return revision == "before" || len(ids) > 0 && !strings.Contains(texts[1], "private")
			}}
		}
		d.KnownForSecond = func(string, string) string { return "private title" }
		h := connected(d.Needs)
		id := ""
		var previous [2]*seat
		for n, msg := range []string{"public", "source", "next"} {
			if n == 2 {
				revision = "after"
				if restart {
					h.Close()
					h = connected(d.Needs)
					h.PrepareFor(Message{Conversation: id})
				}
			}
			events := h.Take(t.Context(), Message{Engine: "a", Second: &Voice{Engine: "b"}, Conversation: id, Text: msg})
			for i, place := range []string{"lead a", "second b"} {
				text, s := d.got(t, place, n+1)
				if n == 2 && (previous[i] == s || s.Resume != "" || strings.Contains(text, "private") || strings.Contains(text, "source") || !strings.Contains(text, "public")) {
					t.Errorf("restart %v, %s reused %v resume %q: %s", restart, place, previous[i] == s, s.Resume, text)
				}
				previous[i] = s
				if n == 1 && i == 1 {
					s.reply("private echo")
				} else {
					s.reply("ok")
				}
			}
			id = rest(t, events)[0].Conversation
		}
		h.Close()
	}
}

func TestReplayWaitingMessage(t *testing.T) {
	s := newStage()
	added := false
	s.Add = func(context.Context, Session, EngineMessage) error { added = true; return nil }
	revision := "before"
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(), ReplayFor: func(string) Replay {
		return Replay{Revision: revision, Allow: func(ids []string, _ time.Time, texts ...string) bool {
			return revision == "before" || texts[0] == "next"
		}}
	}})
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "a", Text: "private"})
	first, _ := next(t, events)
	eventually(t, "first send", func() bool { return len(s.received()) == 1 })
	id, err := h.Queue(Message{Conversation: first.Conversation, Text: "next", About: "private context"})
	must(t, err)
	revision = "after"
	if h.SendNow(first.Conversation, id) == nil || added {
		t.Fatal("added to stale session")
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	eventually(t, "fresh send", func() bool { return len(s.received()) == 2 })
	if strings.Contains(s.full[1], "private") || !strings.Contains(s.full[1], "You are the Marshal") {
		t.Fatal(s.full[1])
	}
	s.ends <- Event{Kind: Finished}
}

func TestReplayRetry(t *testing.T) {
	s := newStage()
	store := memoryStore()
	h := connected(Needs{Engine: s.Engine, Store: store})
	first, _ := next(t, h.Take(t.Context(), Message{Engine: "a", Text: "original"}))
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	h.Close()
	h = connected(Needs{Engine: scripted(Event{Kind: Finished}), Store: store, ReplayFor: func(string) Replay {
		return Replay{Revision: "after", Allow: func(ids []string, _ time.Time, texts ...string) bool { return !slices.Contains(ids, first.Turn) }}
	}})
	defer h.Close()
	must(t, h.SendAgain(first.Conversation, first.Turn))
	free(t, h, first.Conversation)
	if got := last(t, h, first.Conversation); got.State != TurnFailed {
		t.Fatal("retried a forbidden turn")
	}
}

func TestReplayLimit(t *testing.T) {
	d := newDuo()
	d.TakeOver = func(string, string) []OtherEngine { return []OtherEngine{{ID: "b", Title: "Other"}} }
	d.ReplayFor = func(engine string) Replay {
		return Replay{Revision: "current", Allow: func(ids []string, _ time.Time, texts ...string) bool {
			return engine != "b" || !strings.Contains(texts[1], "private")
		}}
	}
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "a", Text: "continue"})
	_, s := d.got(t, "lead a", 1)
	s.says <- Event{Kind: TextPiece, Text: "private fragment"}
	s.says <- Event{Kind: Failed, Limit: &Limit{}, Text: "Limit reached."}
	all := until(t, events, Asked)
	must(t, h.Answer(all[0].Conversation, all[len(all)-1].Question.ID, "engine:b"))
	text, s := d.got(t, "lead b", 1)
	s.reply("done")
	rest(t, events)
	if strings.Contains(text, "private") || !strings.HasSuffix(text, "continue") {
		t.Fatal(text)
	}
}

func TestReplayForEngine(t *testing.T) {
	blocked := ""
	engine := scripted(Event{Kind: TextPiece, Text: "reply"}, Event{Kind: Finished})
	var prompts []string
	send := engine.Send
	engine.Send = func(ctx context.Context, s Session, m EngineMessage) <-chan Event {
		prompts = append(prompts, m.Text)
		return send(ctx, s, m)
	}
	h := New()
	id := ""
	h.Connect(Needs{Engine: engine, Store: memoryStore(), ReplayFor: func(string) Replay {
		return Replay{Revision: "current", Allow: func(ids []string, _ time.Time, texts ...string) bool {
			return len(ids) > 0 && !slices.Contains(ids, blocked)
		}}
	}, Previous: func(conversation, engine string) []Said {
		if conversation == id || id == "" {
			return nil
		}
		earlier, err := h.ForEngine(id, engine)
		if err != nil {
			t.Error(err)
		}
		return earlier
	}})
	defer h.Close()
	first := rest(t, h.Take(t.Context(), Message{Engine: "a", Text: "private title"}))[0]
	id = first.Conversation
	rest(t, h.Take(t.Context(), Message{Conversation: id, Text: "public"}))
	for _, drop := range []bool{true, false} {
		if !drop {
			blocked = first.Turn
		}
		words, err := h.ForEngine(id, "worker")
		must(t, err)
		if len(words) == 0 || words[len(words)-1].User != "public" || (len(words) == 2) != drop {
			t.Fatal(words)
		}
		rest(t, h.Take(t.Context(), Message{Engine: "b", Text: "next"}))
		text := prompts[len(prompts)-1]
		if strings.Contains(text, "private") != drop || !strings.Contains(text, "public") {
			t.Fatal(text)
		}
	}
}

func TestReplayChangesDuringOpening(t *testing.T) {
	s := newStage()
	revision := "before"
	s.OpenTelling = func(context.Context, EngineChoice, func(string)) (Session, error) {
		revision = "after"
		return "new", nil
	}
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(), ReplayFor: func(string) Replay {
		current := revision
		return Replay{Revision: current, Allow: func([]string, time.Time, ...string) bool { return current == "before" }}
	}})
	defer h.Close()
	events := h.Take(t.Context(), Message{Text: "next", Before: []Said{{User: "private"}}})
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	if strings.Contains(s.full[0], "private") {
		t.Fatal("used stale permission after opening")
	}
}

func TestReplayStoredContext(t *testing.T) {
	h := connected(Needs{Store: memoryStore(), Engine: scripted(Event{Kind: Finished}), ReplayFor: func(engine string) Replay {
		return Replay{Revision: "current", Allow: func(ids []string, _ time.Time, texts ...string) bool { return engine == "a" || len(ids) > 0 }}
	}})
	defer h.Close()
	first := rest(t, h.Take(t.Context(), Message{Text: "public", Engine: "a", About: "private summary"}))[0]
	words, err := h.ForEngine(first.Conversation, "b")
	must(t, err)
	if len(words) != 1 || words[0].User != "public" {
		t.Fatal(words)
	}
}

func TestReplayForwardedAdvice(t *testing.T) {
	d := newDuo()
	blocked := ""
	d.ReplayFor = func(string) Replay {
		return Replay{Revision: "current", Allow: func(ids []string, _ time.Time, texts ...string) bool { return !slices.Contains(ids, blocked) }}
	}
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "a", Text: "advice", Second: &Voice{Engine: "b"}, Who: SeatSecond})
	_, s := d.got(t, "second b", 1)
	s.reply("private advice")
	first := rest(t, events)[0]
	blocked = first.Turn
	h.Close()
	d.Engine.Send = scripted(Event{Kind: Finished}).Send
	h = connected(d.Needs)
	defer h.Close()
	events = h.Take(t.Context(), Message{Conversation: first.Conversation, Text: "review private advice", Who: SeatLead})
	all := rest(t, events)
	if all[len(all)-1].Kind != Failed {
		t.Fatal("forwarded denied advice")
	}
}

func TestReplayDerivedCopy(t *testing.T) {
	blocked := ""
	h := connected(Needs{Store: memoryStore(), Engine: scripted(Event{Kind: Finished}), ReplayFor: func(string) Replay {
		return Replay{Revision: "active", Allow: func(ids []string, _ time.Time, texts ...string) bool { return !slices.Contains(ids, blocked) }}
	}})
	defer h.Close()
	first := rest(t, h.Take(t.Context(), Message{Text: "original"}))[0]
	next := rest(t, h.Take(t.Context(), Message{Conversation: first.Conversation, Sources: []string{first.Turn}, Text: "translation"}))[0]
	rest(t, h.Take(t.Context(), Message{Conversation: first.Conversation, Sources: []string{next.Turn}, Text: "another wording"}))
	copy, err := h.Copy(first.Conversation, "")
	must(t, err)
	must(t, h.Delete(first.Conversation))
	blocked = first.Turn
	words, err := h.ForEngine(copy.ID, "worker")
	must(t, err)
	if len(words) != 0 {
		t.Fatal(words)
	}
}

func TestReplayAddition(t *testing.T) {
	s := newStage()
	s.Add = func(context.Context, Session, EngineMessage) error { return nil }
	blocked := ""
	h := connected(Needs{Store: memoryStore(), Engine: s.Engine, ReplayFor: func(string) Replay {
		return Replay{Revision: "active", Allow: func(ids []string, _ time.Time, texts ...string) bool { return !slices.Contains(ids, blocked) }}
	}})
	defer h.Close()
	events := h.Take(t.Context(), Message{Text: "first"})
	first, _ := next(t, events)
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	id, err := h.Queue(Message{Conversation: first.Conversation, Text: "private addition"})
	must(t, err)
	must(t, h.SendNow(first.Conversation, id))
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	blocked = id
	words, err := h.ForEngine(first.Conversation, "worker")
	must(t, err)
	if len(words) != 0 {
		t.Fatal(words)
	}
}

func TestReplayRevisionAtDispatch(t *testing.T) {
	s := newStage()
	s.Key = func(Session) string { return "saved" }
	s.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		if c.Resume != "" && c.ReplayRevision != "unchanged" {
			t.Error("resume without permission revision")
		}
		return "session", nil
	}
	send := s.Send
	s.Send = func(ctx context.Context, session Session, m EngineMessage) <-chan Event {
		if m.ReplayRevision != "unchanged" {
			t.Error("send without permission revision")
		}
		return send(ctx, session, m)
	}
	s.Add = func(_ context.Context, _ Session, m EngineMessage) error {
		if m.ReplayRevision != "unchanged" {
			t.Error("addition without permission revision")
		}
		return nil
	}
	store := memoryStore()
	id := ""
	for n := range 2 {
		h := connected(Needs{Engine: s.Engine, Store: store})
		events := h.Take(t.Context(), Message{Engine: "a", Text: "next", Conversation: id})
		first, _ := next(t, events)
		id = first.Conversation
		eventually(t, "sent", func() bool { return len(s.received()) == n+1 })
		item, err := h.Queue(Message{Conversation: id, Text: "extra"})
		must(t, err)
		must(t, h.SendNow(id, item))
		s.ends <- Event{Kind: Finished}
		rest(t, events)
		h.Close()
	}
}

func TestReplayOldestSource(t *testing.T) {
	var original string
	var sent time.Time
	h := connected(Needs{Store: memoryStore(), Engine: scripted(Event{Kind: Finished}), ReplayFor: func(engine string) Replay {
		return Replay{Revision: "active", Allow: func(ids []string, oldest time.Time, texts ...string) bool {
			return engine != "worker" || len(ids) == 2 && slices.Contains(ids, original) && oldest.Equal(sent)
		}}
	}})
	defer h.Close()
	first := rest(t, h.Take(t.Context(), Message{Text: "original", Engine: "a"}))[0]
	original = first.Turn
	sent = last(t, h, first.Conversation).Facts.Sent
	rest(t, h.Take(t.Context(), Message{Conversation: first.Conversation, Sources: []string{original}, Text: "later version"}))
	words, err := h.ForEngine(first.Conversation, "worker")
	must(t, err)
	if len(words) != 1 || words[0].User != "later version" || !words[0].Oldest.Equal(sent) {
		t.Fatal(words)
	}
}

func TestReplayNewQueueAfterCutoff(t *testing.T) {
	cutoff := time.Now()
	h := connected(Needs{Store: memoryStore(), Engine: scripted(Event{Kind: Finished}), ReplayFor: func(string) Replay {
		return Replay{Revision: "after", Allow: func(ids []string, oldest time.Time, texts ...string) bool { return oldest.After(cutoff) }}
	}})
	defer h.Close()
	first := rest(t, h.Take(t.Context(), Message{Engine: "a", Text: "first"}))[0]
	id, err := h.Queue(Message{Conversation: first.Conversation, Text: "fresh"})
	must(t, err)
	free(t, h, first.Conversation)
	if got := last(t, h, first.Conversation); got.ID != id || got.State != TurnFinished {
		t.Fatal("fresh queue was withheld")
	}
}

func TestReplayWholePlan(t *testing.T) {
	d := newDuo()
	d.TakeOver = func(string, string) []OtherEngine { return []OtherEngine{{ID: "b", Title: "Other"}} }
	d.ReplayFor = func(engine string) Replay {
		return Replay{Revision: "current", Allow: func(_ []string, _ time.Time, texts ...string) bool {
			return engine == "a" || !strings.Contains(texts[1], "warehouse code")
		}}
	}
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "a", Text: "Plan the move"})
	_, s := d.got(t, "lead a", 1)
	padding := strings.Repeat("Check stock. ", 600)
	s.says <- planOf(padding + "warehouse code" + padding + "Private destination")
	ask := until(t, events, Asked)
	id := ask[0].Conversation
	must(t, h.Answer(id, ask[len(ask)-1].Question.ID, "y"))
	s.says <- Event{Kind: Failed, Limit: &Limit{}, Text: "Limit reached."}
	ask = until(t, events, Asked)
	must(t, h.Answer(id, ask[len(ask)-1].Question.ID, "engine:b"))
	text, s := d.got(t, "lead b", 1)
	s.reply("Moved.")
	rest(t, events)
	if strings.Contains(text, "Private destination") {
		t.Error("the takeover included a denied plan")
	}

	events = h.Take(t.Context(), Message{Conversation: id, Text: "What next?", Second: &Voice{Engine: "c"}})
	_, lead := d.got(t, "lead b", 2)
	text, second := d.got(t, "second c", 1)
	lead.reply("Done.")
	second.reply("Done.")
	rest(t, events)
	if strings.Contains(text, "Plan the move") || strings.Contains(text, "Private destination") || !strings.Contains(text, "What next?") {
		t.Error("the new adviser did not receive just the allowed message")
	}
}

func afterForget(string) Replay {
	return Replay{Revision: "after", Allow: func(ids []string, _ time.Time, _ ...string) bool {
		return len(ids) > 0 && !slices.Contains(ids, "forgotten")
	}}
}

func TestPickedPartAfterForget(t *testing.T) {
	d := newDuo()
	d.ReplayFor = afterForget
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "a", Second: &Voice{Engine: "b"}, Text: "Explain this part", About: "Routes incoming orders", AboutName: "Router"})
	for _, place := range []string{"lead a", "second b"} {
		text, s := d.got(t, place, 1)
		if !strings.Contains(text, "Routes incoming orders") {
			t.Errorf("%s missed the selected part", place)
		}
		s.reply("ok")
	}
	rest(t, events)
}

func TestAddedPartAfterForget(t *testing.T) {
	s := newStage()
	var added string
	s.Add = func(_ context.Context, _ Session, m EngineMessage) error { added = m.Text; return nil }
	h := connected(Needs{Store: memoryStore(), Engine: s.Engine, ReplayFor: replaySince(time.Now())})
	defer h.Close()
	events := h.Take(t.Context(), Message{Text: "first"})
	first, _ := next(t, events)
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	id, err := h.Queue(Message{Conversation: first.Conversation, Text: "Explain this too", About: "Validates orders", AboutName: "Validator"})
	must(t, err)
	must(t, h.SendNow(first.Conversation, id))
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	words, err := h.ForEngine(first.Conversation, "worker")
	must(t, err)
	if len(words) != 1 || !strings.Contains(words[0].Reply, "Explain this too") {
		t.Fatalf("missing addition after cutoff: %v", words)
	}
	if !strings.Contains(added, "Validates orders") {
		t.Fatal("added message lost its selection")
	}
}

func TestProjectContextAfterForget(t *testing.T) {
	d := newDuo()
	d.ReplayFor = func(engine string) Replay {
		p := afterForget(engine)
		p.AllowText = func(text string) bool { return !strings.Contains(text, "forgotten") }
		return p
	}
	d.KnownFor = func(string, string) string { return "Keep invoices" }
	d.KnownForSecond = d.KnownFor
	d.Work = func() string { return "Checking orders" }
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Origin: &Origin{Engine: "a", Session: "old", Title: "Order history"}, Second: &Voice{Engine: "b"}, Text: "What next?"})
	for _, place := range []string{"lead a", "second b"} {
		text, s := d.got(t, place, 1)
		if s.Resume != "" {
			t.Error("reopened a session from before Forget")
		}
		for _, want := range []string{"Keep invoices", "Checking orders", "Order history"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missed %s", place, want)
			}
		}
		s.reply("ok")
	}
	rest(t, events)
}

func replaySince(cutoff time.Time) func(string) Replay {
	return func(string) Replay {
		return Replay{Revision: "after", Allow: func(ids []string, oldest time.Time, _ ...string) bool {
			return len(ids) > 0 && oldest.After(cutoff)
		}}
	}
}

func TestRetryAfterCutoff(t *testing.T) {
	s := newStage()
	n := Needs{Engine: s.Engine, Store: memoryStore(), ReplayFor: replaySince(time.Now())}
	h := connected(n)
	first, _ := next(t, h.Take(t.Context(), Message{Engine: "a", Text: "Finish this"}))
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	h.Close()
	n.Engine = scripted(Event{Kind: Finished})
	h = connected(n)
	defer h.Close()
	must(t, h.SendAgain(first.Conversation, first.Turn))
	free(t, h, first.Conversation)
	if got := last(t, h, first.Conversation); got.State != TurnFinished {
		t.Fatalf("retry failed: %s", got.Failure)
	}
}

func TestContinueAfterCutoff(t *testing.T) {
	d := newDuo()
	d.ReplayFor = replaySince(time.Now())
	d.TakeOver = func(string, string) []OtherEngine { return []OtherEngine{{ID: "b", Title: "Other"}} }
	send := scripted(Event{Kind: Finished}).Send
	d.Engine.Send = func(ctx context.Context, s Session, m EngineMessage) <-chan Event {
		if s.(*seat).Engine == "a" {
			return scripted(Event{Kind: TextPiece, Text: "Stock counted"}, Event{Kind: Failed, Limit: &Limit{}, Text: "Limit reached."}).Send(ctx, s, m)
		}
		if !strings.Contains(m.Text, "Stock counted") {
			t.Error("lost partial reply")
		}
		return send(ctx, s, m)
	}
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "a", Text: "Check orders"})
	all := until(t, events, Asked)
	must(t, h.Answer(all[0].Conversation, all[len(all)-1].Question.ID, "engine:b"))
	all = rest(t, events)
	if end := all[len(all)-1]; end.Kind != Finished {
		t.Fatal(end.Text)
	}
}

func TestFreshQueueAfterForget(t *testing.T) {
	for _, now := range []bool{true, false} {
		t.Run(map[bool]string{true: "add", false: "wait"}[now], func(t *testing.T) {
			s := newStage()
			s.ends = make(chan Event, 2)
			s.Add = func(context.Context, Session, EngineMessage) error { return nil }
			h := connected(Needs{Store: memoryStore(), Engine: s.Engine, ReplayFor: func(string) Replay {
				p := afterForget("")
				p.Allow = func(ids []string, _ time.Time, texts ...string) bool {
					return len(ids) > 0 && !strings.Contains(texts[0], "price")
				}
				return p
			}})
			defer h.Close()
			events := h.Take(t.Context(), Message{Text: "first"})
			first, _ := next(t, events)
			eventually(t, "sent", func() bool { return len(s.received()) == 1 })
			id, err := h.Queue(Message{Conversation: first.Conversation, Text: "Where does the tea price go?"})
			must(t, err)
			if now {
				must(t, h.SendNow(first.Conversation, id))
			}
			s.ends <- Event{Kind: Finished}
			rest(t, events)
			if now {
				return
			}
			s.ends <- Event{Kind: Finished}
			eventually(t, "queue drained", func() bool {
				got := last(t, h, first.Conversation)
				return got.ID == id && got.State != TurnRunning
			})
			if got := last(t, h, first.Conversation); got.ID != id || got.State != TurnFinished {
				t.Errorf("queued message failed: %s", got.Failure)
			}
		})
	}
}

func TestWithheldHistoryNotice(t *testing.T) {
	d := newDuo()
	d.Engine.Send = scripted(Event{Kind: Finished}).Send
	n := d.Needs
	h := connected(n)
	first := rest(t, h.Take(t.Context(), Message{Text: "Original", Engine: "a"}))[0]
	h.Close()
	n.ReplayFor = replaySince(time.Now())
	h = connected(n)
	defer h.Close()
	rest(t, h.Take(t.Context(), Message{Conversation: first.Conversation, Text: "Next", Second: &Voice{Engine: "b"}}))
	turn := last(t, h, first.Conversation)
	if turn.State != TurnFinished || turn.SecondReply == nil || turn.SecondReply.State != TurnFinished {
		t.Fatal("both voices must answer")
	}
	for _, notes := range [][]string{turn.Notes, turn.SecondReply.Notes} {
		if !slices.Contains(notes, "Marshal left out 1 earlier message to protect your privacy.") {
			t.Errorf("missing notice: %v", notes)
		}
	}
}

func TestRetryExplainsForget(t *testing.T) {
	s := newStage()
	n := Needs{Engine: s.Engine, Store: memoryStore()}
	h := connected(n)
	first, _ := next(t, h.Take(t.Context(), Message{Engine: "a", Text: "Finish this"}))
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	h.Close()
	n.Engine = scripted(Event{Kind: Finished})
	n.ReplayFor = replaySince(time.Now())
	h = connected(n)
	defer h.Close()
	must(t, h.SendAgain(first.Conversation, first.Turn))
	free(t, h, first.Conversation)
	got := last(t, h, first.Conversation)
	if got.State != TurnFailed {
		t.Fatal("sent a message from before Forget")
	}
	contains(t, got.Failure, "forgot", "new message")
}

func TestWaitingMessageSentAfterForget(t *testing.T) {
	s := newStage()
	s.ends = make(chan Event, 1)
	allowed := allowHistory
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(), ReplayFor: func(engine string) Replay {
		return allowed(engine)
	}})
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "a", Text: "Before"})
	first, _ := next(t, events)
	eventually(t, "first send", func() bool { return len(s.received()) == 1 })
	id, err := h.Queue(Message{Conversation: first.Conversation, Text: "Check the stock"})
	must(t, err)
	allowed = replaySince(time.Now())
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	eventually(t, "second send", func() bool { return len(s.received()) == 2 })
	news := h.Watch(t.Context())
	s.ends <- Event{Kind: Failed, Limit: &Limit{}, Text: "Limit reached."}
	for {
		n := watchNext(t, news)
		if n.Kind == NewsAsked {
			must(t, h.Answer(first.Conversation, n.Question.ID, "now"))
			break
		}
	}
	s.ends <- Event{Kind: Finished}
	free(t, h, first.Conversation)
	if got := last(t, h, first.Conversation); got.ID != id || got.State != TurnFinished {
		t.Fatalf("retry failed: %s", got.Failure)
	}
	history, err := h.ForEngine(first.Conversation, "b")
	must(t, err)
	if len(history) != 1 || history[0].Turn != id {
		t.Fatalf("expected only the message sent after Forget, got %v", history)
	}
}
