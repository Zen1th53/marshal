package conversation

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/pair"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
)

// The discussion of the lead and its adviser about one message of the user. Marshal carries
// every word, one round after the other: the adviser advises, the lead works. The node pair
// says who speaks next and what each is told.

const (
	adviserLine = "Waiting for the adviser…"
	lookLine    = "The adviser looks at the result…"

	unchangedLine = "Marshal sees no change in the folder."

	forgotMeanwhile = "A memory was forgotten meanwhile, so the result was not shown to the adviser."
)

// within is how long each kind of round of the adviser may take, from the sending. The end
// of that time never ends anything of the lead.
type within struct{ guidance, answer, look time.Duration }

// round is what a message to the lead says beside the user's or instead of it.
type round struct {
	advice string     // stands before the user's message
	text   string     // goes alone to the session that has the user's message already
	hold   *pair.Hold // takes out the line with which the lead speaks to its adviser; nil without one
	words  string     // those of the adviser in it
	sent   bool       // it went out
}

// talk is one discussion.
type talk struct {
	h     *Head
	live  *running
	m     Message // as the lead is asked now
	isNew bool
	turn  *Turn // what the lead said so far
	a     *adviser

	second context.Context // ends when the user stops the adviser, or the whole turn
	state  pair.State
	number int

	open    *Exchange       // the round that is over and not told as such yet
	said    string          // the words of the last round
	words   pair.Words      // what the next round tells
	order   string          // what the user decided about their order
	chose   []pair.Choice   // all that the user decided, for the adviser's looks
	ways    map[Seat]string // the way that each of the two named last, "" for none
	advised []string        // what the adviser said before the work
	against string          // with which words it first spoke against the order, while it holds to that
	unseen  bool            // the folder could not be compared then
	looked  string          // what had changed in the folder at the first look
	owed    *Exchange       // the round whose words go to the other one now, until they are sent
	ended   reply.Result    // how the last round of the lead ended
	in      int             // tokens of the lead in all rounds
	out     int
	done    bool // the lead came to an end of its work
	over    bool // it says no more
}

// discuss gets both replies, puts them into the turn and returns the last event.
func (h *Head) discuss(stop context.Context, live *running, m Message, isNew bool, noMode error, turn *Turn) Event {
	second, end := context.WithCancel(stop)
	defer end()
	live.mu.Lock()
	live.stops[SeatLead], live.stops[SeatSecond] = live.stop, end
	live.mu.Unlock()
	live.both, live.seat, live.permits = true, SeatLead, map[string]string{}

	t := &talk{h: h, live: live, m: m, isNew: isNew, turn: turn, a: h.newAdviser(live, m.Second), second: second, ways: map[Seat]string{}}
	t.state.Discuss = m.Discuss
	live.tell(Event{Kind: VoiceStarted, Facts: turn.Facts})
	t.a.tell(Event{Kind: VoiceStarted, Facts: t.a.facts})
	if noMode != nil {
		t.ended.Failure = noMode.Error()
	} else {
		t.run(stop)
	}
	return t.ends(stop)
}

func (t *talk) run(stop context.Context) {
	for !t.over {
		kind := t.next(stop)
		over := t.open
		if !t.closes(kind) { // what one said may not be told to the other, so there is no discussion
			if t.state.Gone = true; kind == pair.Look || kind == pair.SecondLook {
				t.looksNot(kind, over)
			}
			kind = t.next(stop)
		}
		if stop.Err() != nil {
			if !t.done {
				t.ended = reply.Result{Stopped: true}
			}
			break
		}
		switch kind {
		case pair.Guidance, pair.Answer:
			t.askAdviser(kind)
		case pair.Look, pair.SecondLook:
			t.finishes()
			t.askAdviser(kind)
		case pair.Repair, pair.Addition:
			t.goesOnWorking()
			t.askLead(stop, kind)
		case pair.Stand, pair.Work, pair.LastWord:
			if t.turn.State == TurnFinished { // the user was asked after the lead had ended
				t.goesOnWorking()
			}
			t.askLead(stop, kind)
		case pair.Way, pair.Order:
			if t.state.Undone() {
				t.finishes() // it can wait for hours, and nothing is sent again after a crash
			}
			t.asksUser(kind)
			continue // the words go on to the lead with what the user decides
		default:
			t.keepsBack() // the user may have decided that nothing goes on
			return
		}
		t.keepsBack()
	}
	t.keepsBack()
}

