package conversation

import (
	"slices"
	"time"
)

// What the two models say to each other stands among the blocks of the one who speaks: a
// line over it and, when it is known how it ended, one below it. A kept reply is drawn by
// the same rules as a running one. These need mu.

// exchange is the last one in a reply; nil when there is none.
func (r *turn) exchange() *block {
	for i := len(r.blocks) - 1; i >= 0; i-- {
		if r.blocks[i].exchange != nil {
			return r.blocks[i]
		}
	}
	return nil
}

// discusses reports whether the reply is one of the two of a discussion.
func (r *turn) discusses() bool {
	return r.exchange() != nil || r.second != nil && r.second.exchange() != nil
}

// took is how long the model itself was at work. In a discussion it is zero when nobody told
// it: the whole time of the message is that of both.
func (r *turn) took() time.Duration {
	if r.discusses() {
		return r.facts.Worked
	}
	return r.facts.Duration
}

// exchanged takes the beginning of an exchange, or its end.
func (r *turn) exchanged(e Exchange, number func(string) string) {
	r.dropProgress()
	r.settleText()
	r.stopThinking()
	if b := r.exchange(); b != nil && b.exchange.Number == e.Number {
		*b.exchange, b.text = e, e.Heading()
		r.endExchange(number)
		return
	}
	r.endExchange(number)
	r.blocks = append(r.blocks, &block{id: number("part"), kind: "note", state: "complete", text: e.Heading(), exchange: &e})
}

// endExchange writes below the words of the last exchange how it ended.
func (r *turn) endExchange(number func(string) string) {
	b := r.exchange()
	if b == nil || b.over || b.exchange.Result == "" {
		return
	}
	b.over = true
	// What comes now does not belong to it any more.
	r.blocks[len(r.blocks)-1].closed = true
	if says := b.exchange.Outcome(); says != "" {
		r.blocks = append(r.blocks, &block{id: number("part"), kind: "note", state: "complete", text: says, outcome: true})
	}
}

// resting is the one of the two that waits while the other one speaks or works; nil outside
// of a discussion, where both answer at the same time.
func (r *turn) resting() *turn {
	if r.second == nil || r.absent {
		return nil
	}
	b := r.second.exchange()
	switch {
	case b == nil:
		return nil
	case b.exchange.Result == "":
		return r
	}
	return r.second
}

// passesOn begins the silence of the one whose turn it is now, when the other one has ended
// an exchange or begins one.
func (r *turn) passesOn() {
	speaks := r
	if r.resting() == r {
		speaks = r.second
	}
	speaks.handed, speaks.silentSince = time.Now(), time.Time{}
}

// drawResting says of the one that waits for whom it waits, and no more that it is silent.
func (r *turn) drawResting(asked *question, out map[string]any) {
	rests := r.resting()
	if rests == nil || !rests.goes() {
		return
	}
	at, waits := out, "Waiting for the adviser"
	if rests == r.second {
		at, waits = out["second"].(map[string]any), "Waiting for the lead"
	}
	if asked != nil {
		waits = r.waitsFor(asked)
	}
	at["waits"] = waits
	for _, of := range []string{"silentSince", "heard", "processAlive"} {
		delete(at, of)
	}
}

// toldWhy reports whether the line below the last exchange has already said why the reply
// failed.
func (r *turn) toldWhy() bool {
	b := r.exchange()
	return r.advises && b != nil && b.over && b.exchange.Why != "" && ended(b.exchange.Why) == ended(r.why())
}

// toActOn are the words of the second that one press passes on to the lead; empty when
// there is nothing to pass on.
func (r *turn) toActOn() string {
	if r.exchange() != nil {
		return r.openObjection()
	}
	if r.state == "failed" {
		return "" // what an engine said before it failed is no advice yet
	}
	return r.said()
}

// openObjection are the words with which the second objected to the finished work, when that
// was the last it said. What was said before the work the lead has heard, and the user has
// decided about it where that was needed. Words that were refused go to no other model.
func (r *turn) openObjection() string {
	b := r.exchange()
	if e := b.exchange; e.Refused || e.Result != ResultObjected || e.Kind != ExchangeLook && e.Kind != ExchangeSecondLook {
		return ""
	}
	return saidIn(r.blocks[slices.Index(r.blocks, b):])
}
