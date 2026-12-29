package terminal

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The page of what Marshal remembers of this project. The card of a memory that
// waits is in cards.go.

var memoryKinds = []struct{ id, name string }{{"decision", "Decision"}, {"fact", "Fact"}, {"preference", "Preference"}, {"warning", "Warning"}}

func kindName(id string) string {
	for _, k := range memoryKinds {
		if k.id == id {
			return k.name
		}
	}
	return id
}

// openMemories lists the memories that fit Find, and above them those that wait.
func (w *window) openMemories() {
	n := w.needs.Memory
	var all []Remembered
	read := false
	var p *page
	search := func(text string) {
		w.load(p, "The memories could not be read.", func() (func(), error) {
			got, err := n.Search(strings.TrimSpace(text))
			return func() {
				if err == nil || len(got) > 0 {
					all, read = got, true
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Memory", wide: true, look: search, rows: func(width int) []row {
		var rows []row
		if n.Add != nil {
			rows = append(rows, push("Write one down", func() { w.writeMemory(nil, w.openMemories) }))
		}
		if w.moreMemory() {
			rows = append(rows, push("Forgotten ones, files and engines", w.openMoreMemory))
		}
		if len(w.waiting) > 0 && p.find.String() == "" {
			rows = append(rows, gap(), title("Waits for your word"))
			for _, c := range w.waiting {
				rows = append(rows, item(c.Title, kindName(c.Kind), func() { w.openCandidate(c) }))
			}
		}
		if len(all) > 0 {
			rows = append(rows, gap(), title("Remembered"))
		}
		for _, m := range all {
			rows = append(rows, item(m.Title, kindName(m.Kind), func() { w.openMemory(m) }))
			rows = append(rows, w.withheldMemory(p, m, width)...)
		}
		if read && len(all) == 0 {
			say := "Nothing is remembered yet."
			if p.find.String() != "" {
				say = "Nothing found."
			}
			rows = append(append(rows, gap()), words(say, screen.Quiet, 0, width)...)
		}
		return rows
	}})
	w.askMemories()
	search("")
	p.sheet.forgot = func(id string) {
		// It goes now, even if the list cannot be read again.
		all = slices.DeleteFunc(slices.Clone(all), func(m Remembered) bool { return m.ID == id })
		w.moved = w.now()
		search(p.find.String())
	}
	p.sheet.again = func() func() (func(), error) {
		text := strings.TrimSpace(p.find.String())
		return func() (func(), error) {
			got, err := n.Search(text)
			return func() { all, read = got, true }, err
		}
	}
}

func (w *window) withheldMemory(p *page, m Remembered, width int) []row {
	if !m.Withheld {
		return nil
	}
	rows := words("Engines are not told this, because it may repeat something you forgot.", screen.Quiet, 0, width)
	tell := w.needs.Memory.TellAgain
	if tell == nil {
		return rows
	}
	return append(rows, push("Tell engines again", func() {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			err := tell(m.ID, m.Changed)
			return func() {
				if err == nil && w.page == p {
					w.openMemories()
				}
			}, err
		})
	}))
}

// leaveForgotten is for a page about one memory: when that is forgotten, the list comes in
// the place of the page.
func (w *window) leaveForgotten(shown string) func(string) {
	return func(id string) {
		if id == shown {
			w.openMemories()
		}
	}
}

// openCandidate shows one that waits, with its choices.
func (w *window) openCandidate(c Candidate) {
	replaced := ""
	if c.Replaces != nil {
		replaced = c.Replaces.ID
	}
	w.openSheet(&sheet{title: "Remember this?", wide: true, back: w.openMemories, forgot: w.leaveForgotten(replaced), rows: func(width int) []row {
		rows := append(words(c.Title, screen.Normal, 0, width), words(kindName(c.Kind), screen.Quiet, 0, width)...)
		rows = append(append(rows, gap()), words(c.Body, screen.Normal, 0, width)...)
		if old := c.replaces(); old != "" {
			rows = append(append(rows, gap()), words(old, screen.Quiet, 0, width)...)
		}
		rows = append(rows, gap())
		for _, choice := range c.Choices {
			rows = append(rows, push(choice.Label, func() { w.decideMemory(c, choice.ID); w.openMemories() }))
		}
		return rows
	}})
}

