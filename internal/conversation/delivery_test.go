package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRemovedAdviserKeepsItsOwnMessage(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	events, id, second := d.begun(t, h, "one")
	_, err := h.Queue(Message{Conversation: id, Who: SeatSecond, Text: "review"})
	must(t, err)
	alone(t, h, id, SeatLead)
	if got := texts(t, h, id); got != "review*" {
		t.Fatalf("after removal: %q", got)
	}
	second.reply("done")
	d.speaks(t, "lead a", 1, "done")
	rest(t, events)
	all := rest(t, h.Take(context.Background(), Message{Conversation: id, Who: SeatSecond, Text: "second only"}))
	if all[len(all)-1].Kind != Failed || len(d.sent) != 2 {
		t.Fatalf("unexpected dispatch: %+v", all)
	}
}

func TestSendNowKeepsThePermissionMode(t *testing.T) {
	s := newStage()
	var modes []string
	s.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		modes = append(modes, c.PermissionMode)
		return c.PermissionMode, nil
	}
	s.Modes = func(handle Session) Modes { return Modes{Now: handle.(string)} }
	s.Add = func(context.Context, Session, EngineMessage) error { t.Error("added to writable session"); return nil }
	h := connected(Needs{Engine: s.Engine, Store: memoryStore()})
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", PermissionMode: "write"})
	id := until(t, events, Progress)[0].Conversation
	eventually(t, "first send", func() bool { return len(s.received()) == 1 })
	next, err := h.Queue(Message{Conversation: id, Text: "two", PermissionMode: "read"})
	must(t, err)
	if err = h.SendNow(id, next); err != errNotAdds {
		t.Fatal(err)
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	eventually(t, "independent turn", func() bool { return len(s.received()) == 2 })
	s.ends <- Event{Kind: Finished}
	free(t, h, id)
	if !slices.Equal(modes, []string{"write", "read"}) {
		t.Fatal(modes)
	}
}

func TestStopWhileAddingOrAfterRefusal(t *testing.T) {
	for _, during := range []bool{true, false} {
		s := newStage()
		adding, refuse := make(chan struct{}), make(chan struct{})
		s.Add = func(context.Context, Session, EngineMessage) error {
			close(adding)
			<-refuse
			return errors.New("refused")
		}
		h := connected(Needs{Engine: s.Engine, Store: memoryStore()})
		events := h.Take(context.Background(), Message{Text: "one"})
		first := until(t, events, Progress)[0]
		id := first.Conversation
		eventually(t, "first send", func() bool { return len(s.received()) == 1 })
		q, err := h.Queue(Message{Conversation: id, Text: "two"})
		must(t, err)
		done := make(chan error, 1)
		go func() { done <- h.SendNow(id, q) }()
		<-adding
		if during {
			h.StopTurn(id, first.Turn)
		}
		close(refuse)
		<-done
		if !during {
			h.StopTurn(id, first.Turn)
		}
		rest(t, events)
		h.Close()
		if got := texts(t, h, id); got != "two*" || len(s.received()) != 1 {
			t.Fatalf("during %v: %q", during, got)
		}
	}
}

func TestStopHoldsEvenWhenSavingFails(t *testing.T) {
	s, store := newStage(), memoryStore()
	save := store.Save
	store.Save = func(r Record) error {
		if r.Kind == "waiting" && strings.Contains(string(r.Data), `"held":true`) {
			return errors.New("full")
		}
		return save(r)
	}
	h := connected(Needs{Engine: s.Engine, Store: store})
	events := h.Take(context.Background(), Message{Text: "one"})
	first := until(t, events, Progress)[0]
	id := first.Conversation
	eventually(t, "first send", func() bool { return len(s.received()) == 1 })
	_, err := h.Queue(Message{Conversation: id, Text: "two"})
	must(t, err)
	h.StopTurn(id, first.Turn)
	all := rest(t, events)
	h.Close()
	if texts(t, h, id) != "two*" || !slices.ContainsFunc(all, func(e Event) bool { return e.Kind == Note && strings.Contains(e.Text, "saved") }) {
		t.Fatalf("stop: %+v", all)
	}
}

