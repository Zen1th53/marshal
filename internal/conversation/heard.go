package conversation

import (
	"slices"
	"time"
)

// A window names the models with each message. When others were chosen in another window a
// moment ago, it may not have heard of that yet, and names those from before.

// hearing is how long it may take until every window has heard of a choice. The page looks
// once in a second.
const hearing = 3 * time.Second

// leftBehind are the models that answered until others were chosen.
type leftBehind struct {
	Settings
	at time.Time
}

// leaves notes that now is chosen in the place of before.
func (h *Head) leaves(conversation string, before, now Settings) {
	h.mu.Lock()
	defer h.mu.Unlock()
	left := append(h.left[conversation], leftBehind{Settings: before, at: time.Now()})
	left = slices.DeleteFunc(left, func(l leftBehind) bool { // what is chosen again is not left
		return time.Since(l.at) > hearing || sameVoices(l.Settings, now)
	})
	if h.left[conversation] = left; len(left) == 0 {
		delete(h.left, conversation)
	}
}

// heard leaves open who answers a message when its window names what was chosen before and
// has not heard of the choice, so that it goes to those that are chosen now. A window that
// chooses the ones from before again says so with SetVoices first.
func (h *Head) heard(m Message) Message {
	h.mu.Lock()
	old := slices.ContainsFunc(h.left[m.Conversation], func(l leftBehind) bool { return time.Since(l.at) <= hearing && l.names(m) })
	h.mu.Unlock()
	if !old || m.Who == SeatSecond {
		return m
	}
	if now, err := h.GoesOn(m.Conversation); err != nil || now.Engine != m.Engine {
		m.PermissionMode = "" // it was that of the other engine
	}
	m.Engine, m.Account, m.Model, m.Effort, m.Second = "", "", "", "", nil
	return m
}

// names reports whether a message names just these models. What it leaves open fits.
func (l leftBehind) names(m Message) bool {
	fits := func(named, is string) bool { return named == "" || named == is }
	if m.Engine != l.Engine || !fits(m.Account, l.Account) || !fits(m.Model, l.Model) || !fits(m.Effort, l.Effort) {
		return false
	}
	if m.Second == nil {
		return true
	}
	return l.Second != nil && m.Second.Engine == l.Second.Engine && fits(m.Second.Model, l.Second.Model) && fits(m.Second.Effort, l.Second.Effort)
}

func sameVoices(a, b Settings) bool {
	same := func(a, b Voice) bool { return a.Engine == b.Engine && a.Model == b.Model && a.Effort == b.Effort }
	if (a.Second == nil) != (b.Second == nil) || !same(a.voice(), b.voice()) {
		return false
	}
	return a.Second == nil || same(*a.Second, *b.Second)
}