// goesOnWorking notes that a finished turn is none any more, until the lead has ended again.
func (t *talk) goesOnWorking() {
	t.turn.State, t.turn.CutOff, t.turn.EndedByMarshal = TurnStopped, true, true
}

// finishes saves that the work is done, so that a look which is cut off does not undo it.
func (t *talk) finishes() {
	t.turn.ends(t.live, t.ended)
	t.a.came.CutOff = false // the message is not sent again for a look
	t.live.saved.lead(*t.turn)
	t.live.saved.second(t.a.came)
	t.live.saved.saver.Wait()
}

// looksNot notes, where a look would stand, why there is none. work is the round of the lead
// whose words may not go to the adviser.
func (t *talk) looksNot(kind pair.Kind, work *Exchange) {
	t.begins(kind, SeatSecond)
	switch {
	case work.Refused:
		t.open.Why = work.Why
	case !t.h.stillPermitted(t.live):
		t.open.Why = forgotMeanwhile
	default:
		t.open.Why = "Marshal could not show the result to the adviser, possibly because you forgot a memory."
	}
	t.said = ""
	t.was(kind, pair.NotReached)
	t.closes(pair.Over)
}

// next is what comes now. The adviser is gone when the user stopped it, and when its engine
// leads now after a limit of the other one.
func (t *talk) next(stop context.Context) pair.Kind {
	if t.over || stop.Err() != nil {
		return pair.Over
	}
	t.state.Gone = t.state.Gone || t.second.Err() != nil || t.turn.Second == nil
	return pair.Next(t.state)
}

var exchangeKinds = map[pair.Kind]ExchangeKind{
	pair.Guidance: ExchangeGuidance, pair.Stand: ExchangeToAdviser, pair.Work: ExchangeToAdviser, pair.Answer: ExchangeAnswer, pair.LastWord: ExchangeToAdviser,
	pair.Look: ExchangeLook, pair.Repair: ExchangeRepair, pair.Addition: ExchangeToAdviser, pair.SecondLook: ExchangeSecondLook,
}

// begins notes that a round begins. Until it is over it is saved as one that was stopped.
func (t *talk) begins(kind pair.Kind, from Seat) {
	t.number++
	t.open = &Exchange{Number: t.number, From: from, Kind: exchangeKinds[kind], At: time.Now()}
	told := *t.open
	saved := told
	saved.Result = ExchangeStopped
	ev := Event{Kind: Exchanged, Exchange: &told}
	if from == SeatLead {
		t.turn.Reply = append(t.turn.Reply, Part{Exchange: &saved})
		t.live.tell(ev)
		t.live.saved.lead(*t.turn)
	} else {
		t.a.came.Reply = append(t.a.came.Reply, Part{Exchange: &saved})
		t.a.tell(ev)
		t.live.saved.second(t.a.came)
	}
}

// was notes what became of the round that is open.
func (t *talk) was(kind pair.Kind, result pair.Result) {
	if (result == pair.Agreed || result == pair.Adds) && (kind == pair.Answer || kind == pair.Look && t.state.Idle) {
		// "The adviser agrees." alone would sound as if all were done
		t.open.Result, t.open.Why = ExchangeAnswered, "Before the work, the adviser agrees with the lead."
		if kind == pair.Look {
			t.open.Why = "The adviser agrees with the lead, but Marshal sees no change in the folder."
		}
		t.state.Rounds = append(t.state.Rounds, pair.Round{Kind: kind, Result: result})
		return
	}
	switch t.open.Result = ExchangeResult(result); result {
	case pair.Adds:
		t.open.Result = ExchangeAgreed
	case pair.OnlyChoice:
		t.open.Result, t.open.Why = ExchangeAnswered, "The adviser holds to what it said before you decided."
	case pair.Against:
		switch t.open.Result = ExchangeObjected; kind {
		case pair.Guidance:
			t.open.Result, t.open.Why = ExchangeGuided, "The adviser advises against something that you ordered."
		case pair.Answer: // a window would say of an objection once more that it is one
			t.open.Result, t.open.Why = ExchangeAnswered, "The adviser advises against something that you ordered."
		default:
			t.open.Why = "Something that you ordered was not done."
		}
	}
	t.state.Rounds = append(t.state.Rounds, pair.Round{Kind: kind, Result: result})
}

