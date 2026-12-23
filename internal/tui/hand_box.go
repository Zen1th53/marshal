package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// The message box of an own conversation has the menus of the Marshal's chat:
// commands after "/", project files after "@", and earlier messages on the arrows.
// s.mu guards s.box, whose own lock is not used here.

// handCommands are what order does itself, before the provider's commands.
var handCommands = []composerRow{
	{text: "/model", detail: "Show or change the model of this conversation"},
	{text: "/effort", detail: "Show or change its thinking level"},
	{text: "/mode", detail: "Show or change its mode"},
	{text: "/help", detail: "What works in this conversation"},
	{text: "/end", detail: "Close this conversation; it stays in /sessions"},
}

// boxCommandsLocked are the commands that resemble word, in the order in which
// order looks a name up: this conversation's, the provider's, Marshal's.
func (s *handSession) boxCommandsLocked(word string) []composerRow {
	rows := slices.Clone(handCommands)
	if s.facts != nil {
		for _, c := range s.facts.Commands {
			rows = append(rows, composerRow{text: "/" + string(c.Name), detail: string(c.Description), owner: s.name})
		}
	}
	s.w.mu.RLock()
	names := slices.Clone(s.w.commandNames)
	s.w.mu.RUnlock()
	meanings := marshalMeanings()
	for _, name := range names {
		rows = append(rows, composerRow{text: name, detail: meanings[name], owner: "Marshal"})
	}
	word = strings.ToLower(word)
	rank := func(r composerRow) int { return matchRank(strings.ToLower(r.text[1:]), word) }
	seen := map[string]bool{}
	rows = slices.DeleteFunc(rows, func(r composerRow) bool {
		again := seen[r.text]
		seen[r.text] = true
		return again || rank(r) < 0
	})
	slices.SortStableFunc(rows, func(a, b composerRow) int { return cmp.Compare(rank(a), rank(b)) })
	for i := range rows {
		rows[i].insert = rows[i].text
	}
	return rows
}

// followBoxLocked brings the menu in line with the draft.
func (s *handSession) followBoxLocked() {
	search, word, ok := s.box.followLocked(s.view.Text(), s.view.Cursor(), s.view.FoldEnd(), s.boxCommandsLocked)
	if ok && !s.w.startBackground(s.w.workers.context(), func(ctx context.Context) { s.findFiles(ctx, search, word) }) {
		s.box.closeLocked()
	}
}

func (s *handSession) findFiles(ctx context.Context, search uint64, word string) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(composerDelay):
	}
	current := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.box.search == search
	}
	if !current() {
		return
	}
	reply, err := s.w.composerDo(ctx, "", control.FindFiles{Query: word, Limit: composerFiles})
	s.mu.Lock()
	if s.box.search == search {
		s.box.filesLocked(reply, err)
	}
	s.mu.Unlock()
	s.w.requestRepaint()
}

// boxKeyLocked takes the keys of the open menu and the arrows that bring back an
// earlier message. False leaves the key to the box.
func (s *handSession) boxKeyLocked(event KeyEvent) bool {
	s.followBoxLocked()
	b := &s.box
	if b.menu == menuNone {
		by := map[KeyType]int{KeyUp: 1, KeyDown: -1}[event.Type]
		if by == 0 {
			return false
		}
		next, ok := b.earlierLocked(s.view.Text(), by)
		if ok {
			s.view.SetDraft(next, len([]rune(next)))
		}
		return ok
	}
	switch event.Type {
	case KeyUp, KeyDown:
		if len(b.rows) > 0 {
			b.moveLocked(map[KeyType]int{KeyUp: -1, KeyDown: 1}[event.Type], false)
			b.moved = true
		}
		return true
	case KeyEsc:
		b.closed = b.from + 1
		b.closeLocked()
		return true
	case KeyTab, KeyEnter:
		enter := event.Type == KeyEnter
		if b.selected < len(b.rows) && !b.pending && (!enter || b.enterTakesLocked()) &&
			b.rows[b.selected].put(&s.view, b.from, b.to, enter) {
			return true
		}
		if enter {
			b.closeLocked()
		}
		return !enter
	}
	return false
}

// enterTakesLocked: Enter completes what was begun or takes the row the owner went
// to. A command that was typed whole is run, and one that only resembles the word
// is never put in its place.
func (s *composerState) enterTakesLocked() bool {
	if s.menu == menuFiles || s.moved {
		return true
	}
	typed := "/" + s.word
	return s.word != "" && strings.HasPrefix(strings.ToLower(s.rows[s.selected].insert), strings.ToLower(typed)) &&
		!slices.ContainsFunc(s.rows, func(r composerRow) bool { return strings.EqualFold(r.insert, typed) })
}

// boxMenuLocked draws the open menu in at most room rows.
func (s *handSession) boxMenuLocked(cols, room int, st chat.Style, shown func(string) string) []string {
	s.followBoxLocked()
	b := &s.box
	if b.menu == menuNone || cols < 20 || room < 2 {
		return nil
	}
	sep, mark, more := " · ", "› ", "…"
	if !st.Unicode {
		sep, mark, more = " - ", "> ", "..."
	}
	title, note := "Commands", b.note
	if b.menu == menuFiles {
		title = "Project files"
	}
	title += sep + "Tab takes one" + sep + "Esc closes"
	if b.pending && len(b.rows) == 0 {
		note = "Searching" + more
	}
	if note != "" {
		room--
	}
	show := min(len(b.rows), composerShown, room-1)
	if show < len(b.rows) {
		title += fmt.Sprintf("%s%d of %d", sep, b.selected+1, len(b.rows))
	}
	line := func(tone func(string) string, text string) string {
		return tone(" " + Truncate(shown(text), cols-1))
	}
	out := []string{line(st.Accent, title)}
	first := min(max(0, b.selected-show/2), len(b.rows)-show)
	for i, r := range b.rows[first : first+show] {
		at, tone := "  ", st.Dim
		if first+i == b.selected {
			at, tone = mark, st.Accent
		}
		text := at + r.text
		if r.owner != "" || r.detail != "" {
			text = at + PadCell(r.text, 18) + "  " + strings.TrimSuffix(strings.TrimPrefix(r.owner+sep+r.detail, sep), sep)
		}
		out = append(out, line(tone, text))
	}
	if note != "" {
		out = append(out, line(st.Dim, note))
	}
	return out
}
