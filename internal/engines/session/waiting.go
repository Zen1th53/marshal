package session

import "time"

// pause is how long nothing may follow a piece of text before the user is told that the
// engine is waited for. Mostly the pieces of an answer follow each other sooner.
const pause = time.Second

// counted hands on the events of a turn and notes what they say about the engine. It is
// called with Session.mu held, as every tell of a turn.
func (s *Session) counted(t *turn, tell func(Event)) func(Event) {
	return func(e Event) {
		t.coming.after(e.Kind, s.kind.silence)
		if t.silence != nil && e.Kind != Waits && e.Kind != Context {
			t.silence.Stop()
			t.silence = nil
		}
		switch e.Kind {
		case Waits, Context: // they do not show what the engine does now
			tell(e)
			return
		case Todo: // neither, but a window can take the line away for it
			tell(e)
			t.awaits = ""
			s.await(t)
			return
		}
		t.steps++
		t.awaits = ""
		tell(e)
		if e.Kind != Text {
			return
		}
		at := t.steps
		t.silence = time.AfterFunc(pause, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if t.steps == at {
				s.await(t)
			}
		})
	}
}

// await tells that the engine has the word and is silent, unless something else is on the
// screen that still goes on: a thought, a step or a question.
func (s *Session) await(t *turn) {
	if t.over || t.stopped || t.thinking || len(t.held) > 0 || len(s.asks) > 0 {
		return
	}
	for _, one := range t.order {
		if !one.ended {
			return
		}
	}
	if t.steps == 0 {
		t.awaiting("Waiting for the first word of " + s.kind.title + "…")
		return
	}
	t.awaiting("Waiting for " + s.kind.title + " to go on…")
}

func (t *turn) awaiting(text string) {
	if text != t.awaits {
		t.awaits = text
		t.tell(Event{Kind: Waits, Text: text})
	}
}
