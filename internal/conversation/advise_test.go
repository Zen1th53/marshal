package conversation

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/reply"
)

// begun starts a conversation in which both are asked. The second speaks first.
func (d *duo) begun(t *testing.T, h *Head, text string) (events <-chan Event, id string, second *seat) {
	t.Helper()
	events = h.Take(context.Background(), Message{Text: text, Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}})
	id = until(t, events, VoiceStarted)[0].Conversation
	_, second = d.got(t, "second b", 1)
	return events, id, second
}

// sideBySide makes a turn one of the time when both spoke at once, without a discussion.
func sideBySide(t *Turn) {
	spoken := func(p Part) bool { return p.Exchange != nil }
	t.Reply, t.SecondReply.Reply = slices.DeleteFunc(t.Reply, spoken), slices.DeleteFunc(t.SecondReply.Reply, spoken)
}

// A second that changes a file without asking is stopped, also when its engine ends the reply
// first; the user sees the change and is told, and the lead goes on.
func TestASecondThatWritesIsStopped(t *testing.T) {
	for _, first := range []bool{false, true} {
		d := newDuo()
		h := connected(d.Needs)
		events, id, second := d.begun(t, h, "Edit it")
		if first { // it does not wait to be stopped, and ends as if all were well
			h.needs.Engine.Cancel = func(Session) error { second.says <- Event{Kind: Finished}; return nil }
		}
		second.says <- Event{Kind: ActivityStep, Activity: Activity{ID: "1", Title: "Change a.md", State: ActivityStarted, Change: "+ x"}}
		second.says <- Event{Kind: ActivityStep, Activity: Activity{ID: "1", State: ActivityDone, Change: "+ x"}}
		_, lead := d.got(t, "lead a", 1)
		if h.seconds.Has(id) {
			t.Fatal("its session is kept")
		}
		lead.reply("fine")
		if end := endOf(rest(t, events), SeatSecond); !strings.Contains(end.Text, "changed a file") {
			t.Fatalf("%+v", end)
		}
		turn := last(t, h, id)
		if a := turn.SecondReply.Reply[1].Activity; turn.State != TurnFinished || turn.SecondReply.State != TurnFailed || a == nil || a.State != ActivityDone || a.Change != "+ x" {
			t.Fatalf("%+v %+v", turn, turn.SecondReply)
		}
		h.Close()
	}
}

// The end that comes before the stop does not hide the change.
func TestAChangeCountsAlsoAfterTheEnd(t *testing.T) {
	h := connected(newDuo().Needs)
	stop, end := context.WithCancelCause(context.Background())
	in := make(chan Event, 2)
	in <- Event{Kind: ActivityStep, Activity: Activity{ID: "1", State: ActivityDone, Change: "+ x"}}
	in <- Event{Kind: Finished}
	close(in)
	for range h.guarded("plan", nil, end, in, func() {}, nil) {
	}
	if leftIn(stop, reply.Result{}) == nil {
		t.Fatal("the change is forgotten")
	}
}

// A step that got Marshal's no is told and saved as declined, and one that failed by itself is not.
func TestARefusedStepOfTheSecondIsDeclined(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	events, id, second := d.begun(t, h, "Edit it")
	step := func(id string, s ActivityState) {
		second.says <- Event{Kind: ActivityStep, Activity: Activity{ID: id, Title: "Step " + id, State: s}}
	}
	step("1", ActivityStarted)
	second.says <- Event{Kind: Asked, Question: Question{ID: "q", Text: "May I?", Choices: []Choice{{ID: "n", No: true}}}}
	step("1", ActivityFailed)
	step("2", ActivityStarted)
	step("2", ActivityFailed)
	second.reply("Better not.")
	d.speaks(t, "lead a", 1, "fine")
	told := map[string]bool{}
	for _, ev := range rest(t, events) {
		if ev.Kind == ActivityStep && ev.Activity.State == ActivityFailed {
			told[ev.Activity.ID] = ev.Activity.Declined
		}
	}
	saved := last(t, h, id).SecondReply
	if !told["1"] || told["2"] || !saved.Reply[1].Activity.Declined || saved.Reply[2].Activity.Declined || saved.State != TurnFinished {
		t.Fatalf("%v %+v", told, saved)
	}
	h.Close()
}

