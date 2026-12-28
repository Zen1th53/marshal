package conversation

import (
	"context"
	"strings"
	"testing"
)

func TestCutOffMessageIsSentAgainOnlyByAClick(t *testing.T) {
	s, store := newStage(), memoryStore()
	h := connected(Needs{Engine: s.Engine, Store: store})
	first, _ := next(t, h.Take(context.Background(), Message{Text: "one"}))
	id := first.Conversation
	eventually(t, "the engine has it", func() bool { return len(s.received()) == 1 })
	// Marshal ends here without a word: h is not closed.

	h = connected(Needs{Engine: s.Engine, Store: store})
	c, err := h.Open(id)
	must(t, err)
	if len(c.Turns) != 1 || !c.Turns[0].CutOff || c.Turns[0].State != TurnStopped {
		t.Fatalf("after the crash: %+v", c.Turns)
	}
	must(t, h.SendAgain(id, first.Turn))
	if h.SendAgain(id, first.Turn) == nil {
		t.Fatal("it was sent twice")
	}
	must(t, h.Leave(id, first.Turn)) // a window that did not hear of it takes its question away
	if h.Leave(id, "nowhere") == nil {
		t.Fatal("a turn that is not there was left")
	}
	eventually(t, "it is sent again", func() bool { return len(s.received()) == 2 })
	if got := s.full[1]; !strings.Contains(got, "ended before the reply was complete") || !strings.HasSuffix(got, "one") {
		t.Fatalf("the engine received %q", got)
	}
	if c, err = h.Open(id); err != nil || c.Turns[0].CutOff || c.Turns[1].State != TurnRunning {
		t.Fatalf("while it runs: %+v %v", c.Turns, err)
	}
	s.ends <- Event{Kind: Finished}
	s.ends <- Event{Kind: Finished} // the one of the first Marshal
	h.Close()
}

func TestCopyGoBackAndPin(t *testing.T) {
	engine := scripted(Event{Kind: TextPiece, Text: "Yes."}, Event{Kind: Finished})
	engine.Key = func(Session) string { return "key" }
	var resumed []string
	engine.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		resumed = append(resumed, c.Resume)
		return "s", nil
	}
	h := connected(Needs{Engine: engine, Store: memoryStore()})
	id, turns := "", []string{}
	for _, text := range []string{"one", "two", "three"} {
		all := rest(t, h.Take(context.Background(), Message{Conversation: id, Text: text}))
		id, turns = all[0].Conversation, append(turns, all[0].Turn)
	}
	back, err := h.Copy(id, turns[2])
	must(t, err)
	whole, err := h.Copy(id, "")
	must(t, err)
	c, err := h.Open(back.ID)
	if err != nil || back.Text != "three" || len(c.Turns) != 2 || c.Turns[1].Text != "two" || back.Title != "Copy of one" {
		t.Fatalf("going back: %+v %+v %v", back, c, err)
	}
	if c, _ = h.Open(whole.ID); len(c.Turns) != 3 {
		t.Fatalf("copy: %+v", c)
	}
	rest(t, h.Take(context.Background(), Message{Conversation: back.ID, Text: "other"}))
	if c, _ = h.Open(id); len(c.Turns) != 3 || resumed[1] != "" {
		t.Fatalf("the first conversation was touched: %+v, resumed %q", c, resumed)
	}
	if _, err := h.Copy(id, "nowhere"); err == nil {
		t.Fatal("a copy up to a turn that is not there")
	}

	must(t, h.Pin(id, true))
	list, err := h.Conversations()
	if err != nil || len(list) != 3 || list[0].ID != id || !list[0].Pinned {
		t.Fatalf("list: %+v %v", list, err)
	}
}

// A copy leads to what it was made from, also when nothing stood before the message
// it went back to, and past a conversation that was deleted.
func TestCopySaysWhereItComesFrom(t *testing.T) {
	h := connected(Needs{Engine: scripted(Event{Kind: Finished}), Store: memoryStore()})
	from := func(conversation, want string) {
		t.Helper()
		if got := h.CopiedFrom(conversation); got != want {
			t.Fatalf("copied from %q, not %q", got, want)
		}
	}
	first := rest(t, h.Take(context.Background(), Message{Text: "one"}))[0]
	back, err := h.Copy(first.Conversation, first.Turn)
	must(t, err)
	rest(t, h.Take(context.Background(), Message{Conversation: back.ID, Text: "another"}))
	again, err := h.Copy(back.ID, "")
	must(t, err)
	must(t, h.Rename(again.ID, "The third"))
	from(first.Conversation, "")
	from(back.ID, first.Conversation)
	from(again.ID, back.ID)
	must(t, h.Delete(back.ID))
	from(again.ID, first.Conversation)
	must(t, h.Delete(first.Conversation))
	from(again.ID, "")
	from("nowhere", "")
}