// openMemory shows one, to change it or to forget it.
func (w *window) openMemory(m Remembered) {
	n := w.needs.Memory
	sure := false
	why := &editor.Text{} // for Forget
	const inFiles = "Marshal takes this memory out of the saved copies of this project too, and tells you which it cannot clean. The files that the engines keep on this computer can still hold these words."
	stays, asked := inFiles, 0 // only the answer to the newest asking counts
	var p *page
	forget := func() {
		if p.waiting {
			return
		}
		reason := strings.TrimSpace(why.String())
		w.load(p, "", func() (func(), error) {
			err := n.Forget(m.ID, reason, m.Changed)
			return func() {
				if err != nil {
					return
				}
				w.behind, w.stale = true, true
				w.catchUp()
				w.notice = "Forgotten. Earlier messages in this project will no longer go to engines."
				w.askMemories() // one that waits can name it too
				if at := w.page; at != nil && at.sheet != nil && at.sheet.forgot != nil {
					at.sheet.forgot(m.ID) // the user may have gone to another page
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Memory", wide: true, back: w.openMemories, forgot: w.leaveForgotten(m.ID), rows: func(width int) []row {
		facts := []string{kindName(m.Kind)}
		if m.By != "" {
			facts = append(facts, "from "+m.By)
		}
		if !m.Made.IsZero() {
			facts = append(facts, w.clock(m.Made))
		}
		if m.Changed.Sub(m.Made) > time.Second {
			facts = append(facts, "changed "+w.clock(m.Changed))
		}
		facts = slices.DeleteFunc(facts, func(s string) bool { return s == "" })
		rows := append(words(m.Title, screen.Normal, 0, width), words(strings.Join(facts, between), screen.Quiet, 0, width)...)
		rows = append(append(rows, gap()), words(m.Body, screen.Normal, 0, width)...)
		rows = append(rows, gap())
		if sure {
			warning := "Marshal will stop sending engines this memory and all earlier messages from every conversation in this project. " +
				"You can still see your conversations. " + stays + " Marshal cannot take back what it already sent to providers. You cannot undo this."
			rows = append(rows, words(warning, screen.Normal, 0, width)...)
			return append(rows, push("Keep it", func() { sure, p.sheet.field, w.moved = false, nil, w.now() }), push("Yes, forget it", forget))
		}
		rows = append(rows, w.withheldMemory(p, m, width)...)
		if n.EditSeen != nil {
			rows = append(rows, push("Change it", func() { w.writeMemory(&m, func() { w.openMemory(m) }) }))
		}
		if n.History != nil {
			rows = append(rows, push("What happened to it", func() { w.openHistory(m) }))
		}
		if n.Forget != nil {
			rows = append(rows, push("Forget it", func() {
				sure, w.moved = true, w.now()
				p.sheet.field, p.sheet.label, p.sheet.enter = why, "Why? It can stay empty", forget
				if n.Stays == nil {
					return
				}
				stays = inFiles // until the copies are counted anew
				asked++
				asking := asked
				w.later(func() func() {
					said := cmp.Or(strings.TrimSpace(n.Stays()), inFiles)
					return func() {
						if asking != asked || said == stays {
							return
						}
						stays = said
						if sure && w.page == p {
							w.moved = w.now() // the buttons can stand elsewhere now
						}
					}
				})
			}))
		}
		return rows
	}})
}

// writeMemory lets the user write a memory, or change one.
func (w *window) writeMemory(m *Remembered, back func()) {
	n := w.needs.Memory
	text, kind := &editor.Text{}, "decision"
	if m != nil {
		text.Set(strings.TrimRight(m.Title+"\n"+m.Body, "\n"))
		kind = m.Kind
	}
	var p *page
	save := func() {
		head, body, _ := strings.Cut(strings.TrimSpace(text.String()), "\n")
		head, body = strings.TrimSpace(head), strings.TrimSpace(body)
		if head == "" {
			w.notice = "Write first what is to be remembered."
			return
		}
		if p.waiting {
			return
		}
		if body == "" { // one line says it all
			body = head
		}
		chosen := kind
		w.load(p, "", func() (func(), error) {
			var err error
			if m == nil {
				err = n.Add(head, body, chosen)
			} else {
				err = n.EditSeen(m.ID, head, body, chosen, m.Changed)
			}
			return func() {
				if err == nil {
					w.notice = "It is remembered."
					if w.page == p {
						w.openMemories()
					}
				}
			}, err
		})
	}
	name, changed := "Write one down", ""
	if m != nil {
		name, changed = "Change it", m.ID
	}
	p = w.openSheet(&sheet{title: name, wide: true, back: back, forgot: w.leaveForgotten(changed), field: text, label: "The first line is its name, the rest says it",
		enter: func() { text.Insert("\n") }, // a longer text; a click saves
		rows: func(int) []row {
			var rows []row
			for _, k := range memoryKinds {
				r := item(k.name, "", func() { kind = k.id })
				r.Mark = kind == k.id
				rows = append(rows, r)
			}
			return append(rows, gap(), push("Remember it", save))
		}})
}