// closes tells the end of the round that is over, now that it is known who gets its words:
// whoever speaks next. It returns false when they may not go there.
func (t *talk) closes(next pair.Kind) bool {
	e := t.open
	if e == nil {
		return true
	}
	t.open = nil
	goesOn := t.goesOn(e, next)
	may := !goesOn || t.mayHear(e.From)
	if goesOn && may {
		e.To = SeatSecond
		if e.From == SeatSecond {
			e.To = SeatLead
		}
	} else if goesOn {
		e.Why = "Marshal could not pass this on, possibly because you forgot a memory."
	}
	if !t.h.reports(t.live, e, t.said) {
		may = false
	}
	if e.To != "" {
		t.owed = e
	}
	if (next == pair.Way || next == pair.Order) && t.owed != nil { // it goes on when the user has decided
		waits := *e
		waits.To, e = "", &waits
	}
	t.puts(e)
	if e.From == SeatLead {
		t.live.tell(Event{Kind: Exchanged, Exchange: e})
	} else {
		t.a.tell(Event{Kind: Exchanged, Exchange: e, Facts: t.a.came.Facts})
	}
	return may
}

// reports hands an exchange to Needs.Advised. It returns false when that does not take it.
func (h *Head) reports(live *running, e *Exchange, said string) bool {
	if h.needs.Advised == nil {
		return true
	}
	whole := *e
	whole.Conversation, whole.Turn, whole.Text = live.conversation, live.turn, said
	if err := h.needs.Advised(whole); err != nil {
		e.To, e.Refused, e.Why = "", true, err.Error()
		return false
	}
	return true
}

// puts saves what is known of a round now.
func (t *talk) puts(e *Exchange) {
	same := func(p Part) bool { return p.Exchange != nil && p.Exchange.Number == e.Number }
	if e.From == SeatLead {
		t.turn.Reply[slices.IndexFunc(t.turn.Reply, same)] = Part{Exchange: e}
		t.live.saved.lead(*t.turn)
	} else {
		t.a.came.Reply[slices.IndexFunc(t.a.came.Reply, same)] = Part{Exchange: e}
		t.live.saved.second(t.a.came)
	}
}

// keepsBack notes that the words that were to go to the other one did not go out, so that it
// hears them with the next message.
func (t *talk) keepsBack() {
	if t.owed == nil {
		return
	}
	e := *t.owed // the windows have the other one
	e.To, t.owed = "", nil
	t.puts(&e)
}

// goesOn reports whether the words of a round are told to the other one in the next round.
func (t *talk) goesOn(e *Exchange, next pair.Kind) bool {
	switch {
	case t.state.Gone || e.Result == ExchangeNotReached || e.Result == ExchangeStopped:
		return false
	case e.From == SeatLead:
		return next == pair.Answer || next == pair.Look || next == pair.SecondLook
	case e.Kind == ExchangeGuidance && e.Result == ExchangeNothing:
		return false
	}
	return next == pair.Stand || next == pair.Work || next == pair.LastWord || next == pair.Way || next == pair.Order || next == pair.Repair || next == pair.Addition
}

// mayHear reports whether the other one may be told the words of the round that is over.
func (t *talk) mayHear(from Seat) bool {
	engine := t.turn.Engine
	if from == SeatLead {
		engine = t.m.Second.Engine
	}
	w := t.words
	told := append([]string{w.Text, w.Steps, w.Changes, w.Added}, w.Orders...)
	if from == SeatLead { // with a look goes what the user wrote with a click
		for _, c := range t.chose {
			told = append(told, c.Adds, c.Shown)
		}
	}
	return t.h.replay(engine).Check(append([]string{t.turn.ID}, t.turn.sources()...), t.live.sent,
		t.turn.Text, inFront(told...))
}

func (t *talk) leader() pair.Model {
	return pair.Model{Engine: t.turn.Facts.Engine, Name: t.turn.Facts.Model}
}

