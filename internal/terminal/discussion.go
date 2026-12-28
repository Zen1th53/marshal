package terminal

import "github.com/Zen1th53/marshal/internal/terminal/screen"

// The two models can discuss inside a turn. Each thing one of them says to the other has
// a small line above its words that names it, and one below them that says how it ended.

// exchange takes what is told of an exchange: that it begins or, with the same number
// again, how it ended. After a restart it comes once, with its result, before its words.
func (w *window) exchange(k *talk, t *turn, x Exchange) {
	if t.open.Number == x.Number {
		t.open, k.exchanges[t.openAt] = x, x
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
	if k.turn.over || !under(k.turn) && under(other.turn) {
		return word
	}
	return ""
}

// advice is what the button under a reply of the adviser passes on, "" for no button. In
// a turn in which the two have discussed that is only an objection that is still open:
// the last thing either of them said is a look of the adviser, and it objects.
// Any other reply of the adviser is passed on whole.
func (w *window) advice(key int) string {
	all := w.main.all()
	var last Exchange
	from := 0
	for i, e := range all {
		if e.Kind == screen.You && e.Note == "" { // a turn begins
			last, from = Exchange{}, 0
		} else if x, ok := w.main.exchangeAt(e.Key); ok && x.Number > last.Number {
			last, from = x, i
		}
	}
	if last.Number == 0 {
		_, reply := w.main.reply(key)
		return replyText(reply)
	}
	if last.Kind != ExchangeLook && last.Kind != ExchangeSecondLook || last.Result != ResultObjected {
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
	case ExchangeGuidance:
		what = "Guidance for the lead"
	case ExchangeToAdviser:
		what = "To the adviser"
	case ExchangeAnswer:
		what = "Answer to the lead"
	case ExchangeGoesOn:
		what = "The lead goes on"
	case ExchangeLook:
		what = "Look at the result"
	case ExchangeRepair:
		what = "Answer to the objection"
	case ExchangeSecondLook:
		what = "Second look at the result"
	}
	if x.Number > 0 {
		return numbered("", x.Number) + between + what
	}
	return what
}

// below is the line under the words of an exchange that has ended, "" when the line above
// and the words say it all. An opinion must not read like a check that was passed, and
// what nobody said must not read like agreement.
func (x Exchange) below() string {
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
		switch {
		case looks:
			return "The look was not finished."
		case x.Kind == ExchangeRepair:
			return "The answer to the objection was not finished."
		}
		return "This was not finished."
	}
	return ""
}
