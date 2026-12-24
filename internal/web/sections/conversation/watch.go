package conversation

import (
	"context"
	"strings"
	"time"
)

const (
	watchEvery = 500 * time.Millisecond // how often a running reply is looked for
	listEvery  = 10                     // and every how many times a reply that has ended already
)

// watch looks whether another window has started a reply in the conversation
// that is open here. That window tells nobody, so it is asked for.
func (c *Chat) watch() {
	defer c.running.Done()
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	for n := 1; ; n++ {
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
		}
		c.mu.Lock()
		t := c.open
		idle := t.kept != "" && t.running() == nil && !c.replying[t]
		c.mu.Unlock()
		if !idle {
			continue
		}
		ctx, cancel := context.WithCancel(c.ctx)
		if events, runs := c.needs.Follow(ctx, t.kept); runs {
			c.catchUp(t, func(last *turn) bool {
				if last == nil || !last.live {
					return false // it is not kept yet; the next look finds it
				}
				c.join(ctx, cancel, t, last, events)
				return true
			}, cancel)
			continue
		}
		cancel()
		if n%listEvery == 0 && c.wentOn(t) {
			c.catchUp(t, nil, func() {})
		}
	}
}

// wentOn reports whether the kept conversation was used since it was read.
func (c *Chat) wentOn(t *talk) bool {
	all, err := c.needs.Conversations()
	if err != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range all {
		if s.ID == t.kept && !s.Last.Equal(t.lately) {
			t.lately = s.Last
			return true
		}
	}
	return false
}

// catchUp adds the turns that were kept since t was read; those that are here
// stay as they are. follow takes the last of the new ones when its reply still
// runs. leave is called when nothing is followed.
func (c *Chat) catchUp(t *talk, follow func(last *turn) bool, leave func()) {
	kept, err := c.needs.Open(t.kept)
	c.mu.Lock()
	if err != nil || c.open != t || t.running() != nil || c.replying[t] {
		c.mu.Unlock()
		leave()
		return
	}
	here := map[string]bool{}
	for _, r := range t.turns {
		here[r.kept] = true
	}
	var more []*turn
	for _, k := range kept {
		if here[k.ID] {
			continue
		}
		if mine := t.sentHere(k); mine != nil {
			mine.kept = k.ID
			continue
		}
		r := c.keptTurn(k)
		c.sentBeside(t, r)
		c.nameAbout(t, r)
		more = append(more, r)
		if !r.absent {
			t.heard(k.Engine, k.Mode)
			t.fill(k.Facts)
		}
	}
	var last *turn
	if len(more) > 0 {
		last = more[len(more)-1]
	}
	followed := follow != nil && follow(last)
	if last != nil && last.live && !followed {
		// It has only just ended. The next look reads its end.
		more, t.lately = more[:len(more)-1], time.Time{}
	}
	t.turns = append(t.turns, more...)
	c.mu.Unlock()
	if !followed {
		leave()
	}
	c.changed()
}

// sentHere is the turn of this window that was kept as k, whose ID nobody told.
func (t *talk) sentHere(k Turn) *turn {
	for _, r := range t.turns {
		if r.kept == "" && strings.TrimSpace(r.prompt) == strings.TrimSpace(k.Text) {
			return r
		}
	}
	return nil
}
