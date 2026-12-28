package conversation

import (
	"context"
	"slices"
)

// answerInPair gets the reply to a message where two models are chosen, puts it into the turn
// and returns the last event. Asked both, they discuss it: see discuss.
func (h *Head) answerInPair(stop context.Context, live *running, m Message, isNew bool, noMode error, turn *Turn) Event {
	live.adding.Lock()
	live.paired = true
	live.adding.Unlock()
	if m.Who == "" {
		return h.discuss(stop, live, m, isNew, noMode, turn)
	}
	stop, end := context.WithCancel(stop)
	defer end()
	live.mu.Lock()
	live.stops[m.Who] = end
	live.mu.Unlock()
	if m.Who == SeatSecond {
		r := h.advise(stop, live, m, isNew, turn.Facts)
		h.reportsDirect(live, &r)
		turn.SecondReply = &r
		live.desk.Close()
		last := turn.onlySecond(r)
		turn.EngineSession, turn.ReplayRevision = h.keptSession(live, m, isNew)
		return last
	}
	live.seat = SeatLead
	live.tell(Event{Kind: VoiceStarted, Facts: turn.Facts})
	live.tell(Event{Kind: Progress, Text: sendingLine})
	last := h.answers(stop, live, m, isNew, noMode, turn)
	live.ended(SeatLead)
	h.tellEnd(live, last, turn.Facts)
	return last
}

// reportsDirect hands an answer of the adviser alone to Needs.Advised. One that is not taken is
// marked, so that the lead does not hear it with a later message.
func (h *Head) reportsDirect(live *running, r *SecondReply) {
	e := &Exchange{Number: 1, From: SeatSecond, Kind: ExchangeDirect, Result: ExchangeNoVerdict, At: live.sent, Why: r.Failure}
	switch r.State {
	case TurnStopped:
		e.Result = ExchangeStopped
	case TurnFailed:
		e.Result = ExchangeNotReached
	}
	if !h.reports(live, e, textOf(r.Reply)) {
		r.Reply = slices.Concat([]Part{{Exchange: e}}, r.Reply)
	}
}

// tellEnd tells the end of the lead's reply where two models are chosen.
func (h *Head) tellEnd(live *running, last Event, facts Facts) {
	if live.thinking {
		live.tell(Event{Kind: Thinking})
	}
	if last.Kind == Failed {
		h.holdWaiting(live)
	}
	last.Kind, last.Facts = VoiceEnded, facts
	live.tell(last)
}

// ended notes that one of the two says no more in this turn.
func (live *running) ended(who Seat) {
	live.mu.Lock()
	defer live.mu.Unlock()
	delete(live.stops, who)
}

// onlySecond ends a turn in which only the second was asked.
func (t *Turn) onlySecond(r SecondReply) Event {
	t.State, t.CutOff, t.EndedByMarshal = r.State, r.CutOff, r.EndedByMarshal
	t.Failure, t.Button, t.SignIn, t.Missing = r.Failure, r.Button, r.SignIn, r.Missing
	t.AccountGone, t.Useless, t.Limited, t.Held = r.AccountGone, r.Useless, r.Limited, r.Held
	t.Facts.Duration = r.Facts.Duration
	if r.State == TurnFailed {
		return Event{Kind: Failed, Text: r.Failure, Button: r.Button, SignIn: r.SignIn, Missing: r.Missing, AccountGone: r.AccountGone, Useless: r.Useless, Limited: r.Limited, Held: r.Held}
	}
	return Event{Kind: Finished, Facts: r.Facts, Stopped: r.State == TurnStopped, EndedByMarshal: r.EndedByMarshal}
}

// keptSession is the lead's session, which stays as it is while only the second answers.
func (h *Head) keptSession(live *running, m Message, isNew bool) (string, string) {
	earlier, err := h.earlier(m.Conversation, live.turn, isNew)
	if err != nil {
		return "", ""
	}
	p := h.replay(m.Engine)
	if from := h.resume(earlier, nil, m, p); !from.Copy {
		return from.Session, p.Revision
	}
	return "", ""
}

// factsOfSecond names the second as what it was when it answered last with the same choice.
func (h *Head) factsOfSecond(v *Voice, live *running) Facts {
	f := Facts{Sent: live.sent}
	f.Engine, f.Model = h.titles(v.Engine, v.Account, v.Model)
	c, _ := h.open(live.conversation) // a new one has nothing yet
	for _, t := range slices.Backward(c.Turns) {
		if t.SecondReply == nil || t.Second == nil || t.ID == live.turn {
			continue
		}
		if t.Second.Engine == v.Engine && t.Second.Account == v.Account && t.Second.Model == v.Model && t.SecondReply.Facts.Model != "" {
			f.Model = t.SecondReply.Facts.Model
		}
		break
	}
	return f
}
