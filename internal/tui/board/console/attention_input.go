package console

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/tui/board/model"
)

// Handle reports whether the event was consumed. The parent retains Tab,
// TYPE input, pending-list access, pause/report and all unclaimed bindings.
func (a *Attention) Handle(k AttentionKey) bool {
	if k.Legacy || !a.keys {
		a.cancel()
		return false
	}
	if k.Target != a.Target() {
		a.cancel()
		return true
	}
	if a.Editing() {
		if !a.shown && k.Key != "esc" && k.Key != "tab" {
			return true
		}
		return a.edit(k)
	}
	if route := a.controller.RouteStop; route != nil && route(k) {
		a.cancel()
		return true
	}
	if len(a.items) == 0 {
		return false
	}
	if k.Key == "enter" {
		if a.choice.ID == "" && a.current().chatKey() {
			return false
		}
		if a.shown && a.choice.ID != "" && k.Deliberate && !k.Burst {
			a.submit()
			return true
		}
		if a.shown && a.choice.ID != "" && k.Early {
			// A number keeps its question, so the next Enter answers it.
			if slices.ContainsFunc(a.options(), func(o attentionOption) bool { return o.numbered() && o.choice == a.choice }) {
				a.feedback = "That Enter came too soon. Press Enter once more."
				return true
			}
			a.feedback = "That Enter came too soon, so nothing was done. Press the key again, then Enter a moment later."
		}
		a.cancel()
		return true
	}
	if a.choice.ID != "" {
		if !k.Burst && a.asks(k.Key) {
			// The same key again keeps the question; its pause starts over.
			a.controller.Arm()
			return true
		}
		a.cancel()
		if k.Key == "esc" || k.Key == "y" || k.Key == "n" {
			return true
		}
	}
	if k.Burst || k.Key == "paste" {
		return k.Key == "y" || k.Key == "n" || k.Key == "paste"
	}
	if !a.shown {
		return k.Key == "y" || k.Key == "n"
	}
	for _, o := range a.options() {
		if o.key != k.Key || !slices.Contains(a.painted, o) {
			continue
		}
		if o.action != 0 {
			a.input.Update([]model.InboxItem{*a.current().request})
			if !a.input.Begin(o.action) {
				return true
			}
		}
		a.feedback = ""
		a.choice, a.noting = o.choice, o.note
		if o.now {
			a.submit()
			return true
		}
		a.controller.Arm()
		return true
	}
	switch k.Key {
	case "y", "n":
		if a.current().Where == "" {
			return false
		}
		a.feedback = "Nothing was done: " + k.Key + " is not a key of this card."
	case "left", "right":
		return a.Page(k.Target.Revision, k.Key == "right")
	case "d", "esc":
		if it := a.current(); k.Key == "d" && len(it.Files) == 0 && it.Tree != "" {
			a.feedback = "The changes are still being read. Press d again in a moment."
			return true
		}
		if len(a.current().Files) == 0 || k.Key == "esc" && !a.diff {
			return false
		}
		a.diff = !a.diff
		a.offset = 0
	case "[", "]":
		if !a.diff || len(a.current().Files) < 2 {
			return false
		}
		a.diffRows = nil
		a.file = attentionStep(a.file, len(a.current().Files), k.Key == "]")
		a.offset = 0
	case "j", "down", "k", "up", "pgup", "pgdown":
		if a.limit == 0 {
			return false
		}
		step := 1
		if k.Key == "pgup" || k.Key == "pgdown" {
			step = a.page
		}
		if k.Key == "pgup" || k.Key == "k" || k.Key == "up" {
			step = -step
		}
		a.offset = min(a.limit, max(0, a.offset+step))
	default:
		return false
	}
	return true
}

// asks reports whether key asked the question that waits for Enter.
func (a *Attention) asks(key string) bool {
	return slices.ContainsFunc(a.options(), func(o attentionOption) bool { return o.key == key && o.choice == a.choice })
}

func attentionStep(i, n int, forward bool) int {
	if forward {
		return (i + 1) % n
	}
	return (i + n - 1) % n
}

// Keep the existing inbox editor and its typed-ID, reassign and reason
// checks. Paste is one text event, never a sequence of decision keys.
func (a *Attention) edit(k AttentionKey) bool {
	switch k.Key {
	case "esc":
		a.cancel()
	case "tab":
		a.cancel()
		return false
	case "backspace":
		if r := []rune(a.note); a.noting && len(r) > 0 {
			a.note = string(r[:len(r)-1])
		}
		a.input.Backspace()
	case "paste":
		a.write(k.Paste)
	case "enter":
		if a.noting {
			if !k.Burst && (a.note != "" || k.Deliberate) {
				a.submit()
			}
			break
		}
		if !k.Burst && (!a.input.RequiresDeliberateEnter() || k.Deliberate) {
			a.submit()
		}
	default:
		if utf8.RuneCountInString(k.Key) == 1 {
			a.write(k.Key)
		}
	}
	return true
}

func (a *Attention) write(text string) {
	if a.noting {
		a.note += text
		return
	}
	a.input.Input(text)
}

func (a *Attention) submit() {
	if !a.available(a.choice) {
		a.cancel()
		return
	}
	answer := AttentionAnswer{ID: a.current().ID(), Choice: a.choice}
	if a.input.Confirming() {
		d, ok := a.input.Confirm()
		if !ok {
			return
		}
		expected := a.current().request.Request
		d.Reason = attentionText(d.Reason)
		answer.Inbox, answer.Expected = &d, &expected
	}
	noting, note := a.noting, a.note
	answer.Note = strings.TrimSpace(attentionText(note))
	a.cancel()
	result := a.controller.Submit(answer)
	a.feedback = result.Feedback
	if noting && result.Feedback != "" && !result.Sent && !result.Stale {
		a.choice, a.noting, a.note = answer.Choice, true, note // it can be sent again
	}
	if result.Sent || result.Stale {
		if a.sent == nil {
			a.sent = make(map[AttentionID]bool)
		}
		a.sent[answer.ID] = true
	}
	if result.Stale {
		a.feedback = "Request changed or closed."
	}
}

// ReworkRow is a complete action label in the last rendered card.
type ReworkRow struct {
	Row, Width int
	Key        string
}

func (a *Attention) ReworkRows() []ReworkRow {
	if !a.shown {
		return nil
	}
	return a.reworkRows
}

// ClickRework uses the painted choice. Submit checks the live revision too.
func (a *Attention) ClickRework(target AttentionID, key string) {
	if target != a.Target() || !slices.ContainsFunc(a.ReworkRows(), func(r ReworkRow) bool { return r.Key == key }) {
		return
	}
	if key == "enter" && a.choice.ID == "pause.rework" {
		a.submit()
		return
	}
	for _, o := range a.painted {
		if o.choice.ID == "pause.rework" && o.key == key {
			a.choice = o.choice
			if key == "k" || key == "x" {
				a.controller.Arm()
				return
			}
			a.submit()
			return
		}
	}
}
