package terminal

import (
	"context"
	"fmt"
	"reflect"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// openSettings shows every setting with its present value. A click opens one in
// its place, and the one that was open closes.
func (w *window) openSettings() {
	n := w.needs.Settings
	var groups []SettingGroup
	open := ""
	var p *page
	list := func() {
		w.load(p, "The settings could not be read.", func() (func(), error) {
			got, err := n.List(w.ctx)
			return func() {
				if len(got) > 0 || err == nil {
					groups = got
				}
			}, err
		})
	}
	// change carries out a click and reads the list again. Clicks that come in the
	// meantime are carried out after it, one by one.
	var clicks []func() error
	var next func()
	next = func() {
		do := clicks[0]
		w.later(func() func() {
			err := do()
			return func() {
				if err != nil {
					w.notice = "This could not be changed."
				}
				if clicks = clicks[1:]; len(clicks) > 0 {
					next()
				} else {
					list()
					if n.Look == nil { // else that tells of it
						w.loadEngines()
					}
				}
			}
		})
	}
	change := func(do func() error) {
		if clicks = append(clicks, do); len(clicks) == 1 {
			next()
		}
	}
	set := func(id, option string) func() {
		if n.Set == nil {
			return nil
		}
		return func() { change(func() error { return n.Set(w.ctx, id, option) }) }
	}
	p = w.openSheet(&sheet{title: "Settings", wide: true, rows: func(width int) []row {
		var rows []row
		changed := false
		for _, g := range groups {
			if len(rows) > 0 {
				rows = append(rows, gap())
			}
			rows = append(rows, title(g.Heading))
			for _, s := range g.Settings {
				changed = changed || !s.Default
				if other, ok := s.other(); ok { // two options need no opening
					rows = append(rows, item(s.Title, s.Words, set(s.ID, other)))
					rows = append(rows, words(s.about(), screen.Quiet, 4, width)...)
					rows = append(rows, words(s.Note, screen.Wrong, 2, width)...)
					continue
				}
				rows = append(rows, item(s.Title, s.now(), func() {
					if open == s.ID {
						open = ""
					} else {
						open = s.ID
					}
					w.moved = w.now()
				}))
				rows = append(rows, words(s.Note, screen.Wrong, 2, width)...)
				if open == s.ID {
					rows = append(rows, n.opened(s, set, change, width)...)
				}
			}
		}
		if changed && n.Reset != nil {
			rows = append(rows, gap(), push("Everything back to the default", func() { change(func() error { return n.Reset("") }) }))
		}
		if w.needs.Install.Uninstall != nil && !w.removed && !w.removing {
			rows = append(rows, gap(), push("Remove Marshal from this computer", w.confirmRemoval))
		}
		return rows
	}})
	if n.List == nil {
		p.failed = "The settings cannot be reached from this window."
		return
	}
	list()
	p.sheet.again = func() func() (func(), error) {
		if len(clicks) > 0 { // it is read again after them
			return nil
		}
		return func() (func(), error) {
			got, err := n.List(w.ctx)
			return func() {
				if len(clicks) == 0 {
					groups = got
				}
			}, err
		}
	}
}

// now is the present value in a few words. A list of what is shown has no room.
func (s Setting) now() string {
	if s.Kind != SettingItems || len(s.Items) == 0 {
		return s.Words
	}
	on := 0
	for _, i := range s.Items {
		if i.On {
			on++
		}
	}
	return fmt.Sprintf("%d of %d", on, len(s.Items))
}

// other is the option a click on an on-off setting takes. One that needs more
// than that click has to be opened.
func (s Setting) other() (string, bool) {
	if s.Kind != SettingOnOff || s.PerProject || len(s.Parts) != 1 || len(s.Parts[0].Options) != 2 {
		return "", false
	}
	for _, o := range s.Parts[0].Options {
		if !o.Chosen {
			return o.ID, true
		}
	}
	return "", false
}

// about is the line on the chosen option of an on-off setting.
func (s Setting) about() string {
	for _, o := range s.Parts[0].Options {
		if o.Chosen {
			return s.Parts[0].About[o.ID]
		}
	}
	return ""
}

// opened are the rows under the open setting.
func (n Settings) opened(s Setting, set func(id, option string) func(), change func(func() error), width int) []row {
	rows := words(s.Why, screen.Quiet, 4, width)
	add := func(r row) {
		r.Indent = 4
		rows = append(rows, r)
	}
	for _, part := range s.Parts {
		if part.Title != "" {
			rows = append(rows, words(part.Title, screen.Quiet, 4, width)...)
		}
		for _, o := range part.Options {
			r := item(o.Name, "", set(s.ID, o.ID))
			r.Mark = o.Chosen
			add(r)
			for _, line := range words(part.About[o.ID], screen.Quiet, 8, width) {
				line.do = r.do // a click on the words chooses too
				rows = append(rows, line)
			}
		}
	}
	for _, i := range s.Items {
		if n.ShowItem != nil {
			note := "off"
			if i.On {
				note = "on"
			}
			r := item(i.Name, note, func() { change(func() error { return n.ShowItem(i.ID, !i.On) }) })
			r.Mark = i.On
			add(r)
		}
		if n.MoveItem != nil && i.On && i.Earlier {
			r := push("↑ "+i.Name, func() { change(func() error { return n.MoveItem(i.ID, true) }) })
			r.Indent = 6
			rows = append(rows, r)
		}
	}
	if s.PerProject && n.OnlyHere != nil {
		label := "Only in this project"
		if s.Here {
			label = "The same in all projects"
		}
		add(push(label, func() { change(func() error { return n.OnlyHere(s.ID, !s.Here) }) }))
	}
	if !s.Default && n.Reset != nil {
		add(push("Back to the default", func() { change(func() error { return n.Reset(s.ID) }) }))
	}
	return rows
}

// followLook takes over what the settings say about the window, now and later.
func (w *window) followLook() {
	look := w.needs.Settings.Look
	if look == nil {
		return
	}
	w.stream(func(ctx context.Context) {
		if looks := look(ctx); looks != nil {
			for l := range looks {
				w.post(func() {
					// The same look again says that another setting was changed, here or in
					// the Web window.
					if w.styled && reflect.DeepEqual(l, w.style) {
						w.loadEngines()
					}
					w.style, w.styled = l, true
					w.askItems()
				})
			}
		}
	})
}

// stream reads something to its end, away from the painting.
func (w *window) stream(read func(ctx context.Context)) {
	go func() {
		defer w.closeOnPanic()
		read(w.ctx)
	}()
}

func (w *window) confirmRemoval() {
	var p *page
	remove := func() {
		if w.removing || w.removed {
			return
		}
		w.removing = true
		w.load(p, "", func() (func(), error) {
			err := w.needs.Install.Uninstall()
			return func() {
				w.removing = false
				w.removed = err == nil
				if w.page != p && err != nil {
					w.notice = sentence(err)
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Remove Marshal?", back: w.openSettings, rows: func(width int) []row {
		if w.removed {
			return words("Marshal was removed.", screen.Fine, 0, width)
		}
		if w.removing {
			return words("Removing Marshal…", screen.Quiet, 0, width)
		}
		rows := words("This removes the program and deletes its local reports.\nYour project and conversations stay on this computer.", screen.Wrong, 0, width)
		return append(rows, push("Keep Marshal", w.openSettings), push("Yes, remove Marshal", remove))
	}})
}