// An engine without a reading mode, or that nothing holds in it, is refused and the user is told
// why; a known mode is the one the session is opened in.
func TestWhatTheSecondCanPromiseIsToldBefore(t *testing.T) {
	d := newDuo()
	var opened []EngineChoice
	open := d.Engine.OpenTelling
	d.Engine.OpenTelling = func(ctx context.Context, c EngineChoice, _ func(string)) (Session, error) {
		d.mu.Lock()
		opened = append(opened, c)
		d.mu.Unlock()
		return open(ctx, c, nil)
	}
	d.Engine.SetMode = func(_ context.Context, s Session, _ string) error { t.Error("the mode was set afterwards"); return nil }
	d.Engine.Reads = func(engine string) Reading {
		switch engine {
		case "b":
			return Reading{Modes: d.modes, Holds: true}
		case "c":
			return Reading{Modes: d.modes[:1]}
		case "d":
			return Reading{Modes: d.modes}
		}
		return Reading{}
	}
	h := connected(d.Needs)
	for engine, want := range map[string]Advising{
		"b": {Possible: true}, "c": {Text: "C names no"}, "d": {Text: "D cannot be the second model"}, "a": {Text: "A cannot be the second model"},
	} {
		if got := h.Advising(engine); got.Possible != want.Possible || !strings.Contains(got.Text, want.Text) || (got.Text == "") != (want.Text == "") {
			t.Errorf("%s: %+v", engine, got)
		}
	}
	events, id, second := d.begun(t, h, "Go")
	second.reply("2")
	d.speaks(t, "lead a", 1, "1")
	rest(t, events)
	for _, c := range opened {
		if c.Advises && c.PermissionMode != "plan" {
			t.Errorf("opened in %q", c.PermissionMode)
		}
	}
	for engine, why := range map[string]string{"d": "D cannot be the second model", "c": "C names no"} {
		if err := h.SetVoices(id, Voice{Engine: "a", Model: "a1"}, &Voice{Engine: engine, Model: "x"}); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v", err)
		}
	}
	if c, _ := h.Open(id); c.GoesOn.Second == nil || c.GoesOn.Second.Engine != "b" {
		t.Errorf("%+v", c.GoesOn)
	}
	h.Close()
}

// The lead hears advice once that a window puts into the message, and the second hears of no
// tool that it does not have.
func TestEachHearsOnlyWhatIsForIt(t *testing.T) {
	d := newDuo()
	const protocol = "Only import direct children. This keeps branches independent."
	d.TreeProtocol = func() string { return protocol }
	d.KnownFor = func(string, string) string { return "call memory_remember" }
	d.KnownForSecond = func(string, string) string { return "prices are in cents" }
	h := connected(d.Needs)
	events, id, second := d.begun(t, h, "How?")
	text, _ := d.got(t, "second b", 1)
	if strings.Contains(text, protocol) || strings.Contains(text, "hire workers") {
		t.Fatalf("lead instructions sent to adviser: %s", text)
	}
	if contains(t, text, "prices are in cents", "You have no tool"); strings.Contains(text, "memory_remember") {
		t.Fatal(text)
	}
	second.reply("Keep it\n\nsmall.")
	text, lead := d.got(t, "lead a", 1)
	contains(t, text, "your own changes", protocol, "call memory_remember", "Keep it\n\nsmall.")
	lead.reply("1")
	rest(t, events)

	events = h.Take(context.Background(), Message{Conversation: id, Text: "And you?", Who: SeatSecond})
	d.got(t, "second b", 2)
	second.reply("Do it\nso.")
	rest(t, events)
	events = h.Take(context.Background(), Message{Conversation: id, Who: SeatLead, Text: "Act on this advice of B (B1):\n\nDo it so."})
	text, _ = d.got(t, "lead a", 2)
	if contains(t, text, "The user said:\nAnd you?"); strings.Contains(text, "Keep it") || strings.Count(strings.Join(strings.Fields(text), " "), "Do it so.") != 1 {
		t.Fatalf("told twice:\n%s", text)
	}
	lead.reply("done")
	rest(t, events)

	// The same words by chance are no advice passed on.
	events = h.Take(context.Background(), Message{Conversation: id, Text: "Is it good?", Who: SeatSecond})
	d.got(t, "second b", 3)
	second.reply("Yes.")
	rest(t, events)
	events = h.Take(context.Background(), Message{Conversation: id, Who: SeatLead, Text: "Yes. Go on with it."})
	text, _ = d.got(t, "lead a", 3)
	contains(t, text, "B (B1) said:\nYes.")
	lead.reply("done")
	rest(t, events)
	h.Close()
}

