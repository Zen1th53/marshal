package conversation

import (
	"cmp"
	"slices"
)

// told is a Notice as this window has it. Its number is a new one each time it changes,
// so that nobody closes what they have not seen.
type told struct {
	Notice
	number string
	closed bool
}

// The button of a Notice, and the section and the thing in it that it opens.
var places = map[NoticePlace][3]string{
	ToBranches: {"Look at it", "tasks", "branches"},
	ToTasks:    {"Open Tasks", "tasks", ""},
	ToMemory:   {"Open Memory", "memory", ""},
	ToSettings: {"Open Settings", "settings", ""},
}

func (c *Chat) hearTold(all <-chan Notice) {
	defer c.running.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case n, more := <-all:
			if !more {
				return
			}
			c.mu.Lock()
			fresh := c.takeNotice(n)
			c.mu.Unlock()
			if fresh {
				c.changed()
			}
		}
	}
}

// takeNotice reports whether the page has to be drawn anew. It needs mu.
func (c *Chat) takeNotice(n Notice) bool {
	at := slices.IndexFunc(c.told, func(o *told) bool { return o.ID == n.ID })
	if at < 0 {
		if n.Text != "" {
			c.told = append(c.told, &told{Notice: n, number: c.number("notice")})
		}
		return n.Text != ""
	}
	old := c.told[at]
	if n.Text == "" {
		c.told = slices.Delete(c.told, at, at+1)
		return !old.closed
	}
	if old.closed || old.Text == n.Text && old.Place == n.Place && slices.Equal(old.Lines, n.Lines) {
		return false
	}
	c.told[at] = &told{Notice: n, number: c.number("notice")}
	return true
}

func (c *Chat) closeTold(number string) {
	c.mu.Lock()
	id := ""
	for _, n := range c.told {
		if n.number == number && !n.closed {
			n.closed, id = true, n.ID
		}
	}
	c.mu.Unlock()
	c.changed()
	if id != "" && c.needs.PutAway != nil {
		c.needs.PutAway(id)
	}
}

// rank puts the work that waits above the other notices, whenever it was told, and what
// became of the settings, which is long and asks for nothing, below them.
var rank = map[NoticePlace]int{ToBranches: -1, ToSettings: 1}

// drawTold needs mu.
func (c *Chat) drawTold() []fields {
	out := []fields{}
	for _, n := range slices.SortedStableFunc(slices.Values(c.told), func(a, b *told) int { return cmp.Compare(rank[a.Place], rank[b.Place]) }) {
		if n.closed {
			continue
		}
		one := fields{"number": n.number, "text": n.Text, "lines": append([]string{}, n.Lines...)}
		if look, known := places[n.Place]; known {
			one["look"] = fields{"button": look[0], "section": look[1], "detail": look[2]}
		}
		out = append(out, one)
	}
	return out
}
