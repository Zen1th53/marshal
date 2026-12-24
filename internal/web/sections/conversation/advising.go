package conversation

import (
	"maps"

	"github.com/Zen1th53/marshal/internal/web/sections/conversation/pair"
)

// Advising is what the user should know before a model of an engine becomes the second.
type Advising struct {
	// Possible is false when the engine has no way to only read: then it is not offered.
	Possible bool
	// Text is shown before the model is added: why it is not possible, or that it is not
	// certain that the engine changes nothing. Empty: there is nothing to say.
	Text string
}

// askAdvising asks outside what holds of every engine as the second, so it is called
// without mu. It reports whether that is new.
func (c *Chat) askAdvising() bool {
	if c.needs.Two == nil || c.needs.Two.Advising == nil {
		return false
	}
	c.mu.Lock()
	engines := c.engines
	c.mu.Unlock()
	now := map[string]Advising{}
	for _, e := range engines {
		now[e.ID] = c.needs.Two.Advising(e.ID)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	fresh := !maps.Equal(now, c.advising)
	c.advising = now
	return fresh
}

// advisingOf is what holds of an engine. What nobody told is not certain. It needs mu.
func (c *Chat) advisingOf(engine string) Advising {
	if a, told := c.advising[engine]; told {
		return a
	}
	return Advising{Possible: true, Text: pair.NotSure(pair.Name(engine, "", false))}
}

// unfit is why an engine cannot be the second; empty when it can. It needs mu.
func (c *Chat) unfit(engine string) string {
	a := c.advisingOf(engine)
	switch {
	case a.Possible:
		return ""
	case a.Text != "":
		return a.Text
	}
	return pair.Name(engine, "", false) + " cannot be the second model here."
}
