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

const adviserLine = "Waiting for the adviser…"

// within is how long each kind of round of the adviser may take, from the sending. The end
// of that time never ends anything of the lead.
type within struct{ guidance, answer, look time.Duration }

// round is what a message to the lead says beside the user's or instead of it.
type round struct {
	advice string     // stands before the user's message
	text   string     // goes alone to the session that has the user's message already
	hold   *pair.Hold // takes out the line with which the lead speaks to its adviser; nil without one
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

	open  *Exchange    // the round that is over and not told as such yet
	at    int          // where it stands in its reply
	words pair.Words   // what the next round tells
	ended reply.Result // how the last round of the lead ended
	in    int          // tokens of the lead in all rounds
	out   int
	done  bool // the lead came to an end of its work
	over  bool // it says no more
}

// discuss gets both replies, puts them into the turn and returns the last event.
func (h *Head) discuss(stop context.Context, live *running, m Message, isNew bool, noMode error, turn *Turn) Event {
	second, end := context.WithCancel(stop)
	defer end()
	live.mu.Lock()
	live.stops[SeatLead], live.stops[SeatSecond] = live.stop, end
	live.mu.Unlock()
	live.both, live.seat, live.permits = true, SeatLead, map[string]string{}

	t := &talk{h: h, live: live, m: m, isNew: isNew, turn: turn, a: h.newAdviser(live, m.Second), second: second}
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
		t.closes(kind)
		if stop.Err() != nil {
			if !t.done {
				t.ended = reply.Result{Stopped: true}
			}
			return
		}
		switch kind {
		case pair.Guidance:
			t.askAdviser(kind)
		case pair.Work:
			t.askLead(stop, kind)
		default:
			return
		}
	}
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
	pair.Guidance: ExchangeGuidance, pair.Work: ExchangeToAdviser,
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
		t.at = len(t.turn.Reply)
		t.turn.Reply = append(t.turn.Reply, Part{Exchange: &saved})
		t.live.tell(ev)
		t.live.saved.lead(*t.turn)
	} else {
		t.at = len(t.a.came.Reply)
		t.a.came.Reply = append(t.a.came.Reply, Part{Exchange: &saved})
		t.a.tell(ev)
		t.live.saved.second(t.a.came)
	}
}

// was notes what became of the round that is open.
func (t *talk) was(kind pair.Kind, result pair.Result) {
	t.open.Result = ExchangeResult(result)
	t.state.Rounds = append(t.state.Rounds, pair.Round{Kind: kind, Result: result})
}

// closes tells the end of the round that is over, now that it is known who gets its words:
// whoever speaks next.
func (t *talk) closes(next pair.Kind) {
	e := t.open
	if e == nil {
		return
	}
	t.open = nil
	if t.goesOn(e, next) {
		e.To = SeatSecond
		if e.From == SeatSecond {
			e.To = SeatLead
		}
	}
	if e.From == SeatLead {
		t.turn.Reply[t.at] = Part{Exchange: e}
		t.live.tell(Event{Kind: Exchanged, Exchange: e})
		t.live.saved.lead(*t.turn)
	} else {
		t.a.came.Reply[t.at] = Part{Exchange: e}
		t.a.tell(Event{Kind: Exchanged, Exchange: e})
		t.live.saved.second(t.a.came)
	}
}

// goesOn reports whether the words of a round are told to the other one in the next round.
func (t *talk) goesOn(e *Exchange, next pair.Kind) bool {
	if t.state.Gone || e.Result == ExchangeNotReached || e.Result == ExchangeStopped {
		return false
	}
	if e.From != SeatSecond || next != pair.Work || e.Result == ExchangeNothing {
		return false
	}
	return t.mayHear(t.turn.Engine)
}

// mayHear reports whether an engine may be told the words of the round that is over.
func (t *talk) mayHear(engine string) bool {
	return t.h.replay(engine).Check(append([]string{t.turn.ID}, t.turn.sources()...), t.live.sent, t.turn.Text, t.words.Text)
}

func (t *talk) leader() pair.Model {
	return pair.Model{Engine: t.turn.Facts.Engine, Name: t.turn.Facts.Model}
}