// adviser is named as what it was in its last round: an engine can answer with another model
// than the chosen one while it only reads and plans.
func (t *talk) adviser() pair.Model {
	return pair.Model{Engine: t.a.came.Facts.Engine, Name: t.a.came.Facts.Model}
}

// askAdviser gets one round of the adviser.
func (t *talk) askAdviser(kind pair.Kind) {
	line, most := adviserLine, t.h.within.answer
	looks := kind == pair.Look || kind == pair.SecondLook
	switch kind {
	case pair.Guidance:
		most = t.h.within.guidance
	case pair.Look, pair.SecondLook:
		line, most = lookLine, t.h.within.look
	}
	t.live.tell(Event{Kind: Progress, Text: line})
	t.begins(kind, SeatSecond)
	w := t.words
	w.Lead, w.Adviser, w.Discuss = t.leader().Whole(), t.adviser().Whole(), t.m.Discuss
	w.Choices = t.chose
	r := &asking{text: pair.Tell(kind, w), first: kind == pair.Guidance, hold: pair.NewHold(false), within: most}
	if r.first {
		t.a.tell(Event{Kind: Progress, Text: sendingLine})
	}
	var result reply.Result
	late := false
	if result.Failure = t.h.stillLimited(*t.m.Second, t.a.facts.Engine); result.Failure == "" {
		began := time.Now()
		result, late = t.h.ask(t.second, t.a, t.m, t.isNew, t.turn.Facts, r)
		t.a.came.Facts.Worked += time.Since(began)
	} else {
		result.Limit = &reply.Limit{}
	}
	if r.sent {
		t.owed = nil
	}
	t.a.add(result)
	parts := t.a.parts(result)
	said, became := r.toLead(parts, late), pair.Said
	t.said = textOf(parts)
	switch {
	case late:
		became = pair.Stopped
		if kind == pair.Guidance {
			said, became = pair.Whole(said), pair.Guided
		}
		if said == "" {
			became, t.open.Why = pair.NotReached, t.a.facts.Engine+" did not answer in time."
		}
		t.open.CutShort = true
	case result.Stopped:
		became = pair.Stopped
	case result.Failure != "":
		became, t.open.Why = pair.NotReached, result.Failure
	default:
		became = r.hold.Verdict()
		if said == "" && became == pair.Said {
			became, t.open.Why = pair.NotReached, t.a.facts.Engine+" said nothing."
		}
		became = fits(kind, became, said)
		if became == pair.OnlyChoice && !(looks && len(t.chose) > 0) {
			became = pair.Said
		} else if looks && t.repeats(r.hold.Verdict(), said) {
			became = pair.OnlyChoice
			if way := t.chose[len(t.chose)-1].Way; kind == pair.Look && (way == pair.AdvisersWay || way == pair.LeftAside) {
				became = pair.Objected // the user wants the same, so the lead may have done something else
			}
		}
	}
	if !looks {
		t.advised = append(t.advised, said)
		switch became {
		case pair.Against:
			t.against = cmp.Or(t.against, said)
		case pair.Agreed, pair.Objected: // it has taken back that the order is not to be done
			t.against = ""
		}
	}
	if became == pair.NotReached {
		if result.Failure == "" {
			result = reply.Result{Failure: t.open.Why}
		}
		if t.a.failed = &result; result.Held && line == lookLine { // the lead has done its work
			t.a.failed, t.open.Why = nil, forgotMeanwhile
		}
	}
	t.words = pair.Words{Text: said, CutShort: t.open.CutShort}
	t.ways[SeatSecond] = pair.OwnWay(said)
	if became == pair.Against {
		t.words.Way = t.order // where it was decided before
	}
	if kind == pair.Answer || kind == pair.Guidance && became == pair.Against {
		t.words.Verdict = verdicts[became]
	}
	t.was(kind, became)
}

// repeats reports whether an objection at a look is, word for word, one from before the work.
// Then it is about what the user has decided since. That an order they
// stand by was not done is no such objection.
func (t *talk) repeats(verdict pair.Result, said string) bool {
	if len(t.chose) == 0 || said == "" || verdict != pair.Objected && (verdict != pair.Against || t.order == pair.AsOrdered) {
		return false
	}
	same := func(before string) bool { return slices.Equal(strings.Fields(before), strings.Fields(said)) }
	return slices.ContainsFunc(t.advised, same)
}

