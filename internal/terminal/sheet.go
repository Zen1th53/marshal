package terminal

import (
	"slices"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// sheet is what is particular to a page of settings, functions or help: its rows
// are made anew at every painting, and each row brings along what its click does.
type sheet struct {
	title string
	wide  bool
	back  func() // nil leads to the Actions menu
	rows  func(width int) []row

	field *editor.Text // a text to write, or nil
	label string       // what it is for
	enter func()       // what Enter does there; a row does the same by a click
	why   int          // the key of the card whose no gets this text, or 0

	look func(text string) // there is Find on the page, and this hears every change of it

	// again returns how to read once more what the page shows, for when something was changed
	// elsewhere; nil where that changes nothing. See readAgain.
	again func() func() (func(), error)

	// forgot takes the name of a memory off the page when that memory was forgotten; nil
	// where none is named.
	forgot func(id string)

	// Refresh a held branch when it becomes available, even during a read.
	branchReady   func()
	branchPending bool
}

type row struct {
	screen.Row
	do   func()
	side func() // the click on Row.Side
}

const pressSide = "side." // the second button of a row

// openSheet puts a sheet on the screen in the place of the page before it.
func (w *window) openSheet(s *sheet) *page {
	w.leaveMention()
	p := &page{kind: sheetPage, show: -1, sheet: s}
	w.page, w.boxed, w.moved = p, false, w.now()
	return p
}

// load gets what a page shows. A failure is told in the given words, or in those
// of the error when there are none. The newest of several counts.
func (w *window) load(p *page, failed string, get func() (func(), error)) {
	p.waiting, p.failed = true, ""
	p.loads++
	load := p.loads
	w.later(func() func() {
		put, err := get()
		return func() {
			if load != p.loads {
				return
			}
			p.waiting = false
			before := p.shown
			if put != nil {
				put()
			}
			if w.page == p && p.sheet != nil && p.sheet.branchPending {
				p.sheet.branchPending = false
				p.sheet.branchReady()
			}
			// Only rows that move can come under a second click.
			if !slices.EqualFunc(before, p.preview(w, actions.Now{}).Rows, func(a, b screen.Row) bool { return a.Label == b.Label }) {
				w.moved = w.now()
			}
			if err != nil {
				p.failed = failed
				if failed == "" {
					p.failed = sentence(err)
				}
			}
		}
	})
}

// sentence is the text of an error whose text is meant for the user, written like the
// rest of the window.
func sentence(err error) string {
	text := strings.TrimSpace(err.Error())
	if text == "" {
		return "This could not be done."
	}
	first := []rune(text)
	first[0] = unicode.ToUpper(first[0])
	if !strings.ContainsRune(".!?…", first[len(first)-1]) {
		first = append(first, '.')
	}
	return string(first)
}

func (p *page) viewSheet(w *window, v *screen.Page) {
	s := p.sheet
	v.Title, v.Wide = s.title, s.wide
	if s.field != nil {
		l := s.field.Lines(p.fieldWidth(w))
		v.Field = &screen.Writable{Label: s.label, Rows: l.Rows, Row: l.Row, Col: l.Col}
	}
	v.Find = s.look != nil
	p.do, p.side = nil, nil
	for i, r := range s.rows(screen.PageText(w.cols, s.wide, w.placed())) {
		if r.do != nil {
			r.ID = numbered(pressRow, i)
		}
		if r.side != nil {
			r.Side.ID = numbered(pressSide, i)
		}
		v.Rows, p.do, p.side = append(v.Rows, r.Row), append(p.do, r.do), append(p.side, r.side)
	}
}

func item(label, note string, do func()) row {
	return row{screen.Row{Button: screen.Button{Label: label}, Note: note, Off: do == nil}, do, nil}
}

func push(label string, do func()) row {
	return row{screen.Row{Button: screen.Button{Label: label}, Push: true, Off: do == nil}, do, nil}
}

func title(label string) row {
	return row{Row: screen.Row{Button: screen.Button{Label: label}, Head: true}}
}

func gap() row { return row{Row: screen.Row{Words: true}} }

// words are rows of plain words, broken for the page.
func words(text string, tone screen.Tone, indent, width int) []row {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var rows []row
	for _, line := range screen.Wrap(text, width-indent) {
		rows = append(rows, row{Row: screen.Row{Button: screen.Button{Label: line}, Words: true, Tone: tone, Indent: indent}})
	}
	return rows
}

// Compare rows on a copy. Only a paint can replace the click handlers
// belonging to the visible frame.
func (p page) preview(w *window, now actions.Now) *screen.Page {
	return p.view(w, now)
}
