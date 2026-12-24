package terminal

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// Two pages behind Help: what Marshal uses on this computer, and what became of the
// reports.

func (w *window) openInventory() {
	var all []InventoryLine
	read := false
	var p *page
	look := func() {
		w.load(p, "", func() (func(), error) {
			got := w.needs.Install.Inventory(w.ctx)
			return func() { all, read = got, true }, nil
		})
	}
	p = w.openSheet(&sheet{title: "What Marshal uses here", wide: true, back: w.openHelp, rows: func(width int) []row {
		if !read {
			return nil
		}
		var rows []row
		for _, l := range all {
			rows = append(rows, words(strings.TrimSuffix(l.Name+": "+l.Value, ": "), screen.Normal, 0, width)...)
			if l.From != "" {
				rows = append(rows, words("from "+l.From, screen.Quiet, 2, width)...)
			}
			rows = append(rows, words(l.Problem, screen.Wrong, 2, width)...)
			if label, do := w.checkButton(Check{Button: l.Button}); do != nil {
				r := push(label, do)
				r.Indent = 2
				rows = append(rows, r)
			}
		}
		if len(all) == 0 {
			rows = words("Nothing could be found out.", screen.Quiet, 0, width)
		}
		return append(rows, gap(), push("Look again", look))
	}})
	look()
}

func (w *window) openEarlierReports() {
	var all []EarlierReport
	read := false
	p := w.openSheet(&sheet{title: "Earlier reports", wide: true, back: w.openHelp, rows: func(width int) []row {
		if read && len(all) == 0 {
			return words("No report was made yet.", screen.Quiet, 0, width)
		}
		var rows []row
		for i, r := range all {
			if i > 0 {
				rows = append(rows, gap())
			}
			rows = append(rows, words(strings.TrimSpace(w.clock(r.At)+"  "+strings.Join(strings.Fields(r.About), " ")), screen.Normal, 0, width)...)
			tone := screen.Quiet
			if r.Sent {
				tone = screen.Fine
			}
			rows = append(rows, words(r.Sentence, tone, 2, width)...)
			if r.File != "" {
				rows = append(rows, words("It is kept in "+r.File, screen.Quiet, 2, width)...)
			}
		}
		return rows
	}})
	w.load(p, "", func() (func(), error) {
		got := w.needs.Install.EarlierReports()
		return func() { all, read = got, true }, nil
	})
}
