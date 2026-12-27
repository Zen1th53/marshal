package conversation

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestOldPermissionsExpireBeforeTakeover(t *testing.T) {
	d := newDuo()
	d.TakeOver = func(string, string) []OtherEngine { return []OtherEngine{{ID: "b", Title: "B"}} }
	h := connected(d.Needs)
	defer h.Close()
	stream := h.Take(context.Background(), Message{Engine: "a", Text: "start"})
	_, a := d.got(t, "lead a", 1)
	ask := func(s *seat, text string) Event {
		s.says <- Event{Kind: Asked, Question: Question{ID: "same", Text: text, Choices: []Choice{{ID: "yes"}, {ID: "no", No: true}}}}
		all := until(t, stream, Asked)
		return all[len(all)-1]
	}
	old := ask(a, "Read?")
	id := old.Conversation
	a.says <- Event{Kind: Failed, Text: "Limit reached.", Limit: &Limit{}}
	all := until(t, stream, Asked)
	must(t, h.Answer(id, all[len(all)-1].Question.ID, "engine:b"))
	_, b := d.got(t, "lead b", 1)
	if h.Answer(id, old.Question.ID, "yes") == nil {
		t.Error("old request reached replacement session")
	}
	current := ask(b, "Write?")
	if h.Answer(id, old.Question.ID, "yes") == nil {
		t.Error("old click authorized new request")
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- h.Answer(id, current.Question.ID, "no") }()
	}
	first, second := <-done, <-done
	if (first == nil) == (second == nil) {
		t.Error("expected a single answer")
	}
	b.reply("done")
	rest(t, stream)
	r := last(t, h, id).Reply
	if len(d.answers) != 1 || d.answers[0] != "lead b same=no" || r[0].Question.Answer != "" || r[2].Question.Answer != "no" {
		t.Errorf("wrong permissions: %v", d.answers)
	}
	stream = h.Take(context.Background(), Message{Conversation: id, Text: "next"})
	_, b = d.got(t, "lead b", 2)
	next := ask(b, "Write again?")
	if h.Answer(id, current.Question.ID, "yes") == nil || h.Answer(id, next.Question.ID, "no") != nil {
		t.Error("reused permission across turns")
	}
	b.reply("done")
	rest(t, stream)
}

func TestRequestedModeMustMatchLiveMode(t *testing.T) {
	e := scripted(Event{Kind: Finished})
	e.Modes = func(Session) Modes { return Modes{Now: "write"} }
	sent := false
	send := e.Send
	e.Send = func(c context.Context, s Session, m EngineMessage) <-chan Event { sent = true; return send(c, s, m) }
	h := connected(Needs{Engine: e, Store: memoryStore()})
	defer h.Close()
	all := rest(t, h.Take(context.Background(), Message{Text: "read", Engine: "a", PermissionMode: "read"}))
	end := all[len(all)-1]
	if sent || end.Kind != Failed || !strings.Contains(end.Text, "permission mode") {
		t.Errorf("sent=%v, end=%s", sent, end.Text)
	}
}

func TestDefaultAccountCannotMakeLeadItsOwnAdviser(t *testing.T) {
	d := newDuo()
	d.DefaultAccount = func(string) string { return "main" }
	h := connected(d.Needs)
	defer h.Close()
	m := Message{Text: "review", Engine: "a", Model: "one", Second: &Voice{Engine: "a", Model: "one"}, Who: SeatSecond}
	m, _, err := h.settle(m, true)
	must(t, err)
	if _, err = h.seated(m, true); err == nil {
		t.Error("same account and model got both roles")
	}
}

func TestQueueRefusalDuringVoiceChangeHoldsPreviousRecipient(t *testing.T) {
	s := newStage()
	store := memoryStore()
	save := store.Save
	refuse := false
	store.Save = func(r Record) error {
		if r.Kind == "waiting" && refuse {
			return errors.New("disk")
		}
		return save(r)
	}
	h := connected(Needs{Store: store, Engine: s.Engine})
	defer h.Close()
	stream := h.Take(context.Background(), Message{Engine: "a", Text: "first"})
	first := until(t, stream, Progress)[0]
	id := first.Conversation
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	_, err := h.Queue(Message{Conversation: id, Engine: "a", Text: "next"})
	must(t, err)
	refuse = true
	if h.SetVoices(id, Voice{Engine: "b"}, nil) == nil {
		t.Error("failed queue update was hidden")
	}
	refuse = false
	if got := texts(t, h, id); got != "next*" {
		t.Errorf("still eligible for old engine: %s", got)
	}
	h.StopTurn(id, first.Turn)
	rest(t, stream)
}

