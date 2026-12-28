package terminal

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What can be done with a conversation in the list, and the last one, which an
// empty new conversation offers.

const (
	aboutConversation = "about." // its place in the list
	goOnWithLast      = "last.0"
)

// aboutButton stands at the end of a row of the list.
func (w *window) aboutButton(i int, c Conversation) screen.Button {
	n := w.needs
	if c.ReadOnly || c.ID == "" || n.RenameConversation == nil && n.DeleteConversation == nil && n.PinConversation == nil && n.CopyConversation == nil {
		return screen.Button{}
	}
	return screen.Button{ID: numbered(aboutConversation, i), Label: "Change"}
}

func (w *window) openAbout(c Conversation) {
	n := w.needs
	name, sure := &editor.Text{}, false
	name.Set(oneLine(c.Title))
	var p *page
	do := func(failed, done string, act func(context.Context) error, then func()) {
		if p.waiting {
			return
		}
		w.load(p, failed, func() (func(), error) {
			err := act(w.ctx)
			return func() {
				if err != nil {
					return
				}
				w.notice = done
				then()
				if w.page == p {
					w.openConversations()
				}
			}, err
		})
	}
	rename := func() {
		title := oneLine(name.String())
		if title == "" {
			w.notice = "Write a name first."
			return
		}
		do("It could not be renamed.", "It has its new name.", func(ctx context.Context) error { return n.RenameConversation(ctx, c.ID, title) }, w.askLast)
	}
	remove := func() {
		if w.noteOf(c.ID) != "" || c.ID == w.main.conversation && w.main.turn != nil {
			w.notice = "A reply is still coming there. Stop it first."
			return
		}
		do("It could not be deleted.", "It is deleted.", func(ctx context.Context) error { return n.DeleteConversation(ctx, c.ID) }, func() {
			if c.ID == w.main.conversation {
				if done := w.notice; w.leaveBox() {
					w.notice = done + " " + isAside
				}
				w.show("", nil)
				w.beginNew()
			}
			w.askLast()
			w.askCuts()
		})
	}
	s := &sheet{title: "Conversation", wide: true, back: w.openConversations, rows: func(width int) []row {
		if sure {
			return append(words("The whole conversation goes, and cannot be brought back. Files stay as they are.", screen.Normal, 0, width),
				push("Keep it", func() { sure = false; w.moved = w.now() }), push("Yes, delete it", remove))
		}
		var rows []row
		if n.RenameConversation != nil {
			rows = append(rows, push("Save the name", rename), gap())
		} else {
			rows = append(words(c.Title, screen.Normal, 0, width), gap())
		}
		if n.PinConversation != nil {
			label := "Keep it at the top"
			if c.Pinned {
				label = "Do not keep it at the top"
			}
			rows = append(rows, push(label, func() {
				do("This could not be changed.", "", func(ctx context.Context) error { return n.PinConversation(ctx, c.ID, !c.Pinned) }, func() {})
			}))
		}
		if n.CopyConversation != nil {
			rows = append(rows, push("Go on in a copy", func() { w.goOnInCopy(c.ID) }))
		}
		if n.DeleteConversation != nil {
			rows = append(rows, push("Delete it", func() { sure = true; w.moved = w.now() }))
		}
		return rows
	}}
	if n.RenameConversation != nil {
		s.field, s.label, s.enter = name, "Its name", rename
	}
	p = w.openSheet(s)
}

// pinnedFirst keeps the order but for those that the user keeps at the top.
func pinnedFirst(all []Conversation) []Conversation {
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b Conversation) int {
		switch {
		case a.Pinned == b.Pinned:
			return 0
		case a.Pinned:
			return -1
		}
		return 1
	})
	return all
}

// askLast asks which conversation was the last one.
func (w *window) askLast() {
	w.later(func() func() {
		all, _ := w.needs.Conversations(w.ctx, "")
		return func() {
			last := Conversation{}
			for _, c := range all {
				if c.ID != "" && strings.TrimSpace(c.Title) != "" && c.At.After(last.At) {
					last = c
				}
			}
			if last.ID != w.last.ID && w.main.conversation == "" && len(w.main.entries) == 0 {
				w.moved = w.now()
			}
			w.last = last
		}
	})
}

// awaitLast asks again every now and then for a while after the start, since the conversations
// of an earlier Marshal are read only then. Later changes are heard by followChanges.
func (w *window) awaitLast(each, long time.Duration) {
	w.stream(func(ctx context.Context) {
		every := time.NewTicker(each)
		defer every.Stop()
		end := time.After(long)
		for {
			select {
			case <-ctx.Done():
				return
			case <-end:
				return
			case <-every.C:
			}
			w.post(w.lookForLast)
		}
	})
}

// lookForLast asks for the last conversation while none is known and the page is empty.
func (w *window) lookForLast() {
	if w.last.ID == "" && w.main.conversation == "" && len(w.main.entries) == 0 {
		w.askLast()
	}
}

// lastButton leads from an empty new conversation back to the last one.
func (w *window) lastButton() (screen.Button, bool) {
	if w.last.ID == "" || w.main.conversation != "" || len(w.main.entries) > 0 {
		return screen.Button{}, false
	}
	name := []rune(oneLine(w.last.Title))
	if len(name) > 40 {
		name = append(name[:39:39], '…')
	}
	return screen.Button{ID: goOnWithLast, Label: "Go on with: " + string(name)}, true
}
