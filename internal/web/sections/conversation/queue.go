package conversation

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/web/sections/conversation/waiting"
)

const (
	afterReset = 5 * time.Second // the engine's clock can be a little behind
	triesAtMax = 3               // so often a message meets a reached limit before it is held
	idleLook   = time.Hour

	filesShown  = 50
	outputShown = 64 << 10
)

// goods is what a message takes with it.
type goods struct {
	files []File
	about string // for the engine
	name  string // what that is about, for the page
	lost  bool   // its files went with the window it was written in

	who    Who     // which of two models it goes to
	passed bool    // it passes on what the second said
	beside *beside // set when it was written beside a place on the map
}

type message = waiting.Message[goods]

// keptMessage is one waiting message in the record that KeepWaiting gets.
type keptMessage struct {
	Conversation string `json:"conversation"`
	Text         string `json:"text"`
	About        string `json:"about,omitempty"`
	Name         string `json:"name,omitempty"`
	Files        bool   `json:"files,omitempty"`
	Who          Who    `json:"who,omitempty"`
	Passed       bool   `json:"passed,omitempty"`
}

// mustWait reports whether a new message of t has to wait. It needs mu.
func (c *Chat) mustWait(t *talk) bool {
	return c.busy(t) || t.waits.Next() != nil || time.Now().Before(c.limited(t))
}

func (c *Chat) busy(t *talk) bool { return t.asked != nil || t.running() != nil || c.replying[t] }

// limited is when the engine of t takes messages again; zero when it does now. With two
// models a limit of one does not hold the other back.
func (c *Chat) limited(t *talk) time.Time {
	if t.second != nil {
		return time.Time{}
	}
	until := c.limits[c.engineOf(t).ID]
	if first := c.limits[""]; t.early() && first.After(until) {
		return first
	}
	return until
}

// wait puts a message behind the others. It needs mu.
func (c *Chat) wait(t *talk, text string, with goods) {
	t.waits.Add(text, with)
	c.waiting[t] = true
	c.nudge()
}

// nudge makes the sender look again.
func (c *Chat) nudge() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// sender lets waiting messages go when their turn comes, whatever page is open.
func (c *Chat) sender() {
	defer c.running.Done()
	timer := time.NewTimer(idleLook)
	defer timer.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.wake:
		case <-timer.C:
		}
		went, next := c.goOut()
		timer.Reset(next)
		if went {
			c.keepWaiting()
			c.changed()
		}
	}
}

// goOut sends every message whose turn it is, and tells when to look again.
func (c *Chat) goOut() (went bool, next time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	next = idleLook
	if c.ctx.Err() != nil {
		return false, next
	}
	for t := range c.waiting {
		m := t.waits.Next()
		if m == nil || c.busy(t) {
			continue
		}
		if left := time.Until(c.limited(t)); left > 0 && !m.Now {
			next = min(next, left)
			continue
		}
		t.waits.Remove(m.ID)
		c.leave(t, m.Text, m.With, m.Tries)
		c.settleWaiting(t)
		went = true
	}
	return went, next
}

// settleWaiting forgets that t has something waiting once it has not. It needs mu.
func (c *Chat) settleWaiting(t *talk) {
	if len(t.waits.All()) == 0 {
		delete(c.waiting, t)
	}
}

// afterEnd decides what a reply that has ended means for what waits. It needs mu.
func (c *Chat) afterEnd(t *talk, r *turn) {
	if c.needs.Queue != nil {
		c.nudge()
		return
	}
	if t.second != nil || r.second != nil {
		// A message is not sent again to one that has answered it.
		silent := (r.absent || r.state == "failed") && (r.second == nil || r.second.state == "failed")
		if r.halted || r.stopping || silent {
			t.waits.Hold()
		}
		c.nudge()
		return
	}
	// A limit can end while its message is on the way here.
	if over := r.until.Add(afterReset); r.state == "failed" && over.After(time.Now()) {
		c.limits[r.engine] = over
		// Nothing has come back, so nothing was done with it yet.
		if len(r.blocks) == 0 || len(r.blocks) == 1 && r.blocks[0].id == "files" {
			m := t.waits.Return(r.prompt, r.with, r.tries+1)
			m.Held = m.Tries >= triesAtMax
			r.again = !m.Held
			c.waiting[t] = true
		}
	} else if r.stopping || r.state == "failed" {
		t.waits.Hold()
	} else if r.state == "complete" {
		delete(c.limits, r.engine)
	}
	c.nudge()
}

