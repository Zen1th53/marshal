package conversation

import (
	"strconv"
	"time"
)

// isQuiet marks the command that prints nothing. One that is not there any more has
// ended, so there is nothing to say of it. It needs mu.
func (r *turn) isQuiet(q Quiet) {
	for _, b := range r.blocks {
		if b.kind == "tool_use" && b.state == "running" && (b.tool == q.Activity || q.Activity == "" && b.text == q.Title) {
			b.quiet = max(q.For, time.Second)
		}
	}
}

// quietWords says what a command that prints nothing can mean.
func quietWords(d time.Duration) string {
	long := "a while"
	if n := int(d / time.Minute); n == 1 {
		long = "more than a minute"
	} else if n > 1 {
		long = "more than " + strconv.Itoa(n) + " minutes"
	}
	return "This command has printed nothing for " + long + ". It may wait for an input that nobody can give it here."
}

// drawSteps is the engine's own list of what it wants to do. After the end nothing
// of it is under way.
func (r *turn) drawSteps() []fields {
	out := []fields{}
	for _, s := range r.steps {
		state := s.State
		if state != ActivityDone && (state != ActivityStarted || !r.finished.IsZero()) {
			state = StepWaiting
		}
		out = append(out, fields{"text": s.Text, "state": state})
	}
	return out
}

// Signing is how a sign-in stands that was begun here. State is "running", "done",
// "failed" or empty, Since when it came to that.
type Signing struct {
	State, Why string
	Since      time.Time
}

// SignsIn names who knows how a sign-in stands, and whether one can be started here.
// It must not call this Chat. Call it before Begin.
func (c *Chat) SignsIn(how func(SignIn) (s Signing, offered bool)) { c.signs = how }

// drawSignIn is the sign-in that helps against the failure of r; nil when there is
// none, or none can be started here. It needs mu.
func (c *Chat) drawSignIn(r *turn) fields {
	if r.signIn == nil || r.signIn.Engine == "" || r.state != "failed" || c.signs == nil {
		return nil
	}
	s, offered := c.signs(*r.signIn)
	if !offered {
		return nil
	}
	if s.State != "running" && s.Since.Before(r.finished) {
		s = Signing{} // that was before this failure
	}
	return fields{"engine": r.signIn.Engine, "account": r.signIn.Account, "state": s.State, "why": s.Why}
}

// hearModes takes over the permission modes that engines went to by themselves
// between replies.
func (c *Chat) hearModes(moves <-chan ModeMoved) {
	defer c.running.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case m, more := <-moves:
			if !more {
				return
			}
			c.mu.Lock()
			moved := c.modeMoved(m)
			c.mu.Unlock()
			if moved {
				c.changed()
			}
		}
	}
}

// modeMoved needs mu. A conversation that is not held here is read with its mode
// when it is opened.
func (c *Chat) modeMoved(m ModeMoved) (moved bool) {
	if m.Conversation == "" || m.Mode == "" {
		return false
	}
	held := map[*talk]bool{c.open: true}
	for _, some := range []map[*talk]bool{c.replying, c.waiting} {
		for t := range some {
			held[t] = true
		}
	}
	for t := range held {
		last := t.last()
		if t.kept != m.Conversation || last == nil || last.absent {
			continue
		}
		// A message that went out meanwhile has set its own mode, and its reply
		// tells the next change. The news of a turn that has just ended can be
		// here before its end is.
		mine := m.Turn != "" && last.kept == m.Turn
		if !mine && (last.kept != "" && m.Turn != "" || c.busy(t)) {
			continue
		}
		t.heard(last.engine, m.Mode)
		moved = true
	}
	return moved
}

// think keeps that the engine thinks, and its thoughts where it tells them. Whatever
// else of the reply comes ends the thinking. It needs mu.
func (r *turn) think(e Event, id string) {
	switch {
	case e.Kind == Thinking && (e.On || e.Text != ""):
		r.thinking = true
		if e.Text == "" {
			return
		}
		r.settleText()
		if n := len(r.blocks); n > 0 && r.blocks[n-1].kind == "thought" && r.blocks[n-1].state == "running" {
			r.blocks[n-1].text = lastThoughts(r.blocks[n-1].text + e.Text)
			return
		}
		r.blocks = append(r.blocks, &block{id: id, kind: "thought", state: "running", text: lastThoughts(e.Text)})
	case e.Kind == Thinking, e.Kind == TextPiece && e.Text != "", e.Kind == ActivityStep, e.Kind == Asked:
		r.stopThinking()
	}
}

func (r *turn) stopThinking() {
	r.thinking = false
	for _, b := range r.blocks {
		if b.kind == "thought" {
			b.state = "complete"
		}
	}
}

// lastThoughts keeps the end of long thoughts.
func lastThoughts(text string) string {
	text, _ = lastOf(text)
	return text
}