// verdicts are the words with which one is passed on. Where they are missing there was none.
var verdicts = map[pair.Result]string{pair.Answered: "ANSWERED", pair.Agreed: "AGREE", pair.Objected: "OBJECT", pair.Nothing: "NOTHING TO ADD", pair.Against: "AGAINST THE ORDER"}

// fits is a verdict as it counts in a round: about the guidance there can only be some or none,
// and guidance is no verdict anywhere else.
func fits(kind pair.Kind, verdict pair.Result, said string) pair.Result {
	switch {
	case verdict == pair.Said || verdict == pair.NotReached || verdict == pair.Nothing:
		return verdict
	case kind != pair.Guidance && verdict == pair.Guided:
		return pair.Said
	case kind == pair.SecondLook && verdict == pair.Against: // they do not agree, and the user can act on it
		return pair.Objected
	case verdict == pair.Against:
		return verdict
	case verdict == pair.Adds && kind != pair.Look && kind != pair.Guidance: // it goes on without that, or nowhere
		return pair.Agreed
	case kind != pair.Guidance:
		return verdict
	case said == "":
		return pair.Nothing
	}
	return pair.Guided
}

// asksUser lets the user decide with one click whose way it is, or whether something they
// ordered is done. Without the adviser there is nothing to decide.
func (t *talk) asksUser(kind pair.Kind) {
	live, turn := t.live, t.turn
	lead, adviser := t.leader().Whole(), t.adviser().Whole()
	q := Question{ID: live.turn + ".way", At: time.Now(),
		Text:    lead + " and " + adviser + " do not agree on how to do this." + named(" The lead's way:", t.ways[SeatLead]) + named(" The adviser's way:", t.ways[SeatSecond]) + " Whose way shall it be?",
		Choices: []Choice{{ID: pair.LeadsWay, Label: "Go the lead's way"}, {ID: pair.AdvisersWay, Label: "Go the adviser's way"}},
	}
	shown := map[string]string{pair.LeadsWay: t.ways[SeatLead], pair.AdvisersWay: t.ways[SeatSecond]}
	if kind == pair.Order {
		undone, about := t.state.Undone(), "."
		point := pair.Gist(t.against)
		if point != "" {
			about = ": “" + point + "”"
		}
		q.ID, q.Text = live.turn+".order", adviser+" advises against something that you ordered"+about+" What shall "+lead+" do?"
		q.Choices = []Choice{{ID: pair.AsOrdered, Label: "Do what I ordered"}, {ID: pair.LeftAside, Label: "Go the adviser's way"}}
		if t.state.Done {
			q.Text = "Something that you ordered was not done. What shall " + lead + " do?"
			point = pair.LookGist(t.words.Text)
			if point != "" {
				q.Text = adviser + " says that something you ordered was not done: “" + point + "” What shall " + lead + " do?"
			}
			q.Choices[1].Label = "Leave it as it is"
		}
		if undone || t.state.Idle && !t.state.Refused() { // nobody said that something was not done, but Marshal sees it
			said := ""
			point = pair.Gist(t.against)
			if point != "" { // only that surely says the same as the button
				said = " " + adviser + " said before the work: “" + point + "”"
			} else if undone {
				said = " Before the work it spoke with " + adviser + " about your order."
			}
			q.Text = lead + " has come to an end, and Marshal sees no change in the folder." + said + " What shall " + lead + " do?"
		}
		shown[pair.AsOrdered], shown[pair.LeftAside] = point, point
	}
	at := len(turn.Reply)
	turn.Reply = append(turn.Reply, Part{Question: &Question{ID: q.ID, Text: q.Text, Choices: q.Choices}})
	live.saved.lead(*turn) // it can wait for hours
	answers := make(chan string, 1)
	live.desk.Open(q.ID, []string{q.Choices[0].ID, q.Choices[1].ID}, func(choice string) error { answers <- choice; return nil }, func() {
		live.tell(Event{Kind: Asked, Question: q})
		t.h.board.Ask(live.turn, q.ID, q)
	})
	select {
	case <-answers:
	case <-t.second.Done(): // by its Stop, or with the whole turn
		if live.desk.Retire(q.ID) {
			live.tell(Event{Kind: Withdrawn, Question: Question{ID: q.ID}})
			t.h.board.Withdraw(live.turn, q.ID)
		}
	}
	q.Answer, q.Words = live.given(q.ID)
	turn.Reply[at] = Part{Question: &q}
	live.saved.lead(*turn)
	t.words.Way, t.words.Adds, t.words.Shown = q.Answer, q.Words, shown[q.Answer]
	if q.Answer != "" {
		t.chose = append(t.chose, pair.Choice{Way: q.Answer, Adds: q.Words, Shown: shown[q.Answer], Late: t.state.Done})
	}
	if kind == pair.Order {
		if t.order = q.Answer; q.Answer != "" {
			t.state.Settle(q.Answer == pair.LeftAside)
		}
	} else {
		t.state.Decided = q.Answer != ""
	}
	if q.Answer == "" {
		t.owed = nil
		return
	}
	if t.owed != nil { // nil when the lead has heard it all already
		t.puts(t.owed)
	}
}

