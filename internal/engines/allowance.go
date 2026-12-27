package engines

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/limits"
)

// Limit is how much of one window of an account's allowance is used.
type Limit struct {
	Engine, Title string        // as in Engine
	Name          string        // the window in the engine's words, such as "5h limit" or "Fable weekly"; it says all, so Pool is not put beside it
	Used          float64       // percent
	Window        time.Duration // 0 is not known
	Resets        time.Time     // zero is not known

	Pool   string    // what the window is for when it is not for all, such as "Fable" or "Extra usage"
	Source string    // who told the figure, for the screen
	Asked  time.Time // when
}

const (
	// limitsWait is how long one engine may take to tell its limits.
	limitsWait = 8 * time.Second
	// learnMore is how long a list of models waits for the limits.
	learnMore = 2 * time.Second
	// refusedWait is how long the end of a reply that a limit refused waits for them.
	refusedWait = 3 * time.Second
)

// Limits asks the engines that have an open session for the limits of the account
// that it uses, and tells of the usual account of the others what was told last. It
// starts nothing, so an engine that was never asked is not in the list, and one that
// does not tell its limits neither; Check asks anew. A window that has been reset since
// it was told is left out.
func (h *Head) Limits(ctx context.Context) (all []Limit) {
	ctx, cancel := context.WithTimeout(ctx, limitsWait)
	defer cancel()
	asked, in := map[key]bool{}, map[string]bool{}
	for _, one := range h.alive() {
		if !asked[one.who] {
			h.askLimits(ctx, one)
			asked[one.who], in[one.who.engine] = true, true
		}
	}
	for _, a := range h.Accounts() {
		if a.Usual && !in[a.Engine] || asked[key{a.Engine, a.key()}] {
			all = append(all, a.Limits...)
		}
	}
	return all
}

// askLimits asks one open engine for its limits and keeps the answer. An answer
// without any window, or none, says that the engine does not know them yet.
func (h *Head) askLimits(ctx context.Context, one *open) {
	began := time.Now()
	if !one.talk.TellsLimits() {
		var saved []limits.Limit
		var at time.Time
		var broken bool
		if one.who.engine == "antigravity" {
			saved, at, broken = limits.SavedAntigravity(began)
		}
		h.mu.Lock()
		f := h.factsOf(one.who)
		if began.Before(f.changed) || began.Before(f.askedAt) {
			h.mu.Unlock()
			return
		}
		f.askedAt, f.unreadable = began, broken
		f.mute = true
		f.limits = nil
		if f.signIn == SignedIn && at.After(f.changed) && !at.Before(f.limitsAt) {
			f.limits, f.limitsAt = saved, at
		}
		h.mu.Unlock()
		return
	}
	raw, err := one.talk.Quota(ctx)
	if ctx.Err() != nil {
		return
	}
	var found []limits.Limit
	if err == nil {
		found = limits.Read(raw)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.factsOf(one.who)
	if f.signIn == SignedOut || began.Before(f.changed) || began.Before(f.askedAt) {
		return
	}
	f.askedAt, f.unreadable = began, false
	if f.mute {
		f.limits, f.limitsAt = nil, time.Time{}
	}
	f.mute = false
	f.silent = len(found) == 0
	if len(found) > 0 {
		f.limits, f.limitsAt = found, time.Now()
	}
}

// askRefused reads the figures of an account again that has just refused a message.
func (h *Head) askRefused(one *open) {
	ctx, cancel := context.WithTimeout(h.life, refusedWait)
	defer cancel()
	h.askLimits(ctx, one)
}

// learn asks one open engine for everything that it tells about the account.
func (h *Head) learn(ctx context.Context, one *open) {
	ctx, cancel := context.WithTimeout(ctx, limitsWait)
	defer cancel()
	one.talk.AskAccount(ctx)
	h.askLimits(ctx, one)
}
