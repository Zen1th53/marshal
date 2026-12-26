package conversation

import (
	"slices"
	"strings"
)

const besideKept = 100

// beside is a message that was written beside a place on the map. Its answer is
// shown there too, as long as this window is open.
type beside struct {
	talk        *talk
	place, text string
	turn        *turn // nil while it waits
}

// Beside is one message of a talk beside a place, with what came back. State is
// "waits", "runs", "done" or "failed".
type Beside struct {
	You   string `json:"you"`
	Text  string `json:"text"`
	State string `json:"state"`
}

// SayBeside sends a message about a place to the open conversation and keeps the
// answer beside the place.
func (c *Chat) SayBeside(conversation, place, name, about, text string) (why string) {
	c.mu.Lock()
	t := c.open
	if conversation != "" && conversation != t.page {
		c.mu.Unlock()
		return "Another conversation is open now."
	}
	b := &beside{talk: t, place: place, text: text}
	c.beside = append(c.beside, b)
	if len(c.beside) > besideKept {
		c.beside = slices.Delete(c.beside, 0, 1)
	}
	c.mu.Unlock()
	if why, _ = c.sendWith(t, text, goods{about: about, name: name, beside: b, who: c.leadOnly(t)}); why != "" {
		c.mu.Lock()
		c.beside = slices.DeleteFunc(c.beside, func(one *beside) bool { return one == b })
		c.mu.Unlock()
	}
	return why
}

// sentBeside finds the place of a message that went out from Needs.Queue. It needs mu.
func (c *Chat) sentBeside(t *talk, r *turn) {
	for _, b := range c.beside {
		again := b.turn != nil && b.turn.kept != "" && b.turn.kept == r.kept
		if b.talk.kept != "" && b.talk.kept == t.kept && (again || b.turn == nil && b.text == r.prompt) {
			b.turn = r
			return
		}
	}
}

// Besides are the talks beside each place, the oldest message first.
func (c *Chat) Besides() map[string][]Beside {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string][]Beside{}
	for _, b := range c.beside {
		one := Beside{You: b.text, State: "waits"}
		if r := b.turn; r != nil {
			one.You = r.prompt
			var said []string
			for _, part := range r.blocks {
				if part.kind == "text" {
					said = append(said, part.text)
				}
			}
			one.Text = strings.Join(said, "\n\n")
			switch r.state {
			case "running", "streaming":
				one.State = "runs"
			case "complete":
				one.State = "done"
			default:
				one.State = "failed"
				if one.Text == "" {
					one.Text = r.failure
				}
			}
		} else if !b.waits() {
			continue // it was removed before it went out
		}
		out[b.place] = append(out[b.place], one)
	}
	return out
}

// waits needs the mu of the Chat.
func (b *beside) waits() bool {
	return slices.ContainsFunc(b.talk.shared, func(m Queued) bool { return m.Text == b.text })
}