// named is a way in a question to the user, or nothing when it has no words.
func named(whose, way string) string {
	if way == "" {
		return ""
	}
	return whose + " “" + way + "”"
}

// askLead gets one round of the lead.
func (t *talk) askLead(stop context.Context, kind pair.Kind) {
	live, turn := t.live, t.turn
	w := t.words
	w.Adviser, w.Discuss = t.adviser().Whole(), t.m.Discuss
	live.round = round{hold: pair.NewHold(true)}
	if t.owed != nil {
		live.round.words = t.words.Text
	}
	switch {
	case kind == pair.LastWord || kind == pair.Repair || kind == pair.Addition:
		w.Heard = t.state.Rounds[len(t.state.Rounds)-1].Kind == pair.Order
		w.Cannot = t.owed == nil && !w.Heard
		live.round.text = pair.Tell(kind, w)
	case kind == pair.Stand && len(t.state.Rounds) == 1:
		live.round.advice = pair.Tell(kind, w)
	case kind == pair.Stand:
		live.round.text = pair.Tell(pair.StandAgain, w)
	case len(t.state.Rounds) > 1:
		live.round.text = pair.Tell(pair.WorkOn, w)
	case t.owed != nil:
		live.round.advice = pair.Tell(kind, w)
	}
	live.continuing, live.arrived, live.from = false, "", left{}
	t.state.Idle = false // until it has come to an end again
	t.begins(kind, SeatLead)
	live.tell(Event{Kind: Progress, Text: sendingLine})
	result := t.h.replies(stop, live, t.m, t.isNew, turn)
	if live.round.sent {
		t.owed = nil
	}
	parts := convertParts(result.Parts, live.given)
	turn.Reply = append(turn.Reply, parts...)
	turn.EngineSession = live.key
	t.in, t.out = t.in+result.Facts.TokensIn, t.out+result.Facts.TokensOut
	result.Facts.TokensIn, result.Facts.TokensOut = t.in, t.out
	t.ended = result
	// Another one can have taken over after a limit.
	t.m.Engine, t.m.Account, t.m.Model, t.m.Effort, t.m.PermissionMode, t.m.Second = turn.Engine, turn.Account, turn.Model, turn.Effort, turn.PermissionMode, turn.Second
	became := pair.WentOn
	switch {
	case result.Stopped:
		became, t.over = pair.Stopped, true
	case result.Failure != "":
		became, t.over, t.open.Why = pair.NotReached, true, result.Failure
	default:
		words, asked := live.round.hold.Asked()
		switch {
		case asked && kind == pair.Work:
			became, t.words = pair.Asked, pair.Words{Text: cmp.Or(words, textOf(parts))}
		case kind == pair.Stand: // all of it is for the adviser
			became, t.words = pair.Asked, pair.Words{Text: cmp.Or(words, lastWords(parts))}
		}
		if became == pair.Asked {
			t.ways[SeatLead] = pair.OwnWay(t.words.Text)
		}
		switch kind {
		case pair.Repair:
			t.words = pair.Words{Text: textOf(parts), Changes: changes(parts)}
			if t.turn.Second != nil && t.second.Err() == nil {
				out := t.outcome()
				t.idles(out, stepsOf(parts) != "")
				switch { // a command changes files too, and no step tells it
				case out.Unseen:
					t.words.Unseen = true
				case out.Changes != t.looked:
					t.words.Changes, t.words.Whole = out.Changes, true
				}
			}
		case pair.Addition:
			if t.turn.Second != nil && t.second.Err() == nil {
				t.idles(t.outcome(), stepsOf(parts) != "")
			}
		default:
			t.looksAt(became == pair.Asked, stepsOf(parts) != "")
		}
	}
	t.said = textOf(parts)
	t.done = became == pair.WentOn || became == pair.Asked && t.state.Done
	t.was(kind, became)
}

