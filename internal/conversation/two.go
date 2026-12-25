package conversation

import (
	"context"

	"github.com/Zen1th53/marshal/internal/conversation/pair"
)

// answerInPair gets the replies to a message where two models are chosen, puts them into
// the turn and returns the last event. Both run side by side in one stream, and the end of
// one is not the end of the other.
func (h *Head) answerInPair(stop context.Context, live *running, m Message, isNew bool, noMode error, turn *Turn) Event {
	asksLead, asksSecond := m.Who != SeatSecond, m.Who != SeatLead
	live.adding.Lock()
	live.paired = true
	live.adding.Unlock()
	live.both = asksLead && asksSecond
	live.tell(Event{Kind: Thinking}) // from here on each has its own

	// Both can be stopped before the first of them begins.
	stops := map[Seat]context.Context{}
	for who, asked := range map[Seat]bool{SeatLead: asksLead, SeatSecond: asksSecond} {
		if asked {
			one, end := context.WithCancel(stop)
			defer end()
			stops[who] = one
			live.mu.Lock()
			live.stops[who] = end
			live.mu.Unlock()
		}
	}

	second := make(chan SecondReply, 1)
	if asksSecond {
		lead := turn.Facts
		go func() {
			r := h.advise(stops[SeatSecond], live, m, isNew, lead)
			live.ended(SeatSecond)
			if asksLead { // it is not lost when Marshal ends before the lead does
				live.saved.second(r)
			}
			second <- r
		}()
	}

	var last Event
	if asksLead {
		live.seat = SeatLead
		live.tell(Event{Kind: VoiceStarted, Facts: turn.Facts})
		live.tell(Event{Kind: Thinking, On: true})
		last = h.answers(stops[SeatLead], live, m, isNew, noMode, turn)
		live.ended(SeatLead)
		if live.thinking {
			live.tell(Event{Kind: Thinking})
		}
		ended := last
		ended.Kind, ended.Facts = VoiceEnded, turn.Facts
		if turn.Failure != "" && turn.Second != nil {
			ended.Silent = silent(SeatLead, turn.Failure, *turn, h.factsOfSecond(turn.Second, live))
			turn.Silent = append(turn.Silent, *ended.Silent)
		}
		live.tell(ended)
		last.Limit = nil
		live.saved.lead(*turn) // the second may still go on
	}
	if asksSecond {
		r := <-second
		turn.SecondReply = &r
		if r.Failure != "" {
			turn.Silent = append(turn.Silent, *silent(SeatSecond, r.Failure, *turn, r.Facts))
		}
		if !asksLead {
			live.desk.Close()
			last = turn.onlySecond(r)
			turn.EngineSession = h.keptSession(live, m, isNew)
		}
	}
	return last
}

// ended notes that the reply of one of the two has ended.
func (live *running) ended(who Seat) {
	live.mu.Lock()
	defer live.mu.Unlock()
	delete(live.stops, who)
}

// inPair reports whether two models are chosen in the running turn.
func (live *running) inPair() bool {
	live.adding.Lock()
	defer live.adding.Unlock()
	return live.paired
}

// onlySecond ends a turn in which only the second was asked.
func (t *Turn) onlySecond(r SecondReply) Event {
	t.State, t.CutOff, t.EndedByMarshal = r.State, false, r.EndedByMarshal
	t.Failure, t.Button, t.SignIn, t.Missing = r.Failure, r.Button, r.SignIn, r.Missing
	t.Useless, t.Limited = r.Useless, r.Limited
	t.Facts.Duration = r.Facts.Duration
	if r.State == TurnFailed {
		return Event{Kind: Failed, Text: r.Failure, Button: r.Button, SignIn: r.SignIn, Missing: r.Missing, Useless: r.Useless, Limited: r.Limited}
	}
	return Event{Kind: Finished, Facts: r.Facts, Stopped: r.State == TurnStopped, EndedByMarshal: r.EndedByMarshal}
}

// keptSession is the lead's session, which stays as it is while only the second answers.
func (h *Head) keptSession(live *running, m Message, isNew bool) string {
	earlier, err := h.earlier(m.Conversation, live.turn, isNew)
	if err != nil {
		return ""
	}
	if from := h.resume(earlier, nil, m); !from.Copy {
		return from.Session
	}
	return ""
}

func (h *Head) factsOfSecond(v *Voice, live *running) Facts {
	f := Facts{Sent: live.sent}
	f.Engine, f.Model = h.titles(v.Engine, v.Model)
	return f
}

// silent says which of the two gave no whole reply.
func silent(who Seat, why string, t Turn, second Facts) *Silent {
	one, other, goOn := pair.Model{Engine: t.Facts.Engine, Name: t.Facts.Model}, pair.Model{Engine: second.Engine, Name: second.Model}, SeatSecond
	if who == SeatSecond {
		one, other, goOn = other, one, SeatLead
	}
	text, button := pair.Silent(one, why, other)
	return &Silent{Voice: who, Text: text, GoOnWith: goOn, Button: button}
}
