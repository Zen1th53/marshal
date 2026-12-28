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
	if t.open.Result == 0 {
		return
	}
	if text := t.open.below(); text != "" {
		w.say(k, screen.Entry{Kind: screen.Facts, Text: text})
	}
	t.open, t.over = Exchange{}, true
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
	under := func(t *turn) bool { return t.open.Number != 0 && t.open.Result == 0 }
	if k.turn.over || !under(k.turn) && under(other.turn) {
		return word
	}
	return ""
}

func (x Exchange) above() string {
	switch x.Kind {
	case KindGuidance:
		return "Guidance for the lead"
	case KindToAdviser:
		return "To the adviser"
	case KindAnswer:
		return "The adviser answers"
	case KindLook:
		return "Look at the result"
	case KindRepair:
		return "Repair after the look"
	case KindSecondLook:
		return "Second look"
	}
	return "A question to the adviser"
}

// below is the line with the result. An agreement is an opinion and no check that has
// passed, so it has no mark of one.
func (x Exchange) below() string {
	switch x.Result {
	case ResultGiven:
		return "The adviser gave its advice"
	case ResultNothing:
		return "The adviser has nothing to add"
	case ResultAgreed:
		return "The adviser agrees"
	case ResultObjected:
		if x.Kind == KindSecondLook {
			return "They do not agree"
		}
		return "The adviser objects"
	case ResultUnclear:
		return "The adviser gave no verdict"
	case ResultNotReached:
		return "The adviser was not reached"
	case ResultStopped:
		return "This was stopped before its end"
	case ResultAsked:
		return "The lead asked the adviser"
	case ResultWentOn:
		return "The lead went on without an answer"
	}
	// An answer needs no line: the words are there.
	return ""
}
