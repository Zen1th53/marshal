package tui

import (
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// One limit is one card. While the Marshal's engine is at its limit, the card
// of console_state_cards.go offers another engine or to wait for the reset. The
// notice that this engine cannot plan would ask the same a second time, with a
// command to type and no answer of its own.

type limitAskedState int

const (
	limitNotAsked limitAskedState = iota
	limitOpen                     // its card waits for the owner
	limitWaited                   // the owner chose to wait for the reset
)

// limitAsked reports whether the limit behind the blocker has its own card, or
// had it and was answered.
func (w *Workspace) limitAsked(r marshal.Readiness) limitAskedState {
	if r.Blocker == "" || r.SetupPending || r.SignInNeeded {
		return limitNotAsked
	}
	now := time.Now()
	in := w.v2MarshalInput(now)
	provider := in.marshalProvider()
	// Only a limit makes an installed engine unavailable here (readiness).
	if provider == "" || in.marshalSide(provider).State != "limit" {
		return limitNotAsked
	}
	if w.attachedWindow() {
		v := w.attached.now()
		if slices.ContainsFunc(v.Cards, func(c hostedCard) bool {
			return c.Kind == decisionLimitLow && strings.HasPrefix(c.Key, decisionLimitLow+":"+provider+":")
		}) {
			return limitOpen
		}
		if v.LimitWait == provider {
			return limitWaited
		}
		return limitNotAsked
	}
	s := w.v2CardState()
	s.mu.Lock()
	open := s.state.low != nil && s.state.low.provider == provider
	s.mu.Unlock()
	switch {
	case open:
		return limitOpen
	case w.limitWaitedFor(now) == provider:
		return limitWaited
	}
	return limitNotAsked
}

// limitWaitedFor is the engine whose present limit the owner chose to wait for.
func (w *Workspace) limitWaitedFor(now time.Time) string {
	l := limitLowOf(w.v2MarshalInput(now), now)
	if l == nil {
		return ""
	}
	s := w.v2CardState()
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.state.waiting, l.same) {
		return l.provider
	}
	return ""
}

// applyReadinessOnce is applyReadiness, without the notice of a limit that has
// its own card.
func (w *Workspace) applyReadinessOnce(b *vm.Board, r marshal.Readiness, probed bool) {
	asked := w.limitAsked(r)
	if asked != limitNotAsked {
		r.Blocker = ""
	}
	applyReadiness(b, r, probed)
	if b.Top.State != "READY" {
		return
	}
	switch asked {
	case limitOpen:
		b.Top.State, b.Top.StateTone = "YOUR TURN", vm.ToneWarn
	case limitWaited:
		b.Top.State, b.Top.StateTone = "PAUSED", vm.ToneWarn
	}
}