func (t *talk) adviser() pair.Model {
	return pair.Model{Engine: t.a.facts.Engine, Name: t.a.facts.Model}
}

// askAdviser gets one round of the adviser.
func (t *talk) askAdviser(kind pair.Kind) {
	t.live.tell(Event{Kind: Progress, Text: adviserLine})
	t.begins(kind, SeatSecond)
	w := t.words
	w.Lead, w.Adviser = t.leader().Whole(), t.adviser().Whole()
	r := &asking{text: pair.Tell(kind, w), first: kind == pair.Guidance, hold: pair.NewHold(false), within: t.h.within.guidance}
	if r.first {
		t.a.tell(Event{Kind: Progress, Text: sendingLine})
	}
	var result reply.Result
	late := false
	if result.Failure = t.h.stillLimited(*t.m.Second, t.a.facts.Engine); result.Failure == "" {
		result, late = t.h.ask(t.second, t.a, t.m, t.isNew, t.turn.Facts, r)
	} else {
		result.Limit = &reply.Limit{}
	}
	t.a.add(result)
	said, became := textOf(t.a.parts(result)), pair.Said
	switch {
	case late:
		if said, became = pair.Whole(said), pair.Guided; said == "" {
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
		became = fits(became, said)
	}
	if became == pair.NotReached {
		if result.Failure == "" {
			result = reply.Result{Failure: t.open.Why}
		}
		t.a.failed = &result
	}
	t.words = pair.Words{Text: said, CutShort: t.open.CutShort}
	t.was(kind, became)
}

// fits is a verdict of the guidance, which can only be that there is some or none.
func fits(verdict pair.Result, said string) pair.Result {
	switch verdict {
	case pair.Said, pair.NotReached, pair.Nothing:
		return verdict
	}
	if said == "" {
		return pair.Nothing
	}
	return pair.Guided
}

// askLead gets one round of the lead.
func (t *talk) askLead(stop context.Context, kind pair.Kind) {
	live, turn := t.live, t.turn
	w := t.words
	w.Adviser = t.adviser().Whole()
	live.round = round{hold: pair.NewHold(true)}
	if n := len(t.state.Rounds); n > 0 && t.open == nil && t.told() {
		live.round.advice = pair.Tell(kind, w)
	}
	live.continuing, live.arrived, live.from = false, "", left{}
	t.begins(kind, SeatLead)
	live.tell(Event{Kind: Progress, Text: sendingLine})
	result := t.h.replies(stop, live, t.m, t.isNew, turn)
	turn.Reply = append(turn.Reply, convertParts(result.Parts, live.given)...)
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
		if words, asked := live.round.hold.Asked(); asked {
			became, t.words = pair.Asked, pair.Words{Text: words}
		}
	}
	t.done = became == pair.WentOn
	t.was(kind, became)
}

// told reports whether the last round of the adviser is for the lead.
func (t *talk) told() bool {
	for _, p := range slices.Backward(t.a.came.Reply) {
		if p.Exchange != nil {
			return p.Exchange.To == SeatLead
		}
	}
	return false
}

// ends tells the end of both and puts the adviser's reply into the turn.
func (t *talk) ends(stop context.Context) Event {
	live, turn := t.live, t.turn
	t.closes(pair.Over)
	live.desk.Close()
	last := turn.ends(live, t.ended)
	if !heard(turn.Reply) { // the lead was not asked, so its session stays as it is
		turn.EngineSession, turn.ReplayRevision = t.h.keptSession(live, t.m, t.isNew)
	}
	live.ended(SeatLead)
	live.ended(SeatSecond)
	t.h.tellEnd(live, last, turn.Facts)
	r, ended := t.a.ends(t.second.Err() != nil)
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
		for ev := range in {
			switch ev.Kind {
			case TextPiece:
				if ev.Text = hold.Add(ev.Text); ev.Text == "" {
					continue
				}
			case Progress, TriesAgain, CommandQuiet, ContextFilled, StepsTold, ModeChanged, Note:
			case Thinking:
				if ev.On {
					give(out, hold.Flush())
				}
			default:
				give(out, hold.Flush())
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
