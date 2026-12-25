package conversation

import (
	"reflect"
	"slices"
	"time"
)

// An engine that does not know its models yet is asked again: soon while it says
// what is being done for that, and otherwise less and less often, lookTries times.
const (
	lookSoon  = time.Second
	lookLate  = 30 * time.Second
	lookTries = 8
)

// look asks for the engines beside the page, which can take a while, until each has
// told its models, and for as long as one says that something is still being done.
func (c *Chat) look() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return
	}
	if c.looking {
		select {
		case c.lookNow <- struct{}{}:
		default:
		}
		return
	}
	c.looking = true
	c.running.Add(1)
	go func() {
		defer c.running.Done()
		wait, tries := lookSoon, 0
		for {
			engines, err := c.needs.Engines(c.ctx)
			c.mu.Lock()
			fresh, trouble := false, ""
			if err == nil {
				fresh, c.engines = !reflect.DeepEqual(c.engines, engines), engines
			} else if !slices.ContainsFunc(c.engines, func(e Engine) bool { return e.Models != nil }) {
				// None of them came to its models: the reason counts, not that they are coming.
				trouble, c.engines = err.Error(), nil
			}
			told := trouble != c.trouble || fresh
			c.trouble = trouble
			missing := err == nil && slices.ContainsFunc(engines, func(e Engine) bool { return e.Models == nil || e.Coming != "" })
			if fresh || slices.ContainsFunc(engines, func(e Engine) bool { return e.Coming != "" }) {
				wait, tries = lookSoon, 0
			}
			asked := false // for another look, while this one ran
			select {
			case <-c.lookNow:
				asked, wait, tries = true, lookSoon, 0
			default:
			}
			if c.ctx.Err() != nil || !asked && (!missing || tries >= lookTries) {
				c.looking = false
				c.mu.Unlock()
				c.askAdvising()
				c.changed()
				return
			}
			c.mu.Unlock()
			if c.askAdvising() || told {
				c.changed()
			}
			if asked {
				continue
			}
			select {
			case <-time.After(wait):
			case <-c.lookNow:
				wait, tries = lookSoon, 0
				continue
			case <-c.ctx.Done():
			}
			wait, tries = min(2*wait, lookLate), tries+1
		}
	}()
}