// looksAt notes whether the lead did something, and then what the adviser is told of it. When
// the lead asks and does not say that it works, a folder that differs is no work of its own.
// stepped says that it took a step in this round, which counts where the folder is not known.
func (t *talk) looksAt(asks, stepped bool) {
	if t.turn.Second == nil || t.second.Err() != nil {
		return
	}
	out := t.outcome()
	own := changes(t.turn.Reply)
	if !asks {
		t.idles(out, stepped)
	}
	if t.state.Undone() { // the user is asked at once
		return
	}
	if own == "" && len(out.Orders) == 0 && (asks || !out.Look && !t.state.Warned()) {
		return
	}
	t.state.Done, t.looked = true, out.Changes
	t.words = pair.Words{
		Message: toSaid(Turn{Text: t.turn.Text, Files: t.turn.Files, About: t.turn.About}).User, Text: lastWords(t.turn.Reply),
		Steps: stepsOf(t.turn.Reply), Changes: cmp.Or(out.Changes, own), Added: addedIn(t.turn.Reply), Orders: out.Orders,
	}
}

// idles notes whether the lead has come to an end with nothing done.
func (t *talk) idles(out Outcome, stepped bool) {
	t.unseen = out.Unseen
	t.state.Idle = t.h.needs.Outcome != nil && changes(t.turn.Reply) == "" && len(out.Orders) == 0 && !out.Look && !(out.Unseen && stepped)
}

// outcome is what was done in this turn, as far as it is known outside.
func (t *talk) outcome() Outcome {
	if t.h.needs.Outcome == nil {
		return Outcome{}
	}
	return t.h.needs.Outcome(t.live.conversation, t.turn.ID)
}

// ends tells the end of both and puts the adviser's reply into the turn.
func (t *talk) ends(stop context.Context) Event {
	live, turn := t.live, t.turn
	t.closes(pair.Over)
	live.desk.Close()
	last := turn.ends(live, t.ended)
	turn.Unchanged = turn.State == TurnFinished && t.state.Unchanged() && !t.unseen
	last.Unchanged = turn.Unchanged
	if stop.Err() != nil { // also when only a look was ended by it
		t.h.holdWaiting(live)
	}
	if !heard(turn.Reply) { // the lead was not asked, so its session stays as it is
		turn.EngineSession, turn.ReplayRevision = t.h.keptSession(live, t.m, t.isNew)
	}
	live.ended(SeatLead)
	live.ended(SeatSecond)
	t.h.tellEnd(live, last, turn.Facts)
	r, ended := t.a.ends(stop.Err() != nil || t.second.Err() != nil || t.number == 0) // second ends a moment after stop
	r.CutOff = r.CutOff && turn.CutOff
	t.a.tell(ended)
	turn.SecondReply = &r
	return last
}

// textOf is what was said in the parts of a reply.
func textOf(parts []Part) string {
	var all []string
	for _, p := range parts {
		if said := strings.TrimSpace(p.Text); said != "" {
			all = append(all, said)
		}
	}
	return strings.Join(all, "\n\n")
}

// mayTell takes the words of the adviser out of a round when the engine may not hear them. One
// that takes over after a limit was not asked about before.
func (r *round) mayTell(p Replay, live *running, t *Turn) {
	if r.words != "" && !p.Check(append([]string{t.ID}, t.sources()...), live.sent, t.Text, r.words) {
		r.advice, r.text, r.words = "", "", ""
	}
}

