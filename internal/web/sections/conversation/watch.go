package conversation

import (
	"context"
	"slices"
	"strings"
	"time"
)

const (
	watchEvery = 200 * time.Millisecond // how often a running reply is looked for
	listEvery  = 25                     // and every how many times a reply that has ended already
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
		if !c.followOther(t) && n%listEvery == 0 && (c.wentOn(t) || c.waitsCut(t)) {
			c.catchUp(t, nil, func() {})
		}
	}
}

// followOther shows the reply that another window started in t. It is false when
// none runs there.
func (c *Chat) followOther(t *talk) bool {
	ctx, cancel := context.WithCancel(c.ctx)
	events, runs := c.needs.Follow(ctx, t.kept)
	if !runs {
		cancel()
		return false
	}
	c.catchUp(t, func(last *turn) bool {
		if last == nil || !last.live {
			return false // it is not kept yet; the next look finds it
		}
		c.join(ctx, cancel, t, last, events)
		return true
	}, cancel)
	return true
}

// waitsCut reports whether t asks about a message that was cut off. Another window
// can answer that, which does not count as using the conversation.
func (c *Chat) waitsCut(t *talk) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return t.cutOff != ""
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

// RefreshRemarks reads what was saved beside the turns of a conversation since it was read,
// such as a line at Accept, without replacing a streaming reply.
func (c *Chat) RefreshRemarks(id string) {
	if !slices.Contains(c.held(), id) {
		return
	}
	kept, err := c.needs.Open(id)
	if err != nil {
		return
	}
	changed := false
	c.mu.Lock()
	for t := range c.here() {
		changed = t.kept == id && t.remarks(kept) || changed
	}
	c.mu.Unlock()
	if changed {
		c.changed()
	}
}

// Forgotten reads anew which turns engines are no longer told, after the user forgot
// something in whatever window.
func (c *Chat) Forgotten() {
	c.mu.Lock()
	for t := range c.here() {
		if r := t.last(); r != nil && c.replying[t] {
			r.forgot = true // whether engines are told it is known only at its end
		}
	}
	c.mu.Unlock()
	for _, id := range c.held() {
		c.RefreshRemarks(id)
	}
}

// here are the conversations that this window has: the open one, and those whose reply is on
// its way. It needs mu.
func (c *Chat) here() map[*talk]bool {
	all := map[*talk]bool{c.open: true}
	for t := range c.replying {
		all[t] = true
	}
	return all
}

// held are the kept IDs of those.
func (c *Chat) held() (ids []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for t := range c.here() {
		if t.kept != "" {
			ids = append(ids, t.kept)
		}
	}
	return ids
}

// Lines are only appended, and a Forget cannot be undone. So an older concurrent read takes
// nothing away.
func (t *talk) remarks(kept []Turn) bool {
	byID := make(map[string]*turn)
	for _, r := range t.turns {
		if r.kept != "" {
			byID[r.kept] = r
		}
	}
	changed := false
	for i, k := range kept {
		if len(k.After) == 0 && !k.Withheld {
			continue
		}
		r := byID[k.ID]
		if k.ID == "" && i < len(t.turns) && t.turns[i].old {
			r = t.turns[i]
		} else if k.ID != "" && r == nil && i < len(t.turns) {
			// A locally sent turn may still be waiting for its saved ID.
			if candidate := t.turns[i]; !candidate.old && candidate.kept == "" && strings.TrimSpace(candidate.prompt) == strings.TrimSpace(k.Text) {
				r = candidate
			}
		}
		if r == nil {
			continue
		}
		if len(k.After) > len(r.after) {
			r.after = slices.Clone(k.After)
			changed = true
		}
		if k.Withheld && !r.withheld {
			r.withheld, r.marked, changed = true, true, true
		}
	}
	return changed
}

// catchUp adds the turns that were kept since t was read; those that are here
// stay as they are, but for one that was cut off and that another window has
// settled since. follow takes the last of the new ones when its reply still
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
	old := 0 // how many are here that have no ID
	for _, r := range t.turns {
		if r.old {
			old++
		} else if r.kept != "" {
			here[r.kept] = true
		}
	}
	onlyOld := !slices.ContainsFunc(kept, func(k Turn) bool { return k.ID != "" })
	var more []*turn
	var again *turn // the one that was cut off, sent once more under its own ID
	settled := t.remarks(kept)
	for i, k := range kept {
		// Without an ID only its place tells a turn. Such turns come first, and more of
		// them can only have come where there are no others.
		if k.ID == "" && (i < old || old > 0 && !onlyOld) {
			continue
		}
		if here[k.ID] {
			if k.ID == t.cutOff && !k.undecided() {
				r := c.keptTurn(k)
				c.nameAbout(t, r)
				if r.live {
					again = r
					continue
				}
				t.putBack(r)
				t.fill(k.Facts)
				settled = true
			}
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
	} else if again != nil && follow != nil {
		t.putBack(again)
		last = again
	}
	followed := follow != nil && follow(last)
	if len(more) > 0 && last.live && !followed {
		// It has only just ended. The next look reads its end.
		more, t.lately = more[:len(more)-1], time.Time{}
	}
	t.turns = append(t.turns, more...)
	if len(more) > 0 {
		t.cutOff = "" // the conversation went on, so nobody asks about it any more
	}
	c.mu.Unlock()
	if !followed {
		leave()
	}
	if followed || settled || len(more) > 0 {
		c.changed()
	}
}

// putBack takes the place of the turn with the same kept ID, which nobody has to
// decide about any more.
func (t *talk) putBack(r *turn) {
	for i, old := range t.turns {
		if old.kept == r.kept {
			r.id, t.turns[i] = old.id, r
		}
	}
	t.cutOff = ""
}

// sentHere is the turn of this window that was kept as k, whose ID nobody told.
func (t *talk) sentHere(k Turn) *turn {
	for _, r := range t.turns {
		if r.kept == "" && !r.old && strings.TrimSpace(r.prompt) == strings.TrimSpace(k.Text) {
			return r
		}
	}
	return nil
}

func (c *Chat) watchRemarks(ids <-chan string) {
	defer c.running.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case id, ok := <-ids:
			if !ok {
				return
			}
			if id != "" {
				c.RefreshRemarks(id)
			}
		}
	}
}