func TestEngineIsToldWorkOnlyWhenItChanged(t *testing.T) {
	var received []string
	engine := scripted(Event{Kind: Finished})
	send := engine.Send
	engine.Send = func(ctx context.Context, s Session, m EngineMessage) <-chan Event {
		received = append(received, m.Text)
		return send(ctx, s, m)
	}
	work := "The build of the parser runs."
	h := connected(Needs{Engine: engine, Store: memoryStore(), Work: func() string { return work }})
	id := ""
	say := func() string {
		id = rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "And?"}))[0].Conversation
		return received[len(received)-1]
	}
	if got := say(); !strings.Contains(got, work) || !strings.Contains(got, "a click on its card") || !strings.Contains(got, "never write one to the user") {
		t.Fatalf("not told: %s", got)
	}
	if got := say(); strings.Contains(got, work) {
		t.Fatalf("told twice: %s", got)
	}
	work = ""
	if got := say(); !strings.Contains(got, "going on any more") {
		t.Fatalf("not told that it is over: %s", got)
	}
	if c, _ := h.Open(id); c.Turns[0].Text != "And?" || c.Turns[0].About != "" {
		t.Fatalf("saved as the user's words: %+v", c.Turns[0])
	}
}

func TestResumedSessionIsNotToldAgain(t *testing.T) {
	var received, resume []string
	engine := scripted(Event{Kind: Finished})
	send := engine.Send
	engine.Send = func(ctx context.Context, s Session, m EngineMessage) <-chan Event {
		received = append(received, m.Text)
		return send(ctx, s, m)
	}
	engine.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		resume = append(resume, c.Resume)
		return c.Resume, nil
	}
	engine.Key = func(Session) string { return "k1" }
	engine.Resumed = func(s Session) bool { return s == "k1" }
	store := memoryStore()
	h := connected(Needs{Engine: engine, Store: store})
	id := rest(t, h.Take(context.Background(), Message{Text: "one", Engine: "a"}))[0].Conversation
	h.Close()
	const rules = "Keep each branch independent."
	h = connected(Needs{Engine: engine, Store: store, TreeProtocol: func() string { return rules }})
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "two"}))
	contains(t, received[1], "change files and run commands yourself", rules)
	if resume[1] != "k1" || strings.Contains(received[1], "You are the Marshal") || strings.Contains(received[1], "The user said:") {
		t.Fatalf("resumed %q, told %q", resume, received[1])
	}
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "three", Engine: "b"}))
	if resume[2] != "" || !strings.Contains(received[2], "The user said:\none") {
		t.Fatalf("resumed %q, told %q", resume, received[2])
	}
}

func TestOldestConversationsMakeRoom(t *testing.T) {
	var told []string
	engine := scripted(Event{Kind: TextPiece, Text: strings.Repeat("x", 3000)}, Event{Kind: Finished})
	h := connected(Needs{Engine: engine, Store: memoryStore(), Tell: func(s string) { told = append(told, s) }})
	h.room = 30_000
	var ids []string
	for _, name := range []string{"first", "second", "third"} {
		id := ""
		for range 3 {
			id = rest(t, h.Take(context.Background(), Message{Conversation: id, Text: name}))[0].Conversation
			h.tidying.Wait() // while room is still made after one reply, the next one makes none
		}
		ids = append(ids, id)
	}
	h.Close()
	count := func(id string) int { c, _ := h.Open(id); return len(c.Turns) }
	if count(ids[0]) != 1 || count(ids[2]) != 3 || len(told) == 0 || !strings.Contains(told[0], `"first"`) {
		t.Fatalf("turns left: %d %d %d, told %q", count(ids[0]), count(ids[1]), count(ids[2]), told)
	}
	list, _ := h.Conversations()
	if last := list[len(list)-1]; last.ID != ids[0] {
		t.Fatalf("list: %+v", list)
	}
}

