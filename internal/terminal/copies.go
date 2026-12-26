package terminal

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/files"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The saved copies of what Marshal keeps about the project, and the conversations that
// the user had with the engines themselves.

var (
	errNotWritten = errors.New("The file could not be written there.")
	errNotRead    = errors.New("This file cannot be read here.")
)

func (w *window) openCopies() {
	n := w.needs.Copies
	var all []SavedCopy
	unreadable, read := 0, false
	said := ""
	var p *page
	load := func(done string, change func() error) {
		if p.waiting {
			return
		}
		said = ""
		w.load(p, "", func() (func(), error) {
			if change != nil {
				if err := change(); err != nil {
					return nil, err
				}
			}
			got, bad, err := n.List()
			return func() {
				if err == nil || len(got) > 0 {
					all, unreadable, read = got, bad, true
				}
				if err == nil {
					said = done
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Saved copies", wide: true, back: w.openHelp, rows: func(width int) []row {
		if !read && !p.waiting && p.failed == "" {
			return nil
		}
		rows := words("A copy holds what Marshal keeps about this project: the conversations, the memory, the tasks and the map. Your own files are not in it.", screen.Quiet, 0, width)
		if n.Save != nil {
			rows = append(rows, push("Save a copy now", func() { load("The copy is saved.", n.Save) }))
		}
		if n.Take != nil {
			rows = append(rows, push("Add a copy from a file", func() {
				w.openFilesFor(w.home(), false, &want{title: "Which file", back: w.openCopies, take: w.takeCopy})
			}))
		}
		rows = append(rows, words(said, screen.Fine, 0, width)...)
		if unreadable > 0 {
			rows = append(rows, words(count(unreadable, "copy", "copies")+" cannot be read.", screen.Wrong, 0, width)...)
		}
		rows = append(rows, gap())
		if read && len(all) == 0 {
			rows = append(rows, words("There is no copy yet.", screen.Quiet, 0, width)...)
		}
		for _, c := range all {
			rows = append(rows, item(c.name(w), size(c.Size), func() { w.openCopy(c) }))
			rows = append(rows, words(c.about(), screen.Quiet, 2, width)...)
		}
		return rows
	}})
	load("", nil)
	p.sheet.again = func() func() (func(), error) {
		return func() (func(), error) {
			got, bad, err := n.List()
			return func() { all, unreadable, read = got, bad, true }, err
		}
	}
}

func (c SavedCopy) name(w *window) string { return strings.TrimSpace(w.clock(c.Made) + "  " + c.Name) }

func (c SavedCopy) about() string {
	var parts []string
	if !c.Same {
		parts = append(parts, "of another project")
	}
	if c.Safety {
		parts = append(parts, "made by itself, before another copy was brought back")
	}
	return strings.Join(parts, between)
}

// openCopy shows one copy with what can be done with it.
func (w *window) openCopy(c SavedCopy) {
	n := w.needs.Copies
	sure, fine := false, false
	back, anew := false, false // it is asked whether to bring it back; Marshal starts anew
	var p *page
	do := func(act func() error, then func()) func() {
		return func() {
			if p.waiting {
				return
			}
			fine = false
			w.load(p, "", func() (func(), error) {
				err := act()
				return func() {
					if err == nil {
						then()
					}
				}, err
			})
		}
	}
	remove := do(func() error { return n.Remove(c.ID) }, func() {
		w.notice = "The copy is removed."
		if w.page == p {
			w.openCopies()
		}
	})
	restore := do(func() error { return n.Restore(c.ID) }, func() { back, anew = false, true })
	p = w.openSheet(&sheet{title: "A saved copy", wide: true, back: w.openCopies, rows: func(width int) []row {
		rows := words(c.name(w), screen.Normal, 0, width)
		rows = append(rows, words(strings.TrimPrefix(c.about()+between+size(c.Size), between), screen.Quiet, 0, width)...)
		if anew {
			return append(append(rows, gap()), words("Marshal starts anew now, and then tells whether the copy was brought back.", screen.Normal, 0, width)...)
		}
		if back {
			return append(append(append(append(rows, gap()),
				words("What Marshal keeps now is saved as a copy first. Your own files stay as they are. Marshal starts anew for this.", screen.Normal, 0, width)...),
				words(w.lostByAStart(), screen.Wrong, 0, width)...),
				push("Leave it", func() { back = false; w.moved = w.now() }), push("Yes, bring it back", restore))
		}
		if sure {
			return append(append(append(rows, gap()), words("This copy goes, and cannot be brought back.", screen.Normal, 0, width)...),
				push("Keep it", func() { sure = false; w.moved = w.now() }), push("Yes, remove it", remove))
		}
		if fine {
			rows = append(rows, words("It is whole.", screen.Fine, 0, width)...)
		}
		rows = append(rows, gap())
		if n.Restore != nil {
			rows = append(rows, push("Bring it back", func() { back = true; w.moved = w.now() }))
		}
		if n.Check != nil {
			rows = append(rows, push("Is it whole?", do(func() error { return n.Check(c.ID) }, func() { fine = true })))
		}
		if n.Open != nil {
			rows = append(rows, push("Save it as a file, for another disk or computer", func() { w.saveCopy(c) }))
		}
		if n.Remove != nil {
			rows = append(rows, push("Remove it", func() { sure = true; w.moved = w.now() }))
		}
		return rows
	}})
}

// lostByAStart says what only this window has and what goes when Marshal starts anew.
func (w *window) lostByAStart() string {
	written := w.written() != "" || len(w.files) > 0 || len(w.aside) > 0
	waits := w.queue.Len() > 0 // what somebody else keeps is not in it
	switch {
	case written && waits:
		return "What you have written and not sent, and the messages that wait, would be lost."
	case written:
		return "What you have written and not sent would be lost."
	case waits:
		return "The messages that wait would be lost."
	}
	return ""
}

func (w *window) saveCopy(c SavedCopy) {
	back := func() { w.openCopy(c) }
	w.openFilesFor(w.home(), true, &want{title: "Where to", button: "Save the copy in this folder", back: back, take: func(folder string) {
		w.savePage("A copy as a file", back, func() (string, error) {
			name, content, err := w.needs.Copies.Open(c.ID)
			if err != nil {
				return "", err
			}
			defer content.Close()
			path, err := files.Save(folder, name, content)
			if err != nil {
				return "", errNotWritten
			}
			return path, nil
		})
	}})
}

// takeCopy adds a file to the list.
func (w *window) takeCopy(path string) {
	p := w.openSheet(&sheet{title: "Add a copy", wide: true, back: w.openCopies, rows: func(int) []row { return nil }})
	w.load(p, "", func() (func(), error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, errNotRead
		}
		defer f.Close()
		err = w.needs.Copies.Take(f)
		return func() {
			if err == nil {
				w.notice = "The copy is in the list."
				if w.page == p {
					w.openCopies()
				}
			}
		}, err
	})
}

// size is a number of bytes in words.
func size(bytes int64) string {
	switch {
	case bytes <= 0:
		return ""
	case bytes < 1000*1000:
		return fmt.Sprintf("%d kB", max(bytes/1000, 1))
	case bytes < 1000*1000*1000:
		return fmt.Sprintf("%.1f MB", float64(bytes)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
}

const talksElsewhere = "talks." // the first row of the list of conversations

// openTalks looks for the conversations outside Marshal. A click opens one here.
func (w *window) openTalks() {
	var talks []Talk
	var notes []string
	read := false
	var p *page
	look := func() {
		if p.waiting {
			return
		}
		w.load(p, "The conversations with the engines could not be looked for.", func() (func(), error) {
			got, said, err := w.needs.Elsewhere(w.ctx)
			return func() { talks, notes, read = got, said, err == nil || len(got) > 0 }, err
		})
	}
	p = w.openSheet(&sheet{title: "Conversations held outside Marshal", wide: true, back: w.openConversations, rows: func(width int) []row {
		if !read {
			return nil
		}
		rows := words("You held these in this folder with the engines themselves. What you go on with here is a new conversation, and the old one stays as it is.", screen.Quiet, 0, width)
		for _, n := range notes {
			rows = append(rows, words(n, screen.Wrong, 0, width)...)
		}
		rows = append(rows, gap())
		if len(talks) == 0 {
			rows = append(rows, words("None was found.", screen.Quiet, 0, width)...)
		}
		for _, t := range talks {
			name := oneLine(t.Title)
			if name == "" {
				name = "Untitled"
			}
			var open func()
			if t.ID != "" {
				open = func() {
					if w.bound() {
						w.notice = "The reply is still coming."
						return
					}
					w.page = nil
					w.open(t.ID)
				}
			}
			rows = append(rows, item(name, strings.TrimSpace(t.Engine+"  "+w.clock(t.At)), open))
			if open == nil {
				rows = append(rows, words("It cannot be shown here.", screen.Quiet, 2, width)...)
			}
		}
		return append(rows, gap(), push("Look again", look))
	}})
	look()
}