func TestSaveBeforeSendingAndReportBothFailures(t *testing.T) {
	for _, failAt := range []int{1, 2} {
		store := memoryStore()
		save := store.Save
		writes, sent := 0, 0
		store.Save = func(r Record) error {
			if r.Kind == "turn" {
				writes++
				if writes == failAt {
					return errors.New("full")
				}
			}
			return save(r)
		}
		engine := scripted(Event{Kind: Failed, Text: "Disconnected."})
		send := engine.Send
		engine.Send = func(ctx context.Context, s Session, m EngineMessage) <-chan Event { sent++; return send(ctx, s, m) }
		h := connected(Needs{Engine: engine, Store: store})
		all := rest(t, h.Take(context.Background(), Message{Text: "one"}))
		h.Close()
		last := all[len(all)-1]
		if sent != failAt-1 || last.Kind != Failed || !strings.Contains(last.Text, "saved") || failAt == 2 && !strings.Contains(last.Text, "Disconnected.") {
			t.Fatalf("write %d, sent %d: %+v", failAt, sent, last)
		}
	}
}

func TestAdditionSurvivesBeforeAndAfterTurnSave(t *testing.T) {
	s, store := newStage(), memoryStore()
	s.Add = func(context.Context, Session, EngineMessage) error { return nil }
	remove := store.Delete
	store.Delete = func(kind, key string) error {
		if turns, _ := store.List("turn"); len(turns) > 0 && strings.Contains(string(turns[0].Data), `"added":`) {
			return errors.New("full")
		}
		return remove(kind, key)
	}
	needs := Needs{Engine: s.Engine, Store: store}
	h := New()
	h.every = time.Hour
	needs.ReplayFor = allowHistory
	h.Connect(needs)
	events := h.Take(context.Background(), Message{Text: "one"})
	id := until(t, events, Progress)[0].Conversation
	eventually(t, "first send", func() bool { return len(s.received()) == 1 })
	q, err := h.Queue(Message{Conversation: id, Text: "two"})
	must(t, err)
	must(t, h.SendNow(id, q))
	until(t, events, AddedToTurn)
	before := connected(needs)
	if got := texts(t, before, id); got != "two*" {
		t.Errorf("before save: %q", got)
	}
	before.Close()
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	h.Close()
	after := connected(needs)
	defer after.Close()
	if got := texts(t, after, id); got != "" || last(t, after, id).Reply[0].Added.ID != q {
		t.Fatalf("after save: %q", got)
	}
}

func TestTakeOverUsesTheAccountOfTheOpenSession(t *testing.T) {
	s := newStage()
	usual := "first"
	var opened []string
	s.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		opened = append(opened, c.Account)
		return c.Account, nil
	}
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(), DefaultAccount: func(string) string { return usual },
		TakeOver: func(_, account string) []OtherEngine {
			if account != "first" {
				t.Errorf("excluded %q", account)
			}
			return []OtherEngine{{ID: "a", Title: "Other account"}}
		}})
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a"})
	eventually(t, "first send", func() bool { return len(s.received()) == 1 })
	usual = "second"
	s.ends <- Event{Kind: Failed, Text: "Full.", Limit: &Limit{}}
	all := until(t, events, Asked)
	q := all[len(all)-1]
	must(t, h.Answer(q.Conversation, q.Question.ID, "engine:a"))
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	if !slices.Equal(opened, []string{"first", "second"}) || last(t, h, q.Conversation).Account != "second" {
		t.Fatal(opened)
	}
}

func TestWaitingEditChecksOriginalText(t *testing.T) {
	h := connected(Needs{Store: memoryStore()})
	defer h.Close()
	q, err := h.wait(Message{Conversation: "c", Text: "first"}, false, false)
	must(t, err)
	must(t, h.EditWaiting("c", q, "first", "second"))
	if h.EditWaiting("c", q, "first", "stale") == nil || texts(t, h, "c") != "second" {
		t.Fatal("a stale edit replaced the correction")
	}
}