// changes are those of the steps in a reply that changed something in files.
func changes(parts []Part) string {
	var all []string
	for _, p := range parts {
		if a := p.Activity; a != nil && a.State == ActivityDone && a.Change != "" {
			all = append(all, a.Title+"\n"+a.Change)
		}
	}
	return strings.Join(all, "\n\n")
}

// stepsOf names each step of a reply with what became of it.
func stepsOf(parts []Part) string {
	outcomes := map[ActivityState]string{ActivityDone: "done", ActivityFailed: "failed", ActivityStarted: "not finished"}
	var all []string
	for _, p := range parts {
		if a := p.Activity; a != nil {
			outcome := outcomes[a.State]
			if a.Declined {
				outcome = "refused"
			}
			all = append(all, "- "+a.Title+": "+outcome)
		}
	}
	return strings.Join(all, "\n")
}

// lastWords are those behind the last step, or all when there are none.
func lastWords(parts []Part) string {
	return cmp.Or(textOf(parts[afterSteps(parts):]), textOf(parts))
}

// afterSteps is where what comes after the last step begins.
func afterSteps(parts []Part) int {
	from := 0
	for i, p := range parts {
		if p.Activity != nil {
			from = i + 1
		}
	}
	return from
}

// addedIn is what the user added to a reply while it was coming.
func addedIn(parts []Part) string {
	var all []string
	for _, p := range parts {
		if a := p.Added; a != nil {
			all = append(all, toSaid(Turn{Text: a.Text, Files: a.Files}).User)
		}
	}
	return strings.Join(all, "\n")
}

// permit notes under which permission an engine was told something in a discussion.
func (live *running) permit(engine string, p Replay) {
	if live.permits != nil {
		live.permits[engine] = p.Revision
	}
}

// stillPermitted reports whether nothing was forgotten since a discussion began: what one said
// before that may not be carried to the other.
func (h *Head) stillPermitted(live *running) bool {
	for engine, revision := range live.permits {
		if h.replay(engine).Revision != revision {
			return false
		}
	}
	return true
}

// heldPiece is a piece of text that was told: how long it was, what of it was shown, and what
// was held before it.
type heldPiece struct {
	before pair.Hold
	told   int
	shown  string
}

// holding takes the marker lines out of what an engine says. The steps of the lead count too:
// what it said to its adviser before one does not hold any more.
func holding(in <-chan Event, hold *pair.Hold) <-chan Event {
	if hold == nil {
		return in
	}
	out := make(chan Event)
	go func() {
		defer close(out)
		began := map[string]bool{}
		var said []heldPiece // of the message that comes
		flush := func() {
			text := hold.Flush()
			if n := len(said); n > 0 {
				said[n-1].shown += text
			}
			give(out, text)
		}
		for ev := range in {
			switch ev.Kind {
			case TextPiece:
				one := heldPiece{before: *hold, told: len(ev.Text)}
				ev.Text = hold.Add(ev.Text)
				one.shown = ev.Text
				if said = append(said, one); ev.Text == "" {
					continue
				}
			case WrittenAnew: // what was held or taken out of it does not count either
				from, left := len(said), len(ev.Text)
				for from > 0 && left > 0 {
					from--
					left -= said[from].told
				}
				if left != 0 || from == len(said) {
					continue // it is not what was told last, so it stays
				}
				shown := ""
				for _, one := range said[from:] {
					shown += one.shown
				}
				*hold, said, ev.Text = said[from].before, said[:from], shown
				if shown == "" {
					continue
				}
			case Progress, TriesAgain, CommandQuiet, ContextFilled, StepsTold, ModeChanged, Note:
			case Thinking:
				if ev.On {
					flush()
				}
			default:
				flush()
				said = nil
				step := cmp.Or(ev.Activity.ID, ev.Activity.Title)
				if ev.Kind == ActivityStep && !began[step] {
					began[step] = true
					hold.Step()
				}
			}
			out <- ev // incoming reads to the end
		}
	}()
	return out
}

func give(out chan<- Event, text string) {
	if text != "" {
		out <- Event{Kind: TextPiece, Text: text}
	}
}
