package session

import (
	"context"
	"errors"
	"slices"
	"time"
)

// modelLimit is how long an engine may take to change its model, with all that follows.
const modelLimit = 30 * time.Second

// began is what the engine took by itself when the session was opened.
type began struct{ model, effort string }

// SetModel changes the model and the effort of the open session, between two answers.
// Afterwards it is as if it had been opened with them, in the mode that it was in: "" is
// what an opening without them takes. usual tells the effort that is known to be the usual
// one of a model, or "". A model can take another mode with it, so what holds then is
// returned. The error is a *Problem; the session may then be set to anything, so
// it is closed and another one opened.
func (s *Session) SetModel(ctx context.Context, model, effort string, usual func(model string) string) (Modes, error) {
	ctx, cancel := context.WithTimeout(ctx, modelLimit)
	defer cancel()
	if s.changes(ctx) != nil {
		return s.Modes(), &Problem{Text: s.changing()}
	}
	defer s.changed()
	s.mu.Lock()
	problem := ""
	switch {
	case s.gone || s.closing:
		problem = "This conversation with " + s.kind.title + " has ended."
	case s.turn != nil:
		problem = s.kind.title + " is still answering, so its model cannot be changed now."
	}
	if problem != "" {
		defer s.mu.Unlock()
		return s.modes(), &Problem{Text: problem}
	}
	s.choosing = true
	s.mu.Unlock()
	err := s.setModel(ctx, model, effort, usual)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.choosing = false
	if err == nil {
		err = s.chosen(first(model, s.kind.model))
	}
	s.told = s.modes() // the caller learns it from here
	if err == nil {
		return s.told, nil
	}
	var known *Problem
	switch {
	case errors.As(err, &known):
	case ctx.Err() != nil:
		known = &Problem{Text: s.kind.title + " did not confirm the new settings in time."}
	case s.gone || s.closing:
		known = &Problem{Text: "This conversation with " + s.kind.title + " has ended."}
	default:
		known = &Problem{Text: s.failure(err).text}
	}
	return s.told, known
}

// changes waits until no other change of the mode or the model runs, or for the end of ctx.
// After it changed is called.
func (s *Session) changes(ctx context.Context) error {
	select {
	case s.change <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Session) changed() { <-s.change }

func (s *Session) changing() string { return s.kind.title + " is still changing its model." }

func (s *Session) setModel(ctx context.Context, model, effort string, usual func(model string) string) error {
	s.mu.Lock()
	own, mode, chosen := s.first, s.wanted, s.wanted != ""
	before := began{s.optionLocked(Model).current, s.optionLocked(Effort).current}
	if !chosen {
		mode = s.usual
	}
	s.mu.Unlock()
	if err := s.pickModel(ctx, first(model, s.kind.model, own.model), model != ""); err != nil {
		return err
	}
	var err error
	if effort != "" {
		err = s.pin(ctx, effort)
	} else {
		err = s.unpin(ctx, usual, own, before)
	}
	if err != nil {
		return err
	}
	// The model before this one may have taken another mode with it.
	if now := s.option(Mode); mode != "" && now.current != mode && (chosen || nameIn(now.choices, mode) != "") {
		return s.Choose(ctx, Mode, mode)
	}
	return nil
}

// pin sets an effort that somebody chose.
func (s *Session) pin(ctx context.Context, effort string) error {
	if s.Current(Effort) != effort {
		if err := s.Choose(ctx, Effort, effort); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pinned = true
	return nil
}

// byItself is the value with which Claude Code goes back to an effort of its own.
const byItself = "default"

// unpin goes back to the effort that the engine takes by itself for the model that is set.
// usual tells the one that is known of a model, or "". own is what it took at the opening,
// and before is what was set until the model was changed.
func (s *Session) unpin(ctx context.Context, usual func(model string) string, own, before began) error {
	s.mu.Lock()
	pinned, now := s.pinned, s.optionLocked(Effort)
	s.mu.Unlock()
	has := func(effort string) bool {
		return slices.ContainsFunc(now.choices, func(c Choice) bool { return c.ID == effort })
	}
	model := s.Current(Model)
	want := usual(model)
	switch {
	case len(now.choices) == 0 || !pinned && has(byItself):
		return nil
	case pinned && s.order.Effort != "" && s.kind.meta != nil: // the engine was started with it
		return &Problem{Text: s.kind.title + " cannot go back to its usual effort in this conversation."}
	case has(byItself):
		want = byItself
	case has(want):
	case model != before.model && !s.kind.carries && (!pinned || now.current != before.effort):
		want = now.current // it has just taken the one of this model
	case has(own.effort) && (s.kind.carries || model == own.model):
		want = own.effort
	case pinned: // nobody knows which one it would take
		return &Problem{Text: s.kind.title + " cannot go back to its usual effort in this conversation."}
	default:
		return nil
	}
	if now.current != want {
		if err := s.Choose(ctx, Effort, want); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pinned = false
	return nil
}

// chosen notes what holds after the choices, and what is to be said about it. Session.mu is
// held.
func (s *Session) chosen(model string) error {
	s.told, s.notes = s.modes(), nil
	if s.order.Advises && s.told.Now != s.kind.reads {
		return s.kind.noAdvice()
	}
	if s.kind.swaps != nil {
		if sentence := s.kind.swaps(s.told.Now, model); sentence != "" {
			s.notes = append(s.notes, sentence)
		}
	}
	if wanted, now := s.wanted, s.told.Now; wanted != "" && now != wanted {
		s.notes = append(s.notes, s.kind.title+" did not take the mode "+first(nameIn(s.told.List, wanted), wanted)+
			" and is in "+first(nameIn(s.told.List, now), now)+" instead.")
	}
	return nil
}
