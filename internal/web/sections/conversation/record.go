package conversation

import (
	"slices"
	"strconv"
	"time"
)

const recordKept = 100 // steps, and questions, that the Activity page can show

// did is one use of a tool, in any conversation of this window.
type did struct {
	turn  *turn
	block *block
}

// asking is one question of the engine and what became of it.
type asking struct {
	of     *question
	text   string
	sent   time.Time
	answer string // "pending", "allow", "decline", "expired", or the pressed words
	took   time.Duration
}

func last[T any](all []T) []T { return all[max(0, len(all)-recordKept):] }

// These need mu.

func (c *Chat) noteStep(r *turn, b *block) { c.did = last(append(c.did, &did{turn: r, block: b})) }

func (c *Chat) noteAsked(q *question) {
	c.asks = last(append(c.asks, &asking{of: q, text: q.Text, sent: time.Now(), answer: "pending"}))
}

func (c *Chat) noteEnded(q *question) {
	for _, a := range c.asks {
		if a.of == q && a.answer == "pending" {
			a.answer, a.took = "expired", time.Since(a.sent)
		}
	}
}

// noteAnswer keeps the answer. One without a label takes it back: it did not
// arrive.
func (c *Chat) noteAnswer(q *question, choice Choice) {
	for _, a := range c.asks {
		if a.of != q {
			continue
		}
		if choice.Label == "" {
			a.answer, a.took = "pending", 0
		} else if a.answer == "pending" || a.answer == "expired" {
			a.answer, a.took = verdict(q.Question, choice), time.Since(a.sent)
		}
	}
}

// verdict is what a press means. Only a question that can be refused is allowed
// or refused; any other one has its answer in words.
func verdict(q Question, choice Choice) string {
	if choice.No {
		return "decline"
	}
	if slices.ContainsFunc(q.Choices, func(c Choice) bool { return c.No }) {
		return "allow"
	}
	return "You answered “" + choice.Label + "”"
}

// Record are the steps of the replies and the questions in them, for the Activity
// page: those of this window, and what is kept with a time of the open
// conversation.
func (c *Chat) Record() (steps, asks []map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[string]bool{}
	add := func(r *turn, b *block) {
		// Both models can do the same in one second.
		key := b.text + strconv.FormatInt(b.started.Unix(), 10) + strconv.FormatBool(r.advises)
		if b.text == "" || b.started.IsZero() || seen[key] {
			return
		}
		seen[key] = true
		steps = append(steps, fields{"at": stamp(b.started), "kind": "", "text": b.text, "state": b.state, "engine": r.engine, "model": r.model, "second": r.advises})
	}
	for _, d := range c.did {
		add(d.turn, d.block)
	}
	for _, r := range c.open.turns {
		for _, one := range []*turn{r, r.second} {
			if one == nil {
				continue
			}
			for _, b := range one.blocks {
				if b.kind == "tool_use" {
					add(one, b)
				}
			}
		}
	}
	for _, a := range c.asks {
		asks = append(asks, fields{"sent": stamp(a.sent), "what": a.text, "answer": a.answer, "latencySec": int(a.took.Seconds())})
	}
	return last(steps), asks
}
