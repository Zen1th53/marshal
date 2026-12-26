package terminal

import (
	"context"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// openHelp shows what there is about Marshal itself.
func (w *window) openHelp() {
	n := w.needs.Install
	version := ""
	if n.Version != nil {
		version = n.Version()
	}
	p := w.openSheet(&sheet{title: "Help and updates", rows: func(width int) []row {
		var rows []row
		if version != "" {
			rows = append(rows, words("Marshal "+version, screen.Quiet, 0, width)...)
		}
		if n.FirstUse != nil {
			rows = append(rows, item("Is everything ready here", "", w.openChecks))
		}
		if n.Inventory != nil {
			rows = append(rows, item("What Marshal uses here", "", w.openInventory))
		}
		if w.needs.Copies.List != nil {
			rows = append(rows, item("Saved copies of what Marshal keeps", "", w.openCopies))
		}
		if n.LookForUpdate != nil {
			rows = append(rows, item("Look for a newer Marshal", "", w.openUpdate))
		}
		if n.PrepareReport != nil && n.SendReport != nil {
			rows = append(rows, item("Report a problem", "", func() { w.openReport("", w.openHelp) }))
		}
		if n.EarlierReports != nil {
			rows = append(rows, item("Earlier reports", "", w.openEarlierReports))
		}
		return rows
	}})
	if w.needs.Copies.List == nil && n.FirstUse == nil && n.LookForUpdate == nil && n.Inventory == nil && n.EarlierReports == nil && (n.PrepareReport == nil || n.SendReport == nil) {
		p.failed = "Checks, updates and reports cannot be reached from this window."
	}
}

func (w *window) openChecks() {
	var checks []Check
	var p *page
	look := func() {
		w.load(p, "", func() (func(), error) {
			all := w.needs.Install.FirstUse(w.ctx)
			return func() {
				checks = all
				w.checks = needed(all)
			}, nil
		})
	}
	p = w.openSheet(&sheet{title: "Is everything ready here", back: w.openHelp, rows: func(width int) []row {
		var rows []row
		for _, c := range checks {
			if c.Ready {
				rows = append(rows, words("✓ "+c.Name, screen.Fine, 0, width)...)
				continue
			}
			if c.CanWait {
				rows = append(rows, words("– "+c.Name+", which can wait", screen.Normal, 0, width)...)
			} else {
				rows = append(rows, words("! "+c.Name, screen.Wrong, 0, width)...)
			}
			rows = append(rows, words(c.Sentence, screen.Normal, 2, width)...)
			for _, one := range c.ways() {
				if len(c.Ways) > 0 {
					rows = append(rows, words(one.line(), screen.Normal, 2, width)...)
				}
				if label, do := w.checkButton(one); do != nil {
					r := push(label, do)
					r.Indent = 2
					rows = append(rows, r)
				}
			}
		}
		if len(checks) > 0 {
			rows = append(rows, gap(), push("Look again", look))
		}
		return rows
	}})
	look()
}

func (w *window) openUpdate() {
	n := w.needs.Install
	var found *Update
	var p *page
	install := func() {
		if w.updating {
			return
		}
		w.updating, w.updated, w.moved = true, nil, w.now()
		version := found.Version
		w.stream(func(ctx context.Context) {
			ended := false
			if all := n.InstallUpdate(ctx, version); all != nil {
				for l := range all {
					ended = ended || l.Done || l.Failed
					w.post(func() { w.updated = append(w.updated, l) })
				}
			}
			if !ended {
				w.post(func() { w.updated = append(w.updated, UpdateLine{Line: "The update broke off.", Failed: true}) })
			}
			w.post(func() {
				w.updating = false
				if w.page != p { // the page was closed in the meantime
					w.notice = w.updated[len(w.updated)-1].Line
				}
			})
		})
	}
	p = w.openSheet(&sheet{title: "Look for a newer Marshal", back: w.openHelp, rows: func(width int) []row {
		if found == nil {
			return nil
		}
		tone := screen.Normal
		if found.Failed {
			tone = screen.Wrong
		}
		rows := words(found.Sentence, tone, 0, width)
		over := false
		for _, l := range w.updated {
			tone := screen.Quiet
			if l.Done {
				tone, over = screen.Fine, true
			} else if l.Failed {
				tone = screen.Wrong
			}
			rows = append(rows, words(l.Line, tone, 0, width)...)
		}
		if found.Newer && n.InstallUpdate != nil && !w.updating && !over {
			rows = append(rows, gap(), push("Install "+found.Version, install))
		}
		if found.Newer && found.Page != "" {
			rows = append(rows, push("What is new", func() { w.browse(found.Page) }))
		}
		return rows
	}})
	w.load(p, "", func() (func(), error) {
		u := n.LookForUpdate(w.ctx)
		return func() { found = &u }, nil
	})
}

// openReport begins with what went wrong, when that is known.
func (w *window) openReport(wrong string, back func()) {
	text := &editor.Text{}
	text.Set(wrong)
	contact := &editor.Text{}
	var p *page
	var form func()
	show := func() {
		if p.waiting {
			return
		}
		page := p
		written, reach := text.String(), strings.TrimSpace(contact.String())
		w.load(p, "", func() (func(), error) {
			r, err := w.needs.Install.PrepareReport(written, reach)
			if err != nil {
				return nil, err
			}
			return func() {
				if w.page == page && written == text.String() && reach == strings.TrimSpace(contact.String()) {
					w.showReport(r, form)
				}
			}, nil
		})
	}
	form = func() {
		p = w.openSheet(&sheet{title: "Report a problem", wide: true, back: back,
			field: text, label: "What went wrong?", enter: func() { show() },
			rows: func(width int) []row {
				edit := func() {
					w.openSheet(&sheet{title: "Report a problem", wide: true, back: form, field: contact, label: "How to reach you (optional)", enter: form, rows: func(int) []row { return []row{push("Done", form)} }})
				}
				return append(words("Next you see exactly what would be sent.", screen.Quiet, 0, width), item("How to reach you (optional)", oneLine(contact.String()), edit), push("Next", show))
			}})
	}
	form()
}

func (w *window) showReport(r Report, back func()) {
	var p *page
	var outcome *Outcome
	n := w.needs.Install
	carry := func(do func() Outcome) func() {
		return func() {
			if p.waiting {
				return
			}
			w.load(p, "", func() (func(), error) {
				o := do()
				return func() { outcome = &o }, nil
			})
		}
	}
	send := carry(func() Outcome { return n.SendReport(w.ctx, r.ID) })
	kept := false // then it can still be sent
	keep := func() {
		kept = kept || !p.waiting
		carry(func() Outcome { return n.KeepReport(r.ID) })()
	}
	p = w.openSheet(&sheet{title: "This will be sent", wide: true, back: back, rows: func(width int) []row {
		label := r.Button
		if label == "" {
			label = "Send"
		}
		if outcome != nil {
			tone := screen.Normal
			if outcome.Sent {
				tone = screen.Fine
			}
			rows := words(outcome.Sentence, tone, 0, width)
			if outcome.File != "" {
				rows = append(rows, words("It is kept in "+outcome.File, screen.Quiet, 0, width)...)
			}
			if kept && !outcome.Sent {
				rows = append(rows, gap(), push(label, send))
			}
			return rows
		}
		rows := []row{push(label, send)}
		if n.KeepReport != nil {
			rows = append(rows, push("Keep it in a file and send nothing", keep))
		}
		return append(rows, fieldRows(r.Fields, width)...)
	}})
}

func fieldRows(fields []ReportField, width int) []row {
	var rows []row
	for _, f := range fields {
		rows = append(rows, words(f.Name, screen.Quiet, 0, width)...)
		rows = append(rows, words(f.Value, screen.Normal, 2, width)...)
	}
	return rows
}