// Going back does not change what the conversation goes on with, wherever it goes
// back to and also after a restart.
func TestCopyGoesOnWithThePresentSettings(t *testing.T) {
	var opened []EngineChoice
	engine := scripted(Event{Kind: Finished})
	engine.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		opened = append(opened, c)
		return "s", nil
	}
	needs := Needs{Engine: engine, Store: memoryStore(),
		Start:     func() EngineChoice { return EngineChoice{Engine: "claude", Model: "opus"} },
		StartMode: func(string) (string, error) { return "auto", nil }}
	h := connected(needs)
	id, turns := "", []string{}
	for _, m := range []Message{{Text: "one"}, {Text: "two"}, {Text: "three", Model: "haiku", Effort: "high", PermissionMode: "acceptEdits"}} {
		m.Conversation = id
		all := rest(t, h.Take(context.Background(), m))
		id, turns = all[0].Conversation, append(turns, all[0].Turn)
	}
	want := Settings{Engine: "claude", Model: "haiku", Effort: "high", PermissionMode: "acceptEdits"}
	var copies []string
	for _, before := range []string{turns[0], turns[1]} {
		made, err := h.Copy(id, before)
		must(t, err)
		again, err := h.Copy(made.ID, "") // nothing was said in it yet
		must(t, err)
		if made.GoesOn != want || again.GoesOn != want {
			t.Fatalf("a copy goes on with %+v, its copy with %+v", made.GoesOn, again.GoesOn)
		}
		copies = append(copies, made.ID, again.ID)
	}
	h.Close()
	h = connected(needs)
	for _, made := range copies {
		opened = nil
		rest(t, h.Take(context.Background(), Message{Conversation: made, Text: "other"}))
		if len(opened) != 1 || opened[0].Model != "haiku" || opened[0].Effort != "high" || opened[0].PermissionMode != "acceptEdits" {
			t.Fatalf("the copy went on with %+v", opened)
		}
		rest(t, h.Take(context.Background(), Message{Conversation: made, Text: "more", Model: "sonnet"}))
		if c, err := h.Open(made); err != nil || c.GoesOn.Model != "sonnet" {
			t.Fatalf("after a message of its own: %+v %v", c.GoesOn, err)
		}
	}
}

// Whether the user stopped a reply stays known, also when the message was settled
// and in a copy.
func TestAReplyThatMarshalEndedWasNotStoppedByTheUser(t *testing.T) {
	expect := func(h *Head, id string, byMarshal bool) {
		t.Helper()
		c, err := h.Open(id)
		must(t, err)
		if got := c.Turns[0]; got.State != TurnStopped || got.EndedByMarshal != byMarshal {
			t.Fatalf("ended by Marshal should be %v: %+v", byMarshal, got)
		}
	}
	for _, byUser := range []bool{false, true} {
		s := newStage()
		needs := Needs{Engine: s.Engine, Store: memoryStore()}
		h := connected(needs)
		events := h.Take(context.Background(), Message{Text: "one"})
		first, _ := next(t, events)
		id := first.Conversation
		eventually(t, "the engine has it", func() bool { return len(s.received()) == 1 })
		if c, err := h.Open(id); err != nil || c.Turns[0].State != TurnRunning || c.Turns[0].EndedByMarshal {
			t.Fatalf("while it runs: %+v %v", c.Turns, err)
		}
		if !byUser { // what the next Marshal finds after an accident
			killed := connected(needs)
			expect(killed, id, true)
			must(t, killed.Leave(id, first.Turn))
			expect(killed, id, true)
			made, err := killed.Copy(id, "")
			must(t, err)
			expect(killed, made.ID, true)
		}
		if byUser {
			h.StopTurn(id, first.Turn)
		} else {
			go h.Close()
		}
		all := rest(t, events)
		if last := all[len(all)-1]; !last.Stopped || last.EndedByMarshal == byUser {
			t.Fatalf("stopped by the user %v: %+v", byUser, last)
		}
		expect(h, id, !byUser)
		h.Close()
		after := connected(needs)
		cuts, err := after.CutOffs()
		must(t, err)
		if byUser && len(cuts) != 0 || !byUser && (len(cuts) != 1 || cuts[0].Conversation != id) {
			t.Fatalf("stopped by user %v, offered %+v", byUser, cuts)
		}
		after.Close()
	}
}

// The first screen can name what was cut off, and whose reply it was, until it is decided.
func TestCutOffsAreNamed(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	events, id, second := d.begun(t, h, "How?")
	if cuts, err := h.CutOffs(); err != nil || len(cuts) != 0 {
		t.Fatalf("while it runs: %+v %v", cuts, err)
	}
	second.reply("2")
	d.speaks(t, "lead a", 1, "1")
	rest(t, events)
	free(t, h, id)
	must(t, h.changeLast(id, func(t *Turn) error { sideBySide(t); return nil }))
	for _, c := range []struct {
		lead, second bool
		who          Seat
	}{{true, true, ""}, {true, false, SeatLead}, {false, true, SeatSecond}} {
		must(t, h.changeLast(id, func(t *Turn) error {
			t.State, t.CutOff, t.EndedByMarshal, t.SecondReply.CutOff = TurnFinished, c.lead, c.lead, c.second
			return nil
		}))
		cuts, err := h.CutOffs()
		if want := (CutOff{Conversation: id, Title: "How?", Who: c.who}); err != nil || len(cuts) != 1 || cuts[0] != want {
			t.Fatalf("%+v: %+v %v", c, cuts, err)
		}
	}
	must(t, h.Leave(id, last(t, h, id).ID))
	if cuts, _ := h.CutOffs(); len(cuts) != 0 {
		t.Fatalf("after it was left: %+v", cuts)
	}
	h.Close()
}