func TestUnconfirmedDeliveryStaysHeld(t *testing.T) {
	s := newStage()
	s.Add = func(context.Context, Session, EngineMessage) error { return ErrUnconfirmed }
	h := connected(Needs{Engine: s.Engine, Store: memoryStore()})
	events := h.Take(context.Background(), Message{Text: "one"})
	id := until(t, events, Progress)[0].Conversation
	eventually(t, "first send", func() bool { return len(s.received()) == 1 })
	q, err := h.Queue(Message{Conversation: id, Text: "two"})
	must(t, err)
	if err = h.SendNow(id, q); err != ErrUnconfirmed {
		t.Errorf("delivery: %v", err)
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	h.Close()
	if texts(t, h, id) != "two*" {
		t.Fatal("uncertain message was released")
	}
}

func TestQueuedMessageWaitsForItsHeading(t *testing.T) {
	store := memoryStore()
	save := store.Save
	store.Save = func(r Record) error {
		var heading struct{ Turns []string }
		if r.Kind == "conversation" && json.Unmarshal(r.Data, &heading) == nil && len(heading.Turns) == 2 {
			return errors.New("full")
		}
		return save(r)
	}
	told := make(chan string, 1)
	h := connected(Needs{Engine: scripted(Event{Kind: Finished}), Store: store, Tell: func(text string) { told <- text }})
	defer h.Close()
	id := rest(t, h.Take(context.Background(), Message{Text: "one"}))[0].Conversation
	q, err := h.Queue(Message{Conversation: id, Text: "two"})
	must(t, err)
	free(t, h, id)
	if texts(t, h, id) != "two*" || len(told) != 1 || last(t, h, id).ID == q {
		t.Fatal("message lost before its heading was saved")
	}
}

func TestSendNowWithEngineDefaultMode(t *testing.T) {
	s := newStage()
	s.Modes = func(Session) Modes { return Modes{Now: "read"} }
	var added string
	s.Add = func(_ context.Context, _ Session, m EngineMessage) error {
		_, added, _ = strings.Cut(m.Text, "The user's message:\n\n")
		return nil
	}
	h := connected(Needs{Engine: s.Engine, Store: memoryStore()})
	defer h.Close()
	events := h.Take(context.Background(), Message{Engine: "a", Text: "one"})
	id := until(t, events, Progress)[0].Conversation
	eventually(t, "first send", func() bool { return len(s.received()) == 1 })
	next, err := h.Queue(Message{Conversation: id, Text: "two"})
	must(t, err)
	must(t, h.SendNow(id, next))
	if added != "two" || texts(t, h, id) != "" {
		t.Fatalf("added %q, waiting %q", added, texts(t, h, id))
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
}

func TestStopTurnRejectsAnEarlierTurn(t *testing.T) {
	s := newStage()
	h := connected(Needs{Engine: s.Engine, Store: memoryStore()})
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "one"})
	first := until(t, events, Progress)[0]
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	id := first.Conversation
	events = h.Take(context.Background(), Message{Conversation: id, Text: "two"})
	current := until(t, events, Progress)[0]
	eventually(t, "second send", func() bool { return len(s.received()) == 2 })
	_, err := h.Queue(Message{Conversation: id, Text: "three"})
	must(t, err)
	if h.StopTurn(id, first.Turn) || h.StopTurn(id, "") || texts(t, h, id) != "three" {
		t.Fatal("an old or missing turn stopped the new reply or held its queue")
	}
	if !h.StopTurn(id, current.Turn) {
		t.Fatal("current turn refused")
	}
	all := rest(t, events)
	if !all[len(all)-1].Stopped || texts(t, h, id) != "three*" || h.StopTurn(id, current.Turn) {
		t.Fatal("expected a stopped turn and a held message")
	}
}

func TestSendNowWaitsAfterSilentModeChange(t *testing.T) {
	d := newDuo()
	d.StartMode = nil
	d.Engine.Add = func(context.Context, Session, EngineMessage) error {
		t.Error("added after permissions changed")
		return nil
	}
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(context.Background(), Message{Engine: "a", Text: "one"})
	id := until(t, events, Progress)[0].Conversation
	_, lead := d.got(t, "lead a", 1)
	d.mu.Lock()
	lead.mode = "auto"
	d.mu.Unlock()
	next, err := h.Queue(Message{Conversation: id, Text: "two"})
	must(t, err)
	if err := h.SendNow(id, next); err != errNotAdds || texts(t, h, id) != "two" {
		t.Fatalf("expected the message to wait, got %v", err)
	}
}
