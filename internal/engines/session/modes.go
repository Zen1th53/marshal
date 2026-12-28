package session

import (
	"context"
	"errors"
	"slices"
	"time"
)

// modeLimit is how long an engine may take to change its mode.
const modeLimit = 30 * time.Second

// Modes are the permission modes of an engine, in its own words and order.
type Modes struct {
	List  []Choice
	Usual string // the one that a session starts in by itself
	Now   string // the one of the open session
}

func (m Modes) same(other Modes) bool { return m.Now == other.Now && slices.Equal(m.List, other.List) }

// Documented are the modes that are known of an engine without a session.
func Documented(engine string) (m Modes) {
	k := kinds[engine]
	for _, one := range k.modes {
		m.List = append(m.List, Choice{ID: one[0], Name: one[1], About: one[2]})
	}
	m.Usual = k.usualMode
	return m
}

// Free reports whether an engine changes files in a mode without asking. A mode that is not
// known counts as one that asks.
func Free(engine, mode string) bool { return slices.Contains(kinds[engine].free, mode) }

// Carries reports whether an engine keeps its effort when the model is changed, where the
// other model has it too.
func Carries(engine string) bool { return kinds[engine].carries }

// Title is the name of an engine for the screen.
func Title(engine string) string { return kinds[engine].title }

// Runs is the name of the model that a choice of an engine stands for; mostly its own.
func Runs(engine, id, name, about string) string {
	if stands := kinds[engine].standsFor; stands != nil {
		return first(stands(id, about), name)
	}
	return name
}

// Modes are what the open session tells.
func (s *Session) Modes() Modes {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.modes()
}

func (s *Session) modes() Modes {
	o := s.optionLocked(Mode)
	return Modes{List: slices.Clone(o.choices), Usual: s.usual, Now: o.current}
}

// SetMode changes the mode of the open session, also during an answer. The engine can
// take another one instead, so what holds then is returned. The error is a *Problem.
func (s *Session) SetMode(ctx context.Context, mode string) (Modes, error) {
	ctx, cancel := context.WithTimeout(ctx, modeLimit)
	defer cancel()
	if s.order.Advises && mode != s.kind.reads {
		return s.Modes(), &Problem{Text: s.kind.title + " only advises here, so it stays in the mode in which it only reads."}
	}
	err := s.changes(ctx)
	if err == nil {
		defer s.changed()
		err = s.Choose(ctx, Mode, mode)
	}
	if err != nil {
		var known *Problem
		switch {
		case errors.As(err, &known):
			return s.Modes(), known
		case ctx.Err() != nil:
			return s.Modes(), &Problem{Text: s.kind.title + " did not confirm the mode change in time."}
		case !s.Alive():
			return s.Modes(), &Problem{Text: "This conversation with " + s.kind.title + " has ended."}
		}
		return s.Modes(), &Problem{Text: s.failure(err).text}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.told = s.modes() // the caller learns it from here
	s.wanted = s.told.Now
	return s.told, nil
}

// moved tells a change that the engine made by itself. Session.mu is held, so another
// goroutine does it; of changes in quick succession the last one is told.
func (s *Session) moved() {
	if !s.ready || s.choosing {
		return
	}
	if now := s.optionLocked(Mode).current; now != s.told.Now {
		s.wanted = now
	}
	if s.order.ModesChanged == nil || s.modes().same(s.told) {
		return
	}
	go func() {
		s.telling.Lock()
		defer s.telling.Unlock()
		s.mu.Lock()
		now := s.modes()
		news := !now.same(s.told)
		s.told = now
		s.mu.Unlock()
		if news {
			s.order.ModesChanged(now)
		}
	}()
}