// drawWaiting are the messages as the page lists them. It needs mu.
func (c *Chat) drawWaiting(t *talk) []fields {
	out := []fields{}
	if last := t.last(); t.cutOff != "" && last != nil {
		out = append(out, fields{"id": t.cutOff, "text": last.prompt, "revision": 1, "state": "uncertain", "held": false, "fromMarshal": false, "onlySecond": t.cutsSecond()})
	}
	for _, m := range t.shared {
		out = append(out, fields{"id": m.ID, "text": m.Text + c.sharedAbout(t, m) + with(m.Files) + c.onlyTo(t, m.Who), "revision": m.revision(), "state": "intent", "held": m.Held, "fromMarshal": false})
	}
	for _, m := range t.waits.All() {
		text := m.Text
		if name := m.With.shownName(); name != "" {
			text += " · About " + name
		}
		if m.With.lost {
			text += " · The files that went with it are gone."
		} else {
			text += with(m.With.files)
		}
		out = append(out, fields{"id": m.ID, "text": text + c.onlyTo(t, m.With.who), "revision": m.Revision, "state": "intent", "held": m.Held, "fromMarshal": false})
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

// sendNow names what the button beside a waiting message does. It needs mu.
func (c *Chat) sendNow(t *talk) string {
	switch {
	case t.running() == nil || c.needs.Queue != nil:
		return "Send now"
	case c.steers(t):
		return "Add to this reply"
	}
	return "Stop the reply and send"
}

// queue answers what the user does with messages that wait.
func (c *Chat) queue(t *talk, q request) reply {
	if q.Action == "arrived" || q.Action == "send-again" {
		return c.decide(t, q)
	}
	if c.needs.Queue != nil {
		return c.queueShared(t, q)
	}
	c.mu.Lock()
	var why string
	out := done()
	stop := false
	switch q.Action {
	case "text":
		for _, m := range t.waits.All() {
			if m.ID == q.Message {
				c.mu.Unlock()
				return reply{Status: "done", Message: m.Text, Revision: m.Revision}
			}
		}
		_, why = t.waits.Find(q.Message, 0)
	case "edit":
		why = t.waits.Edit(q.Message, q.Revision, q.Text)
	case "move":
		why = t.waits.Swap(q.Message, q.Revision, q.Next, q.NextRevision)
	case "remove":
		var m *message
		if m, why = t.waits.Find(q.Message, q.Revision); why == "" {
			next, all := "", t.waits.All()
			if at := slices.Index(all, m); at+1 < len(all) {
				next = all[at+1].ID
			}
			t.removed = &removed{id: m.ID, next: next, own: m}
			t.waits.Remove(q.Message)
			c.settleWaiting(t)
		}
	case "bring-back":
		if r := t.removed; r == nil || r.own == nil || r.id != q.Message {
			why = notRemoved
		} else {
			t.removed = nil
			// With nothing running it would go out by the press that only brings it back.
			r.own.Held = r.own.Held || !c.busy(t) && time.Now().After(c.limited(t))
			t.waits.PutBack(r.own, r.next)
			c.waiting[t] = true
		}
	case "continue":
		t.waits.Release(q.Held)
	case "send-now":
		var m *message
		if m, why = t.waits.Find(q.Message, q.Revision); why != "" {
			break
		}
		if t.running() != nil && c.steers(t) {
			text, id, files := m.Text, m.ID, len(m.With.files)
			c.mu.Unlock()
			if files > 0 {
				return refused("A message with files cannot join a running reply. It goes out after it.")
			}
			if why := c.steer(t, text); why != "" {
				return refused(why)
			}
			c.mu.Lock()
			t.waits.Remove(id)
			c.settleWaiting(t)
			break
		}
		m.Now, m.Held = true, false
		stop = t.running() != nil
	}
	c.mu.Unlock()
	if why != "" {
		return refused(why)
	}
	if stop {
		// It goes out as soon as the reply has ended.
		c.stop(t)
	}
	c.nudge()
	c.keepWaiting()
	c.changed()
	return out
}

// steers reports whether words can be added. With two models they go to the reply of the
// lead. It needs mu.
func (c *Chat) steers(t *talk) bool {
	r := t.running()
	return c.needs.Steer != nil && (r == nil || r.goes())
}

// steer adds words to the reply that runs.
func (c *Chat) steer(t *talk, text string) string {
	if c.needs.Steer == nil {
		return "This is not offered here."
	}
	if strings.TrimSpace(text) == "" {
		return "Write a message first."
	}
	c.mu.Lock()
	r, kept := t.running(), t.kept
	c.mu.Unlock()
	if r == nil || !r.goes() || kept == "" {
		return "The reply cannot take more words now. Send them as a message."
	}
	// The reply can tell the words before Steer returns.
	c.mu.Lock()
	mine := r.addWords(AddedWords{Text: text}, c.number("part"), true)
	c.mu.Unlock()
	err := c.needs.Steer(kept, text)
	if err != nil {
		c.mu.Lock()
		r.blocks = slices.DeleteFunc(r.blocks, func(b *block) bool { return b == mine })
		c.mu.Unlock()
	}
	c.changed()
	if err != nil {
		return err.Error()
	}
	return ""
}

// keepWaiting hands out what waits, so that it is there after a restart. A
// conversation that is not kept yet has nothing to come back to.
func (c *Chat) keepWaiting() {
	if c.needs.KeepWaiting == nil || c.needs.Queue != nil {
		return
	}
	c.keeping.Lock()
	defer c.keeping.Unlock()
	c.mu.Lock()
	all := []keptMessage{}
	for t := range c.waiting {
		for _, m := range t.waits.All() {
			if t.kept != "" {
				all = append(all, keptMessage{Conversation: t.kept, Text: m.Text, About: m.With.about, Name: m.With.name, Files: m.With.lost || len(m.With.files) > 0, Who: m.With.who, Passed: m.With.passed})
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(c.left)) {
		all = append(all, c.left[id]...)
	}
	c.mu.Unlock()
	data, err := json.Marshal(all)
	if err != nil || string(data) == c.keptLast || string(data) == "[]" && c.keptLast == "" {
		return
	}
	if c.needs.KeepWaiting(data) == nil {
		c.keptLast = string(data)
	}
}

// readWaiting takes what waited when Marshal was closed. It is held: nothing is
// sent at a start by itself.
func (c *Chat) readWaiting() {
	if c.needs.KeptWaiting == nil {
		return
	}
	data, err := c.needs.KeptWaiting()
	var all []keptMessage
	if err != nil || len(data) == 0 || json.Unmarshal(data, &all) != nil || len(all) == 0 {
		return
	}
	titles := map[string]string{}
	known, unread := c.needs.Conversations()
	if unread == nil {
		for _, s := range known {
			titles[s.ID] = s.Title
		}
	}
	c.keeping.Lock()
	c.keptLast = string(data)
	c.keeping.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	var in []string
	for _, m := range all {
		title, there := titles[m.Conversation]
		if !there && unread == nil {
			continue // it was deleted
		}
		if title == "" {
			title = "an earlier conversation"
		}
		if len(c.left[m.Conversation]) == 0 {
			in = append(in, "“"+title+"”")
		}
		c.left[m.Conversation] = append(c.left[m.Conversation], m)
	}
	if len(in) > 0 {
		c.notices = append(c.notices, "Messages that you wrote before Marshal was closed still wait in "+strings.Join(in, ", ")+". Open it to send or remove them.")
	}
}

// takeLeft gives t what waited in it before the start. It needs mu.
func (c *Chat) takeLeft(t *talk) {
	for _, m := range c.left[t.kept] {
		t.waits.Add(m.Text, goods{about: m.About, name: m.Name, lost: m.Files, who: m.Who, passed: m.Passed}).Held = true
		c.waiting[t] = true
	}
	delete(c.left, t.kept)
}

// forget drops what waits in a conversation that was deleted. It needs mu.
func (c *Chat) forget(kept string) {
	delete(c.left, kept)
	for t := range c.waiting {
		if t.kept == kept {
			t.waits = waiting.List[goods]{}
			delete(c.waiting, t)
		}
	}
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
