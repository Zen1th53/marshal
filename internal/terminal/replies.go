package terminal

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What can be done with what was said: copy a reply, look at its details, and
// find a word in the conversation.

const (
	copyReply    = "copy."    // the key of its line of facts
	replyDetails = "details." // in the same way
)

// replyButtons stand under the facts of a reply.
func replyButtons(key int) []screen.Button {
	return []screen.Button{{ID: numbered(copyReply, key), Label: "Copy"}, {ID: numbered(replyDetails, key), Label: "Details"}}
}

// reply returns the entries of the reply that ends with the entry of that key,
// and the message before it, or nil.
func (k *talk) reply(key int) (asked *screen.Entry, all []screen.Entry) {
	entries := k.all()
	end := slices.IndexFunc(entries, func(e screen.Entry) bool { return e.Key == key })
	if end < 0 {
		return nil, nil
	}
	start := end
	for start > 0 && entries[start-1].Kind != screen.You && entries[start].Kind != screen.Named {
		start--
	}
	for i := start - 1; i >= 0 && asked == nil; i-- { // the reply of the other model can stand between
		if entries[i].Kind == screen.You {
			asked = &entries[i]
		}
	}
	return asked, entries[start : end+1]
}

func replyText(all []screen.Entry) string {
	var parts []string
	for _, e := range all {
		if e.Kind == screen.Reply {
			parts = append(parts, strings.TrimSpace(e.Text))
		}
	}
	return strings.Join(parts, "\n\n")
}

// copy puts a text on the clipboard: through this computer, or else by asking the
// terminal, which gives no answer.
func (w *window) copy(what, text string) {
	if text == "" {
		w.notice = "There is no text to copy."
		return
	}
	ask := func() {
		w.device.Copy(text)
		w.notice = what + " was sent to your terminal's clipboard. Some terminals do not take it."
	}
	if w.needs.Copy == nil {
		ask()
		return
	}
	w.later(func() func() {
		err := w.needs.Copy(w.ctx, text)
		return func() {
			if err != nil {
				ask()
			} else {
				w.notice = what + " is on the clipboard."
			}
		}
	})
}

// openDetails shows one reply with everything that is known of it.
func (w *window) openDetails(k *talk, key int) {
	if asked, all := k.reply(key); asked == nil && all == nil {
		return
	}
	w.openSheet(&sheet{title: "This reply", wide: true, back: w.closePage, rows: func(width int) []row {
		asked, all := k.reply(key)
		if len(all) == 0 {
			return words("This is not in the conversation any more.", screen.Quiet, 0, width)
		}
		rows := []row{push("Copy the reply", func() { w.copy("The reply", replyText(all)) })}
		if asked != nil && asked.Text != "" {
			text := asked.Text
			rows = append(rows, push("Copy your message", func() { w.copy("Your message", text) }),
				push("Write your message again", func() { w.again(text) }))
		}
		if asked != nil && k.turns[asked.Key] != "" && w.needs.CopyConversation != nil {
			before := k.turns[asked.Key]
			rows = append(rows, push("Go back to before this message", func() { w.goBack(before) }))
		}
		rows = append(rows, gap())
		if asked != nil {
			rows = append(rows, words("Sent at "+asked.At, screen.Quiet, 0, width)...)
		}
		if at := all[0].At; at != "" {
			rows = append(rows, words("Reply from "+at, screen.Quiet, 0, width)...)
		}
		steps := false
		for _, e := range all {
			switch e.Kind {
			case screen.Facts:
				rows = append(rows, words(e.Text, screen.Quiet, 0, width)...)
			case screen.Step:
				steps = true
			}
		}
		if !steps {
			return rows
		}
		rows = append(rows, gap(), title("What it did"))
		for _, e := range all {
			if e.Kind != screen.Step {
				continue
			}
			mark, tone := "• ", screen.Normal
			switch e.State {
			case screen.Done:
				mark, tone = "✓ ", screen.Fine
			case screen.Failed:
				mark, tone = "✗ ", screen.Wrong
			case screen.Refused:
				mark, tone = "– ", screen.Quiet
			}
			said := mark + e.Text
			if e.Note != "" {
				said += between + e.Note
			}
			rows = append(rows, words(said, tone, 0, width)...)
			printed := words(strings.TrimRight(e.Output, " \n"), screen.Quiet, 4, width)
			if len(printed) > linesMost {
				printed = printed[len(printed)-linesMost:]
			}
			rows = append(rows, printed...)
			rows = append(rows, changeRows(e, width)...)
		}
		return rows
	}})
}

// changeRows are the lines that a step changed.
func changeRows(e screen.Entry, width int) []row {
	text := strings.TrimRight(e.Change, " \n")
	if text == "" || e.State == screen.Refused {
		return nil
	}
	var rows []row
	for _, l := range strings.Split(text, "\n") {
		tone := screen.Normal
		if strings.HasPrefix(l, "+") {
			tone = screen.Fine
		} else if strings.HasPrefix(l, "-") {
			tone = screen.Wrong
		}
		rows = append(rows, words(l, tone, 4, width)...)
	}
	if n := len(rows) - linesMost; n > 0 {
		return append(rows[:linesMost], words(numbered("… ", n)+" more lines", screen.Quiet, 4, width)...)
	}
	return rows
}

// openFind looks for words in what is on the screen. A click leads to the place.
func (w *window) openFind() {
	k := w.at
	var p *page
	p = w.openSheet(&sheet{title: "Find in this conversation", wide: true, look: func(string) {}, rows: func(width int) []row {
		find := strings.ToLower(strings.TrimSpace(p.find.String()))
		if find == "" {
			return words("Write a word that was said.", screen.Quiet, 0, width)
		}
		var rows []row
		at := ""
		writes := "Marshal"
		for _, e := range k.all() {
			if e.At != "" {
				at = e.At
			}
			if e.Kind == screen.You {
				writes = "Marshal"
			} else if e.Kind == screen.Named {
				writes = e.Text
				continue
			}
			said := e.Text + "\n" + e.Output + "\n" + e.Change
			for _, s := range e.Steps {
				said += "\n" + s.Text
			}
			snippet, ok := around(said, find)
			if !ok || e.Kind == screen.Facts {
				continue
			}
			who := writes
			if e.Kind == screen.You {
				who = "You"
			}
			rows = append(rows, item(snippet, who+"  "+at, func() {
				if w.covers() {
					w.closePage()
				}
				if w.at == k {
					w.screen.Show(e.Key)
				}
			}))
		}
		if len(rows) == 0 {
			return words("Nothing found.", screen.Quiet, 0, width)
		}
		return rows
	}})
}

// around returns a text in one line, from a little before what was found in it.
func around(text, find string) (string, bool) {
	text = strings.Join(strings.Fields(text), " ")
	at := strings.Index(strings.ToLower(text), find)
	if at < 0 {
		return "", false
	}
	const before = 20
	runes := 0
	for i := range text {
		if i >= at {
			break
		}
		runes++
	}
	if runes > before {
		all := []rune(text)
		text = "…" + string(all[min(runes-before, len(all)):])
	}
	return text, true
}
