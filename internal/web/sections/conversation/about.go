package conversation

import "time"

const near = 2 * time.Second // so far apart two clocks tell one moment

// aboutSent is a message of this window that went out with a place on the map.
// What is kept of a message may leave the name of the place out.
type aboutSent struct {
	talk       *talk
	turn       *turn // nil while it is only known that it was given on
	text, name string
	about      string // what the engine is told of it
	sent       time.Time
}

// shownName is the name of what a message is about, or "" when it is about nothing.
func (g goods) shownName() string {
	if g.name == "" && g.about != "" {
		return "a place on the map"
	}
	return g.name
}

func (a *aboutSent) in(t *talk) bool {
	return a.talk == t || a.talk.kept != "" && a.talk.kept == t.kept
}

// same reports whether both are one message, whose ID the window may not know.
func (r *turn) same(other *turn) bool {
	if r.kept != "" && other.kept != "" {
		return r.kept == other.kept
	}
	return !r.started.IsZero() && !other.started.IsZero() && r.started.Sub(other.started).Abs() < near
}

// nameAbout gives a turn that was read the name of the place it is about, when
// this window sent it. It needs mu.
func (c *Chat) nameAbout(t *talk, r *turn) {
	if r.with.name != "" {
		return
	}
	for _, a := range c.about {
		if !a.in(t) || a.text != r.prompt {
			continue
		}
		if a.turn == nil {
			if !r.started.IsZero() && r.started.Before(a.sent.Add(-near)) {
				continue // the same words, sent earlier
			}
			a.turn = r // the oldest one goes out first
		} else if !a.turn.same(r) {
			continue
		}
		r.with.name = a.name
		return
	}
}

// sharedAbout is the same for a message that waits where every window sees it. It
// needs mu.
func (c *Chat) sharedAbout(t *talk, m Queued) string {
	name := m.About
	for _, a := range c.about {
		if name == "" && a.turn == nil && a.in(t) && a.text == m.Text {
			name = a.name
		}
	}
	if name == "" {
		return ""
	}
	return " · About " + name
}
