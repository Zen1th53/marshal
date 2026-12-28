package conversation

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/conversation/pair"
)

// What a saved discussion of the lead and its adviser tells later on.

// heard reports whether a round stands in a reply.
func heard(parts []Part) bool {
	return slices.ContainsFunc(parts, func(p Part) bool { return p.Exchange != nil })
}

// discussed reports whether the two discussed the message of a turn.
func (t Turn) discussed() bool {
	return heard(t.Reply) || t.SecondReply != nil && heard(t.SecondReply.Reply)
}

// spokenRound is one round of a saved discussion with its words.
type spokenRound struct {
	Exchange
	parts []Part
}

// rounds are those of one reply.
func rounds(parts []Part) []spokenRound {
	var all []spokenRound
	for _, p := range parts {
		switch n := len(all); {
		case p.Exchange != nil:
			all = append(all, spokenRound{Exchange: *p.Exchange})
		case n > 0:
			all[n-1].parts = append(all[n-1].parts, p)
		}
	}
	return all
}

// unheard are the parts of a reply that the other model, who, was not told in the discussion.
// Without a discussion these are all.
func unheard(parts []Part, who Seat) []Part {
	if !heard(parts) {
		return parts
	}
	var all []Part
	for _, r := range rounds(parts) {
		if r.To != who && r.Result != ExchangeNothing {
			all = append(all, r.parts...)
		}
	}
	return all
}

// toActOn are the parts of the adviser's reply that a window lets the lead act on: the
// objection that is still open, and all of a reply without a discussion.
func (r *SecondReply) toActOn() []Part {
	if !heard(r.Reply) {
		return r.Reply
	}
	all := rounds(r.Reply)
	if last := all[len(all)-1]; last.Result == ExchangeObjected {
		return last.parts
	}
	return nil
}

// inMessage is the reply with InMessage in the place of what the lead acts on.
func (r *SecondReply) inMessage() *SecondReply {
	c, put := *r, []Part{{Text: pair.InMessage}}
	c.Reply = put
	if heard(r.Reply) {
		c.Reply = slices.Concat(r.Reply[:len(r.Reply)-len(r.toActOn())], put)
	}
	return &c
}

// reached reports whether the adviser was told something in a discussion.
func (r *SecondReply) reached() bool {
	return slices.ContainsFunc(rounds(r.Reply), func(r spokenRound) bool { return r.Result != ExchangeNotReached })
}

// talkedOver is a discussion in the order in which the two spoke, for an engine that was not
// there.
func (t Turn) talkedOver() string {
	all := append(rounds(t.Reply), rounds(t.SecondReply.Reply)...)
	slices.SortStableFunc(all, func(a, b spokenRound) int { return a.Number - b.Number })
	var out []string
	for _, r := range all {
		said := spoken(r.parts)
		switch {
		case said == "" || r.Result == ExchangeNothing && r.To == "":
		case r.From == SeatSecond:
			out = append(out, pair.Beside(t.SecondReply.model(), pair.Shorten(said)))
		case r.Result == ExchangeAsked:
			out = append(out, pair.ToAdviser(said))
		default:
			out = append(out, said)
		}
	}
	return strings.Join(out, "\n\n")
}