func TestStaleSendNowCannotRepeatTheActiveMessage(t *testing.T) {
	s := newStage()
	s.Add = func(context.Context, Session, EngineMessage) error { t.Error("duplicate addition"); return nil }
	h := connected(Needs{Store: memoryStore(), Engine: s.Engine})
	defer h.Close()
	stream := h.Take(context.Background(), Message{Text: "one"})
	id := until(t, stream, Progress)[0].Conversation
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	q, err := h.Queue(Message{Conversation: id, Text: "two"})
	must(t, err)
	s.ends <- Event{Kind: Finished}
	rest(t, stream)
	eventually(t, "next", func() bool { return len(s.received()) == 2 })
	if h.SendNow(id, q) == nil {
		t.Fatal("sent twice")
	}
	h.StopTurn(id, last(t, h, id).ID)
	free(t, h, id)
}

func TestTakeoverMustBeSavedBeforeTheNextSend(t *testing.T) {
	d := newDuo()
	d.TakeOver = func(string, string) []OtherEngine { return []OtherEngine{{ID: "b", Title: "B"}} }
	save := d.Store.Save
	d.Store.Save = func(r Record) error {
		if r.Kind == "turn" && strings.Contains(string(r.Data), `"engine":"b"`) {
			return errors.New("disk")
		}
		return save(r)
	}
	send := d.Engine.Send
	d.Engine.Send = func(ctx context.Context, s Session, m EngineMessage) <-chan Event {
		if s.(*seat).Engine == "b" {
			t.Error("sent without saving the recipient")
			return scripted(Event{Kind: Finished}).Send(ctx, s, m)
		}
		return send(ctx, s, m)
	}
	h := connected(d.Needs)
	defer h.Close()
	stream := h.Take(context.Background(), Message{Engine: "a", Text: "one"})
	_, a := d.got(t, "lead a", 1)
	a.says <- Event{Kind: Failed, Text: "Limit reached.", Limit: &Limit{}}
	all := until(t, stream, Asked)
	q := all[len(all)-1]
	must(t, h.Answer(q.Conversation, q.Question.ID, "engine:b"))
	all = rest(t, stream)
	if end := all[len(all)-1]; end.Kind != Failed || !strings.Contains(end.Text, "saved") {
		t.Fatal(end.Text)
	}
}

func TestAnswerFollowsTheQuestionAfterAnotherWindowChangesModels(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	stream := h.Take(context.Background(), Message{Engine: "a", Text: "start"})
	_, a := d.got(t, "lead a", 1)
	a.says <- planOf("read only")
	all := until(t, stream, Asked)
	id := all[0].Conversation
	must(t, h.SetVoices(id, Voice{Engine: "b"}, nil))
	must(t, h.AnswerWith(id, all[len(all)-1].Question.ID, "n", "private explanation"))
	a.reply("ok")
	rest(t, stream)
	eventually(t, "answer sent", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return len(d.sent) == 2 })
	d.mu.Lock()
	got := d.sent[1]
	d.mu.Unlock()
	if !strings.HasPrefix(got, "lead a ") || !strings.Contains(got, "private explanation") {
		t.Errorf("wrong recipient: %s", got)
	}
}

func TestWithdrawnPermissionDoesNotCloseTheOtherCard(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	stream := h.Take(context.Background(), Message{Text: "start", Engine: "a"})
	_, a := d.got(t, "lead a", 1)
	a.says <- planOf("first")
	a.says <- planOf("second")
	one := until(t, stream, Asked)
	two := until(t, stream, Asked)
	first := one[len(one)-1]
	second := two[len(two)-1]
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	window := h.Watch(ctx)
	for _, kind := range []NewsKind{NewsStarted, NewsAsked, NewsAsked} {
		if n := watchNext(t, window); n.Kind != kind {
			t.Fatal(n.Kind)
		}
	}
	a.says <- Event{Kind: Withdrawn, Question: Question{ID: "p first"}}
	a.says <- Event{Kind: TextPiece, Text: "after"}
	events := until(t, stream, TextPiece)
	if events[0].Kind != Withdrawn || events[0].Question.ID != first.Question.ID {
		t.Error("withdrawal did not reach the window")
	}
	if n := watchNext(t, window); n.Kind != NewsWithdrawn || n.Question.ID != first.Question.ID || n.Turn != first.Turn || n.Conversation != first.Conversation {
		t.Fatalf("wrong withdrawal: %+v", n)
	}
	late := h.Watch(ctx)
	if start, card := watchNext(t, late), watchNext(t, late); start.Kind != NewsStarted || card.Kind != NewsAsked || card.Question.ID != second.Question.ID {
		t.Fatalf("wrong card after withdrawal: %+v", card)
	}
	if err := h.Answer(first.Conversation, first.Question.ID, "y"); err == nil || err.Error() != "This question is no longer open." {
		t.Error("withdrawn approval reached engine")
	}
	must(t, h.Answer(second.Conversation, second.Question.ID, "n"))
	a.reply("ok")
	rest(t, stream)
	if len(d.answers) != 1 || d.answers[0] != "lead a p second=n" {
		t.Error(d.answers)
	}
}
