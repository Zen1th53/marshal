package terminal

import (
	"strings"
	"unicode"
)

// named gives an engine and a model the names they have in the list, however the
// reply calls them, so that each has one name everywhere. What the list does not
// have stays as it is.
func (w *window) named(engine, model string) (string, string) {
	for _, e := range w.engines {
		if !strings.EqualFold(e.ID, engine) && !strings.EqualFold(e.Name, engine) {
			continue
		}
		best, words := "", 0
		for _, m := range e.Models {
			if m.ID == model || m.Name == model {
				return e.Name, m.Name
			}
			// "GPT 6 Luna" and "gpt-6-luna" are what the list calls "6 Luna".
			if n := endsWith(wordsOf(model), wordsOf(m.Name)); n > words {
				best, words = m.Name, n
			}
		}
		if best != "" {
			model = best
		}
		return e.Name, model
	}
	return engine, model
}

func wordsOf(name string) []string {
	return strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r != '.' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// endsWith returns how many words end has when all ends with them, else 0.
func endsWith(all, end []string) int {
	if len(end) > len(all) {
		return 0
	}
	for i, word := range end {
		if all[len(all)-len(end)+i] != word {
			return 0
		}
	}
	return len(end)
}

// rename writes the lines of facts again, after the list of engines has come.
func (w *window) rename() {
	for _, k := range append([]*talk{w.main}, w.jobs...) {
		for i := range k.entries {
			e := &k.entries[i]
			if f, ok := k.facts[e.Key]; ok {
				if text := w.factsLine(f); text != e.Text {
					e.Text = text
					e.Rev++
				}
			}
		}
	}
}
