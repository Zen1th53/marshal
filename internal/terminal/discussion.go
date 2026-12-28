package terminal

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The two models can discuss inside a turn. Each thing one of them says to the other has
// a small line above its words that names it, and one below them that says how it ended.

// exchange takes what is told of an exchange: that it begins or, with the same number
// again, how it ended. After a restart it comes once, with its result, before its words.
func (w *window) exchange(k *talk, t *turn, x Exchange) {
	w.handsOver()
	if t.open.Number != 0 && t.open.Number == x.Number {
		t.open, k.exchanges[t.openAt] = x, x
		// The end can name it better than the beginning did.
		if e := k.entry(t.openAt); e != nil && e.Text != x.above() {
			e.Text = x.above()
			e.Rev++
		}
		w.closeExchange(k, t)
		return
	}
	w.closeExchange(k, t)
	e := w.say(k, screen.Entry{Kind: screen.Facts, Text: x.above()})
	if k.exchanges == nil {
		k.exchanges = map[int]Exchange{}
	}
	k.exchanges[e.Key], t.open, t.openAt, t.over = x, x, e.Key, false
}

// closeExchange puts the result below the words. Without one it is still under way.
func (w *window) closeExchange(k *talk, t *turn) {
	if t.open.Result == "" {
		return
	}
	if text := t.open.below(); text != "" {
		w.say(k, screen.Entry{Kind: screen.Facts, Text: text})
	}
	t.open, t.over, t.closedAt = Exchange{}, true, w.lastKey
}

// awaits is what one of the two says while it is the other's turn, "" when it is its own.
func (w *window) awaits(k *talk) string {
	b := w.main.beside
	if b == nil || k != b && k != w.main {
		return ""
	}
	other, word := b, "Waiting for the adviser"
	if k == b {
		other, word = w.main, "Waiting for the lead"
	}
	under := func(t *turn) bool { return t.open.Number != 0 && t.open.Result == "" }
	switch {
	case k != b && b.turn.ending: // the user has stopped the adviser: nothing comes of it
		return ""
	case !k.turn.over && (under(k.turn) || !under(other.turn)):
		return ""
	case other.asking() != nil:
		return "Waiting for your answer"
	}
	return word
}

// leftOut reports whether a talk is the adviser's of a discussion, which the user has
// stopped and which has nothing under way. Its end comes only with that of the whole turn.
func (w *window) leftOut(k *talk) bool {
	if k != w.main.beside || k == nil || len(k.exchanges) == 0 {
		return false
	}
	t := k.turn
	return t.ending && !t.ended && t.open.Number == 0
}

// advice is what the button under a reply of the adviser passes on, "" for no button. In
// a turn in which the two have discussed that is only an objection that is still open:
// the last thing the adviser said is a look, and it objects. Refused words are never passed on.
// Any other reply of the adviser is passed on whole.
func (w *window) advice(key int) string {
	all := w.main.all()
	var last Exchange
	from := 0
	for i, e := range all {
		if e.Kind == screen.You && e.Note == "" { // a turn begins
			last, from = Exchange{}, 0
		} else if x, ok := w.main.exchangeAt(e.Key); ok && x.Kind.ofAdviser() && x.Number > last.Number {
			last, from = x, i
		}
	}
	if last.Number == 0 {
		_, reply := w.main.reply(key)
		return replyText(reply)
	}
	if last.Kind != ExchangeLook && last.Kind != ExchangeSecondLook || last.Result != ResultObjected || last.Refused {
		return ""
	}
	end := from + 1
	for end < len(all) && all[end].Kind != screen.You {
		if _, next := w.main.exchangeAt(all[end].Key); next {
			break
		}
		end++
	}
	return replyText(all[from:end])
}

func (k ExchangeKind) ofAdviser() bool { return k != ExchangeToAdviser && k != ExchangeRepair }

// handsOver notes when the turn went from one of the two to the other.
func (w *window) handsOver() {
	if t := w.main.turn; t != nil {
		t.handed = w.now()
	}
}

// longSilent reports, of a turn with a discussion, whether the one whose turn it is has
// written nothing for long since it began. Once the lead has done something that is no
// reason to send the message again, for it would be done twice.
func (w *window) longSilent() bool {
	k := w.main
	t := k.turn
	if slices.ContainsFunc(k.entries, func(e screen.Entry) bool { return e.Kind == screen.Step && e.Key > t.you }) {
		return false
	}
	speaks := k
	if w.awaits(k) != "" {
		speaks = k.beside
	}
	s := speaks.turn
	return !s.ended && speaks.asking() == nil && s.wrote.Before(t.handed) && w.now().Sub(t.handed) >= longFor
}

// exchangeAt is the exchange whose line has that key, in either column.
func (k *talk) exchangeAt(key int) (Exchange, bool) {
	x, ok := k.exchanges[key]
	if !ok && k.beside != nil {
		x, ok = k.beside.exchanges[key]
	}
	return x, ok
}

// above is the line over the words. The number tells in both columns what came first.
func (x Exchange) above() string {
	what := "To the other model"
	switch x.Kind {
	case ExchangeToAdviser:
		what = "The lead goes on" // until it is known that it asks its adviser
		if x.Result == ResultAsked {
			what = "To the adviser"
		}
	case ExchangeGuidance:
		what = "Guidance for the lead"
	case ExchangeAnswer:
		what = "Answer to the lead"
	case ExchangeLook:
		what = "Look at the result"
	case ExchangeRepair:
		what = "Answer to the objection"
	case ExchangeSecondLook:
		what = "Second look at the result"
	case ExchangeDirect:
		what = "Answer to you"
	}
	if x.Number > 0 {
		return numbered("", x.Number) + between + what
	}
	return what
}

// below is the line under the words of an exchange that has ended, "" when the line above,
// the words and the end of the reply say it all. An opinion must not read like a check
// that was passed, and what nobody said must not read like agreement.
func (x Exchange) below() string {
	switch x.Kind {
	case ExchangeToAdviser:
		return ""
	case ExchangeRepair:
		if x.Result == ResultStopped {
			return "The answer to the objection was not finished."
		}
		return ""
	}
	says := x.outcome()
	if x.Kind == ExchangeDirect {
		says = "" // nobody asked it for a verdict
	}
	if x.CutShort && says == "" {
		says = "Its time was over, so this is only a beginning."
	}
	why := strings.TrimSpace(x.Why)
	if why == "" {
		return says
	}
	if !strings.ContainsAny(why[len(why)-1:], ".!?") {
		why += "."
	}
	return strings.TrimSpace(why + " " + says)
}

func (x Exchange) outcome() string {
	looks := x.Kind == ExchangeLook || x.Kind == ExchangeSecondLook
	switch x.Result {
	case ResultNothingToAdd:
		return "The adviser has nothing to add."
	case ResultAgreed:
		return "The adviser agrees."
	case ResultObjected:
		if x.Kind == ExchangeSecondLook {
			return "They do not agree."
		}
		return "The adviser objects."
	case ResultNoVerdict:
		return "The adviser did not say whether it agrees."
	case ResultNotReached:
		switch {
		case x.Kind == ExchangeSecondLook:
			return "Nobody looked at this result a second time."
		case looks:
			return "Nobody looked at this result."
		}
		return "The adviser was not reached. The lead goes on without it."
	case ResultStopped:
		if looks {
			return "The look was not finished."
		}
		return "This was not finished."
	}
	return ""
}
