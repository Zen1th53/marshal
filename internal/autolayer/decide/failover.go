package decide

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/store"
)

// Provider is what is known about one provider that could take over work.
type Provider struct {
	ID        string // as it is written in the failover order
	Enabled   bool   // the owner's switch
	Installed Reading[bool]
	SignedIn  Reading[bool]
	// Paused reports a pause for any reason, such as repeated failures. An
	// unknown one leaves nobody out.
	Paused Reading[bool]
	// Room reports whether the plan has room for the model that would run, on
	// the account in use.
	Room Reading[bool]
	// Left is how much of that limit is left, in percent.
	Left Reading[int]
	// ResetsAt is when the limit resets, if the provider said so. It is written
	// down only: a time that has passed does not prove that there is room.
	ResetsAt Reading[time.Time]
}

// roomMargin is how many percentage points more a provider needs to move ahead
// of one that came first the last time.
const roomMargin = 10

// FailoverOrder chooses which provider takes over at a usage limit: the one with
// the most of its limit left first, then those whose limit is not known. The
// order in use settles ties, and a provider that is not in it is never added.
// The rule moves no work and changes no account.
func FailoverOrder(s Setting, providers []Provider) store.SettingDecision {
	d := begin(s, "failover.order")
	if !open(&d, s) {
		return d
	}
	if d.Effective == value("none") {
		return unknown(d, "No provider in the failover order is switched on.")
	}
	order := listed(d.Effective)
	facts := map[string]Provider{}
	for _, p := range providers {
		facts[p.ID] = p
	}
	var ready []Provider // in the order in use
	for _, id := range order {
		p, found := facts[id]
		if found {
			d.Inputs = append(d.Inputs,
				input(id+".installed", p.Installed),
				input(id+".signed-in", p.SignedIn),
				input(id+".paused", p.Paused),
				input(id+".room", p.Room),
				input(id+".left-percent", p.Left))
			if p.ResetsAt.Known {
				d.Inputs = append(d.Inputs, input(id+".resets-at", Reading[string]{
					Value: p.ResetsAt.Value.UTC().Format(time.RFC3339), Known: true,
					Stale: p.ResetsAt.Stale, Source: p.ResetsAt.Source, At: p.ResetsAt.At}))
			}
		}
		if why := unready(p, found); why != "" {
			d.Rejected = append(d.Rejected, store.SettingDecisionRejected{Value: value(id), Reason: why})
			continue
		}
		ready = append(ready, p)
	}
	switch {
	case len(order) == 0:
		return unknown(d, "The failover order in use could not be read.")
	case len(ready) == 0:
		return unknown(d, "No provider in the order is known to be able to take over now.")
	}

	ranked := slices.Clone(ready)
	slices.SortStableFunc(ranked, func(a, b Provider) int { return b.left() - a.left() })
	kept := false
	if before, ok := reorder(listed(s.previous(d)), ready); ok && settled(before) {
		kept = !slices.EqualFunc(before, ranked, func(a, b Provider) bool { return a.ID == b.ID })
		ranked = before
	}

	ids := make([]string, len(ranked))
	for i, p := range ranked {
		ids[i] = p.ID
	}
	why := ids[0] + " takes over first: "
	switch first := ranked[0]; {
	case len(ranked) == 1:
		why += "no other provider in the order is ready."
	case kept:
		why += "it did last time, and no other provider has clearly more of its limit left."
	case !first.Left.usable():
		why += "no provider's limit is known, so the order in use decides."
	default:
		why += strconv.Itoa(first.Left.Value) + "% of its limit is left, and no other provider is known to have more."
	}
	return propose(d, s, strings.Join(ids, ","), why)
}

// unready says why a provider cannot take over, or returns "".
func unready(p Provider, found bool) string {
	switch {
	case !found:
		return "not-checked"
	case !p.Enabled:
		return "disabled"
	case !p.Installed.usable():
		return "install-unknown"
	case !p.Installed.Value:
		return "not-installed"
	case !p.SignedIn.usable():
		return "sign-in-unknown"
	case !p.SignedIn.Value:
		return "signed-out"
	case p.Paused.usable() && p.Paused.Value:
		return "paused"
	case p.Room.usable() && !p.Room.Value, p.Left.usable() && p.Left.Value <= 0:
		return "no-room"
	}
	return ""
}

// left is the known percentage, or -1 when it is not known.
func (p Provider) left() int {
	if !p.Left.usable() {
		return -1
	}
	return p.Left.Value
}

// reorder puts the ready providers in an earlier order. It reports false when
// the two do not hold the same providers.
func reorder(ids []string, ready []Provider) ([]Provider, bool) {
	if len(ids) != len(ready) {
		return nil, false
	}
	var out []Provider
	for _, id := range ids {
		i := slices.IndexFunc(ready, func(p Provider) bool { return p.ID == id })
		if i < 0 {
			return nil, false
		}
		out = append(out, ready[i])
	}
	return out, true
}

// settled reports whether no provider clearly beats one that comes before it.
func settled(order []Provider) bool {
	for i, before := range order {
		for _, after := range order[i+1:] {
			if after.left() >= 0 && (before.left() < 0 || after.left()-before.left() >= roomMargin) {
				return false
			}
		}
	}
	return true
}

// listed reads a comma-separated order; a repeated name counts once.
func listed(v store.SettingDecisionValue) []string {
	var out []string
	for _, id := range strings.Split(v.Text, ",") {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
