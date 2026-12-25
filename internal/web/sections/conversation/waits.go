package conversation

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

const (
	waitsEvery = 5 * time.Second // how often other windows are asked for
	cutsLooked = 3               // how many of the last conversations can have been cut off
	cutWaits   = "Marshal was closed before the reply was done. What should happen with your message?"
	cutSecond  = "Marshal was closed before the reply of the second model was done. What should happen with your message?"
	endsKept   = 20
)

// Waiting is a conversation in which a question waits for the user.
type Waiting struct {
	Conversation string
	Title        string
	Question     string
}

// Ended is a reply that has ended while this window was open. State is "done" or
// "failed"; a reply that the user stopped is no news.
type Ended struct {
	ID    string
	Title string
	State string
	At    time.Time
}

// Elsewhere are the conversations in which a question waits, without the open
// one: its question stands on the page.
func (c *Chat) Elsewhere() []Waiting {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []Waiting
	here := map[string]bool{c.open.kept: c.open.kept != ""}
	for t := range c.replying {
		if t == c.open || t.asked == nil {
			// It is followed here, so what another window says of it is older.
			here[t.kept] = true
			continue
		}
		id := t.kept
		if id == "" {
			id = t.page
		}
		here[id] = true
		out = append(out, Waiting{Conversation: id, Title: t.name(), Question: t.asked.Text})
	}
	for _, w := range append(slices.Clone(c.cuts), c.waits...) {
		if !here[w.Conversation] {
			here[w.Conversation] = true
			out = append(out, w)
		}
	}
	slices.SortFunc(out, func(a, b Waiting) int { return strings.Compare(a.Conversation, b.Conversation) })
	return out
}

// Ends are the last replies that have ended, the newest last.
func (c *Chat) Ends() []Ended {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.ends)
}

// keepEnd keeps the end of r. It needs mu.
func (c *Chat) keepEnd(t *talk, r *turn) {
	if r.absent && r.second != nil {
		r = r.second
	}
	state := map[string]string{"complete": "done", "failed": "failed"}[r.state]
	if state == "" {
		return
	}
	c.ends = append(c.ends, Ended{ID: r.id, Title: t.name(), State: state, At: time.Now()})
	if n := len(c.ends) - endsKept; n > 0 {
		c.ends = c.ends[n:]
	}
}

// name is the first line of what the user said first.
func (t *talk) name() string {
	for _, r := range t.turns {
		first, _, _ := strings.Cut(strings.TrimSpace(r.prompt), "\n")
		if short := []rune(first); len(short) > 80 {
			return string(short[:79]) + "…"
		}
		if first != "" {
			return first
		}
	}
	return ""
}

// askCuts finds the conversations whose last reply was cut off by the end of Marshal,
// so that the first page can say it. They are asked for until each is settled, in
// whatever window.
func (c *Chat) askCuts() {
	defer c.running.Done()
	all, err := c.needs.Conversations()
	if err != nil {
		return // each still says it when it is opened
	}
	var cuts []Waiting
	for _, s := range all[:min(len(all), cutsLooked)] {
		if !s.ReadOnly {
			cuts = append(cuts, Waiting{Conversation: s.ID, Title: s.Title})
		}
	}
	tick := time.NewTicker(waitsEvery)
	defer tick.Stop()
	for {
		said := map[string]string{}
		cuts = slices.DeleteFunc(cuts, func(w Waiting) bool {
			turns, err := c.needs.Open(w.Conversation)
			if err == nil && len(turns) > 0 && turns[len(turns)-1].cutsSecond() {
				said[w.Conversation] = cutSecond
			}
			return err != nil || len(turns) == 0 || !turns[len(turns)-1].undecided()
		})
		for i := range cuts {
			cuts[i].Question = cmp.Or(said[cuts[i].Conversation], cutWaits)
		}
		c.mu.Lock()
		same := slices.Equal(cuts, c.cuts)
		c.cuts = slices.Clone(cuts)
		c.mu.Unlock()
		if !same {
			c.changed()
		}
		if len(cuts) == 0 {
			return
		}
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// askWaits asks for the questions of other windows until the window closes.
func (c *Chat) askWaits() {
	defer c.running.Done()
	tick := time.NewTicker(waitsEvery)
	defer tick.Stop()
	for {
		// After a failure what was known stays: it is asked again soon.
		if waits, err := c.needs.Waiting(); err == nil {
			c.mu.Lock()
			same := slices.Equal(waits, c.waits)
			c.waits = waits
			c.mu.Unlock()
			if !same {
				c.changed()
			}
		}
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
		}
	}
}