// When only the second was cut off, as records from the time when both spoke side by side can
// say, its message can be sent to it alone once more, or left.
func TestOnlyTheSecondWasCutOff(t *testing.T) {
	d := newDuo()
	kinds, mu := map[string]bool{}, sync.Mutex{}
	save := d.Store.Save
	d.Store.Save = func(r Record) error {
		mu.Lock()
		kinds[r.Kind] = true
		mu.Unlock()
		return save(r)
	}
	h := connected(d.Needs)
	events, id, second := d.begun(t, h, "How?")
	second.reply("Bet")
	d.speaks(t, "lead a", 1, "Lead is done.")
	rest(t, events)
	must(t, h.changeLast(id, func(t *Turn) error {
		sideBySide(t)
		t.SecondReply.State, t.SecondReply.CutOff, t.SecondReply.EndedByMarshal = TurnStopped, true, true
		return nil
	}))
	killed := func() (*Head, *duo) { // what a Marshal finds that starts now
		other := newDuo()
		mu.Lock()
		defer mu.Unlock()
		for kind := range kinds {
			all, err := d.Store.List(kind)
			must(t, err)
			for _, r := range all {
				must(t, other.Store.Save(r))
			}
		}
		return connected(other.Needs), other
	}

	h1, d1 := killed()
	turn := last(t, h1, id)
	if turn.State != TurnFinished || turn.CutOff || !turn.SecondReply.CutOff {
		t.Fatalf("%+v %+v", turn, turn.SecondReply)
	}
	must(t, h1.SendAgain(id, turn.ID))
	text, again := d1.got(t, "second b", 1)
	contains(t, text, "Lead is done.", "Give your advice anew", "The user's message:\n\nHow?")
	again.reply("Better not.")
	eventually(t, "it is over", func() bool { return last(t, h1, id).State == TurnFinished })
	if now := last(t, h1, id); now.ID == turn.ID || now.Who != SeatSecond || now.Reply != nil || len(d1.sent) != 1 {
		t.Fatalf("%+v %q", now, d1.sent)
	}
	if c, _ := h1.Open(id); c.Turns[0].SecondReply.CutOff || h1.SendAgain(id, turn.ID) == nil {
		t.Fatal("it is offered again")
	}
	h1.Close()

	h2, _ := killed()
	must(t, h2.Leave(id, turn.ID))
	if now := last(t, h2, id); now.SecondReply.CutOff || !now.SecondReply.EndedByMarshal || now.EndedByMarshal || h2.SendAgain(id, turn.ID) == nil {
		t.Fatalf("%+v", now)
	}
	h2.Close()

	// Records in which both were cut off and settled before the second's part was noted too.
	h4, d4 := killed()
	must(t, h4.changeLast(id, func(t *Turn) error { t.State, t.EndedByMarshal = TurnStopped, true; return nil }))
	if last(t, h4, id).SecondReply.CutOff || h4.SendAgain(id, turn.ID) == nil || len(d4.sent) != 0 {
		t.Fatal("what was settled is offered again")
	}
	h4.Close()

	h3, d3 := killed() // the second is gone, so nothing is offered, and the lead is not asked anew
	alone(t, h3, id, SeatLead)
	if last(t, h3, id).SecondReply.CutOff || h3.SendAgain(id, turn.ID) == nil || len(d3.sent) != 0 {
		t.Fatal("it is offered without a second")
	}
	h3.Close()
	h.Close()
	after := connected(d.Needs)
	defer after.Close()
	if cuts, err := after.CutOffs(); err != nil || len(cuts) != 1 || cuts[0].Who != SeatSecond {
		t.Fatalf("after closing: %+v %v", cuts, err)
	}
}

