package engines

import (
	"maps"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session"
)

// Antigravity gives each group of its models a limit of its own and tells no figures. All
// that is known of one is that it refused a message, and mostly when it is free again.

// spent is a group whose limit is used up. free is zero when that was not told.
type spent struct{ at, free time.Time }

// spentAtLeast is how long a refusal counts that did not say when the limit is free again:
// the length of the shortest window.
const spentAtLeast = 5 * time.Hour

func (s spent) over(now time.Time) bool {
	if s.free.IsZero() {
		return now.Sub(s.at) >= spentAtLeast
	}
	return !s.free.After(now)
}

func (h *Head) groupUsedUp(who key, l session.Limit) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.factsOf(who)
	if f.spent == nil {
		f.spent = map[string]spent{}
	}
	f.spent[l.Pool] = spent{time.Now(), l.Resets}
}

// groupsOf are the groups of the models that an account offers. Head.mu is held.
func (h *Head) groupsOf(who key) (all []string) {
	if h.book != nil {
		for _, m := range h.book.Last(who.String()).Models {
			if group := session.Group(who.engine, m.ID); group != "" && !slices.Contains(all, group) {
				all = append(all, group)
			}
		}
	}
	if len(all) == 0 {
		return session.Groups(who.engine)
	}
	return all
}

// fillGroups adds the used-up groups. Only when no group is left the account is full,
// until the first one is free again.
func (a *Account) fillGroups(f facts, groups []string, now time.Time) {
	left, first, known := len(groups), time.Time{}, true
	for _, group := range slices.Sorted(maps.Keys(f.spent)) {
		s := f.spent[group]
		if s.over(now) {
			continue
		}
		a.NoLimits = ""
		a.Limits = append(a.Limits, Limit{Engine: a.Engine, Title: a.Title, Name: group + " models", Used: 100, Resets: s.free,
			Account: a.key(), Pool: group, Source: "Told by " + a.Title + " when it refused a message", Asked: s.at})
		if !slices.Contains(groups, group) {
			continue
		}
		left--
		if known = known && !s.free.IsZero(); known && (first.IsZero() || s.free.Before(first)) {
			first = s.free
		}
	}
	if len(groups) == 0 || left > 0 || a.Full {
		return
	}
	if a.Full = true; known {
		a.Free = first
	}
}

// RoomFor reports whether a message to a model can be worth a try: no limit that would
// refuse it is known to be used up. It differs from Account.Full where groups of models
// have limits of their own, as with Antigravity. account is empty for the usual one, and
// model for the one that the engine takes by itself. It asks no engine.
func (h *Head) RoomFor(engine, account, model string) bool {
	who, _, err := h.whose(engine, account)
	if err != nil || h.account(who).Full {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if model == "" && h.book != nil {
		model = h.book.Last(who.String()).Current
	}
	group := session.Group(engine, model)
	for name, s := range h.factsOf(who).spent {
		// Of a model that is not known it cannot be told whose limit it uses.
		if (group == "" || group == name) && !s.over(time.Now()) {
			return false
		}
	}
	return true
}
