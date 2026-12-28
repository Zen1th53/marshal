package conversation

import "strings"

const (
	filesShown  = 50
	outputShown = 64 << 10
)

// goods is what a message takes with it.
type goods struct {
	files []File
	about string // for the engine
	name  string // what that is about, for the page

	who     Who     // which of two models it goes to
	discuss bool    // the two are to discuss it first
	passed  bool    // it passes on what the second said
	beside  *beside // set when it was written beside a place on the map
}

func (c *Chat) busy(t *talk) bool { return t.asked != nil || t.running() != nil || c.replying[t] }

// nudge has what waits read at once.
func (c *Chat) nudge() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// drawWaiting are the messages as the page lists them. It needs mu.
func (c *Chat) drawWaiting(t *talk) []fields {
	out := []fields{}
	if last := t.last(); t.cutOff != "" && last != nil {
		out = append(out, fields{"id": t.cutOff, "text": last.prompt, "revision": 1, "state": "uncertain", "held": false, "onlySecond": t.onlySecond})
	}
	for _, m := range t.shared {
		out = append(out, fields{"id": m.ID, "text": m.Text + c.sharedAbout(t, m) + with(m.Files) + c.goesTo(t, m), "revision": m.revision(), "state": "intent", "held": m.Held})
	}
	return out
}

func with(files []File) string {
	if len(files) == 0 {
		return ""
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	return " · With " + strings.Join(names, ", ")
}

// queue answers what the user does with messages that wait.
func (c *Chat) queue(t *talk, q request) reply {
	if q.Action == "arrived" || q.Action == "send-again" {
		return c.decide(t, q)
	}
	return c.queueShared(t, q)
}

// Output is what a command of the open conversation wrote.
func (c *Chat) Output(page, part string) any {
	c.mu.Lock()
	defer c.mu.Unlock()
	if page == c.open.page {
		for _, r := range c.open.turns {
			for _, b := range r.allBlocks() {
				if b.id == part && (b.output != "" || b.change != "") {
					return fields{"text": b.output, "cut": b.cut, "change": b.change}
				}
			}
		}
	}
	return refused("This output is not here any more.")
}

// lastOf keeps the end of a long output, from the beginning of a line.
func lastOf(text string) (string, bool) {
	if len(text) <= outputShown {
		return text, false
	}
	text = text[len(text)-outputShown:]
	if at := strings.IndexByte(text, '\n'); at >= 0 && at < len(text)-1 {
		text = text[at+1:]
	}
	return strings.ToValidUTF8(text, ""), true
}

// find lists the files of the project whose path has the text in it.
func (c *Chat) find(text string) reply {
	if c.needs.Files == nil {
		return refused("This is not offered here.")
	}
	paths, more, err := c.needs.Files(c.ctx, strings.TrimSpace(text))
	if err != nil {
		return refused(err.Error())
	}
	if len(paths) > filesShown {
		paths, more = paths[:filesShown], true
	}
	return reply{Status: "done", Files: append([]string{}, paths...), More: more}
}