// A change that the second's own mode refused, without a question, is told and saved as
// declined. What else fails, what was only cut off, and what fails for the lead, has failed.
func TestAChangeThatItsModeRefusedIsDeclined(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	events, id, second := d.begun(t, h, "Edit it")
	fails := func(of *seat, id, title, why string) {
		of.says <- Event{Kind: ActivityStep, Activity: Activity{ID: id, Title: title, State: ActivityStarted}}
		of.says <- Event{Kind: ActivityStep, Activity: Activity{ID: id, State: ActivityFailed, Output: why}}
	}
	fails(second, "s1", "Change a.md", "It did not work.")
	fails(second, "s2", "Read a.md", "It did not work.")
	fails(second, "s3", "Change b.md", "")
	second.reply("Better not.")
	_, lead := d.got(t, "lead a", 1)
	fails(lead, "l1", "Change a.md", "It did not work.")
	lead.reply("fine")
	told := map[string]bool{}
	for _, ev := range rest(t, events) {
		if ev.Kind == ActivityStep && ev.Activity.State == ActivityFailed {
			told[ev.Activity.ID] = ev.Activity.Declined
		}
	}
	turn := last(t, h, id)
	mine, other := turn.SecondReply.Reply, turn.Reply
	if len(told) != 4 || !told["s1"] || told["s2"] || told["s3"] || told["l1"] || !mine[1].Activity.Declined || mine[2].Activity.Declined || mine[3].Activity.Declined || other[1].Activity.Declined {
		t.Fatalf("%v %+v %+v", told, mine, other)
	}
	h.Close()
}

// A message can name a second itself, and an old conversation can have one from before. When
// nothing holds its engine it is not asked at all, the user is told why, and the lead answers.
func TestAnEngineThatNothingHoldsIsNotAsked(t *testing.T) {
	d := newDuo()
	d.Engine.Reads = func(string) Reading { return Reading{Modes: d.modes} }
	h := connected(d.Needs)
	events := h.Take(context.Background(), Message{Text: "Go", Engine: "a", Second: &Voice{Engine: "b"}})
	d.speaks(t, "lead a", 1, "fine")
	end := endOf(rest(t, events), SeatSecond)
	if !strings.Contains(end.Text, "B cannot be the second model") || !end.Useless {
		t.Fatalf("%+v", end)
	}
	if turn := last(t, h, end.Conversation); turn.State != TurnFinished || turn.Useless || !turn.SecondReply.Useless || len(d.opened) != 1 {
		t.Fatalf("%+v %+v, %d sessions", turn, turn.SecondReply, len(d.opened))
	}
	h.Close()
}

// After the second broke its rule nothing says that the message should be sent again, and
// after a limit it is known that there is nothing to report.
func TestWhatDoesNotHelpAfterAFailure(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	ask := func(id string) (<-chan Event, *seat) {
		n := 1
		if id != "" {
			n = 2
		}
		events := h.Take(context.Background(), Message{Conversation: id, Text: "Edit", Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}, Who: SeatSecond})
		_, second := d.got(t, "second b", n)
		return events, second
	}
	events, second := ask("")
	second.says <- Event{Kind: ActivityStep, Activity: Activity{ID: "1", Title: "Change a.md", State: ActivityDone, Change: "+ x"}}
	all := rest(t, events)
	end := all[len(all)-1]
	if turn := last(t, h, end.Conversation); end.Kind != Failed || !end.Useless || end.Limited || !turn.Useless || !turn.SecondReply.Useless {
		t.Fatalf("%+v %+v", end, turn)
	}
	events, second = ask(end.Conversation)
	second.says <- Event{Kind: Failed, Text: "The limit is reached.", Limit: &Limit{Until: time.Now().Add(time.Hour)}}
	all = rest(t, events)
	end = all[len(all)-1]
	if turn := last(t, h, end.Conversation); end.Kind != Failed || end.Useless || !end.Limited || !turn.Limited || !turn.SecondReply.Limited {
		t.Fatalf("%+v %+v", end, turn)
	}
	h.Close()
}

func TestWaitingMessageChecksTheSecondAgain(t *testing.T) {
	d := newDuo()
	holds := true
	d.Engine.Reads = func(string) Reading { return Reading{Holds: holds} }
	h := connected(d.Needs)
	defer h.Close()
	events, id, second := d.begun(t, h, "one")
	next, err := h.Queue(Message{Conversation: id, Who: SeatSecond, Text: "two"})
	must(t, err)
	second.reply("done")
	_, lead := d.got(t, "lead a", 1)
	holds = false
	lead.reply("done")
	rest(t, events)
	eventually(t, "the waiting message is refused", func() bool {
		got := last(t, h, id)
		return got.ID == next && got.State == TurnFailed && got.Useless
	})
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.sent) != 2 {
		t.Fatalf("sent %q", d.sent)
	}
}
