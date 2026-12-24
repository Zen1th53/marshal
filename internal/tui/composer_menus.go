package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// The menus over the chat's input line: "/" lists commands, "@" finds project
// files, and keys open the lists of models, thinking levels and modes. A list
// only offers. A click or Enter confirms a choice. The value shown is what
// the provider reports, never what was asked for.

type composerMenu int

const (
	menuNone composerMenu = iota
	menuCommands
	menuFiles
	menuModel
	menuLevel
	menuMode
	menuHelp
)

func (m composerMenu) picker() bool { return m == menuModel || m == menuLevel || m == menuMode }

// composerRow is one line of a menu.
type composerRow struct {
	text, detail, owner string
	insert              string      // what it puts into the input
	value               control.Ref // what it chooses
	forbidden           string      // why it cannot be chosen here
	act                 string      // the action of Actions it runs, by its ID
	current             bool
}

const (
	composerShown   = 8 // rows of a menu on the screen
	composerFiles   = 50
	composerDelay   = 60 * time.Millisecond // after the last key, before files are searched
	composerRest    = 2 * time.Second       // after a search that failed
	composerHistory = 500
	branchAge       = 5 * time.Second
)

// composerState belongs to one terminal. The keys and the painting use it from
// one goroutine, answers of the host come from others.
type composerState struct {
	mu sync.Mutex

	menu         composerMenu
	rows         []composerRow
	selected     int
	firstVisible int
	// The rows answer word, which stands in the draft from from to to.
	word     string
	from, to int
	moved    bool // the owner went to the selected command
	closed   int  // where the word begins whose menu Esc closed, plus one
	note     string
	search   uint64 // the newest file search; an older answer is dropped
	// One search runs at a time, and one that failed is followed by a rest:
	// each can take long when Git does not answer.
	searching   bool
	searchAfter time.Time
	pending     bool

	setting string // the choice that waits for the provider
	stopped control.Ref
	noStop  control.Ref // the turn of which was said that it cannot be stopped

	conversation string
	pictures     []composerPicture
	typed        []string // picture paths of the draft that were attached once

	said []string // earlier inputs, oldest first
	at   int      // which one is shown, plus one

	branch   string
	branchAt time.Time
	reading  bool
}

// composerPicture is a picture for the next message. The host keeps it.
type composerPicture struct {
	id   control.Ref // "" while it is handed over
	key  uint64
	name string
	size int
}

func (s *composerState) closeLocked() {
	s.firstVisible = 0
	s.menu, s.rows, s.selected, s.note, s.pending, s.moved = menuNone, nil, 0, "", false, false
	s.search++
}

// composerWord is the word at the caret that a menu can complete, without its
// "/" or "@", and where it stands.
func composerWord(text []rune, caret int) (menu composerMenu, word string, from, to int) {
	caret = min(max(caret, 0), len(text))
	end := caret
	for end < len(text) && !unicode.IsSpace(text[end]) {
		end++
	}
	if len(text) > 0 && text[0] == '/' {
		if caret == 0 || slices.ContainsFunc(text[1:end], func(r rune) bool { return unicode.IsSpace(r) || r == '/' }) {
			return menuNone, "", 0, 0
		}
		return menuCommands, string(text[1:caret]), 0, end
	}
	for i := 0; i < caret; i++ {
		if text[i] != '@' || i > 0 && !unicode.IsSpace(text[i-1]) {
			continue
		}
		name, next, open := composerFileName(text, i+1, caret)
		if next == caret {
			if open {
				end = caret
			}
			return menuFiles, name, i, end
		}
		i = next - 1
	}
	return menuNone, "", 0, 0
}

// composerFileName reads a name after "@" as the host does: quotes and
// backslashes work as in a shell. It ends at a space or at the caret.
func composerFileName(text []rune, i, caret int) (name string, next int, open bool) {
	var word strings.Builder
	var quote rune
	for ; i < caret; i++ {
		switch r := text[i]; {
		case quote == 0 && unicode.IsSpace(r):
			return word.String(), i, false
		case quote == 0 && (r == '\'' || r == '"'):
			quote = r
		case quote != 0 && r == quote:
			quote = 0
		case r == '\\' && quote != '\'' && i+1 < caret:
			i++
			word.WriteRune(text[i])
		default:
			word.WriteRune(r)
		}
	}
	return word.String(), i, quote != 0
}

// composerFileText is how a file is named in a message.
func composerFileText(path string) string {
	if !strings.ContainsFunc(path, func(r rune) bool { return unicode.IsSpace(r) || r == '\'' || r == '"' || r == '\\' }) {
		return "@" + path
	}
	return `@"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(path) + `"`
}

func (w *Workspace) composerDraft() (text string, caret int, focused bool) {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.view.Text(), w.chat.view.Cursor(), w.chat.view.Focused()
}

// composerSync brings the open menu in line with the draft and with what the
// provider has reported by now.
func (w *Workspace) composerSync(c composerChat) {
	text, caret, focused := w.composerDraft()
	w.chat.mu.Lock()
	pasted := w.chat.view.FoldEnd()
	w.chat.mu.Unlock()
	s := &w.chatLine
	var dropped []composerPicture
	defer func() { w.picturesLeft(dropped) }() // after the lock
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.id != s.conversation {
		dropped = s.pictures
		// What was open or attached belonged to the other conversation.
		if s.menu.picker() {
			s.closeLocked()
		}
		s.conversation, s.pictures, s.typed, s.setting, s.stopped, s.noStop = c.id, nil, nil, "", "", ""
	}
	if !focused {
		s.closeLocked()
		return
	}
	if s.menu.picker() || s.menu == menuHelp {
		s.keepLocked(w.composerPicks(c, s.menu))
		return
	}
	if search, word, ok := s.followLocked(text, caret, pasted, func(word string) []composerRow { return w.slashRows(c, word) }); ok &&
		!w.startBackground(w.workers.context(), func(ctx context.Context) { w.findComposerFiles(ctx, search, word) }) {
		s.closeLocked()
	}
}

// followLocked brings the menu of commands or files in line with the word at the
// caret. ok asks for a search of the project files that word names.
func (s *composerState) followLocked(text string, caret, pasted int, commands func(string) []composerRow) (search uint64, find string, ok bool) {
	draft := []rune(text)
	pasted = min(pasted, caret, len(draft)) // a folded paste has no word to complete
	menu, word, from, to := composerWord(draft[pasted:], caret-pasted)
	from, to = from+pasted, to+pasted
	if pasted > 0 && menu == menuCommands {
		menu = menuNone
	}
	if menu == menuNone {
		s.closed = 0
		if s.menu != menuNone {
			s.closeLocked()
		}
		return 0, "", false
	}
	if s.closed == from+1 {
		return 0, "", false
	}
	s.closed = 0
	same := s.menu == menu && s.word == word && s.from == from
	s.to = to
	if menu == menuCommands {
		if !same {
			s.closeLocked()
		}
		s.word, s.from, s.menu = word, from, menu
		s.keepLocked(commands(word))
		if len(s.rows) == 0 {
			s.closeLocked()
		}
		return 0, "", false
	}
	if same {
		return 0, "", false
	}
	if s.menu != menu {
		s.closeLocked()
	}
	s.menu, s.word, s.from, s.selected, s.pending, s.note = menu, word, from, 0, true, ""
	s.search++
	return s.search, word, true
}

// keepLocked replaces the rows and stays on the selected one.
func (s *composerState) keepLocked(rows []composerRow) {
	was := composerRow{}
	if s.selected < len(s.rows) {
		was = s.rows[s.selected]
	}
	s.rows = rows
	if i := slices.IndexFunc(rows, func(r composerRow) bool { return r.text == was.text && r.value == was.value }); i >= 0 && was != (composerRow{}) {
		s.selected = i
	} else {
		s.moved = false // another row is there now
	}
	s.selected = min(max(s.selected, 0), max(len(rows)-1, 0))
}

// findComposerFiles asks the host for project files. The list is the host's: it
// leaves out what agents may not read, and nothing is searched here instead.
func (w *Workspace) findComposerFiles(ctx context.Context, search uint64, word string) {
	w.searchFiles(ctx, &w.chatLine.mu, &w.chatLine, search, word)
}

// searchFiles answers search in s, which mu guards. A newer search ends the
// wait of an older one.
func (w *Workspace) searchFiles(ctx context.Context, mu *sync.Mutex, s *composerState, search uint64, word string) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(composerDelay):
		}
		mu.Lock()
		current, wait := s.search == search, s.searching || time.Now().Before(s.searchAfter)
		if current && !wait {
			s.searching = true
		}
		mu.Unlock()
		if !current {
			return
		}
		if !wait {
			break
		}
	}
	reply, err := w.composerDo(ctx, "", control.FindFiles{Query: word, Limit: composerFiles})
	mu.Lock()
	s.searching = false
	if err != nil {
		s.searchAfter = time.Now().Add(composerRest)
	}
	if s.search == search {
		s.filesLocked(reply, err)
	}
	mu.Unlock()
	w.requestRepaint()
}

// filesLocked shows what a search of the project files found.
func (s *composerState) filesLocked(reply control.SessionReply, err error) {
	s.pending, s.rows, s.selected = false, nil, 0
	switch {
	case err != nil:
		s.note = "The files could not be searched. You can go on typing the name."
	case reply.Files == nil || len(reply.Files.Files) == 0:
		s.note = "No project file matches."
	default:
		s.note = ""
		for _, file := range reply.Files.Files {
			s.rows = append(s.rows, composerRow{text: string(file), insert: composerFileText(string(file))})
		}
		if reply.Files.More {
			s.note = "There are more; type on to narrow the list."
		}
	}
}

// composerPicks are the rows of a list that a key opens.
func (w *Workspace) composerPicks(c composerChat, menu composerMenu) []composerRow {
	if menu == menuHelp {
		return w.composerHelp(c)
	}
	choices, _ := c.choices(menu)
	rows := make([]composerRow, 0, len(choices.Options))
	for _, o := range choices.Options {
		row := composerRow{text: cmp.Or(o.Name, string(o.ID)), detail: string(o.Meaning), value: o.ID, forbidden: o.Forbidden, current: o.ID == choices.Current}
		if row.current {
			row.owner = "in use"
			if choices.ChosenBy == control.ChosenByOwner {
				row.owner = "chosen by you"
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func (c composerChat) choices(menu composerMenu) (control.Choices, string) {
	var f control.SessionFacts
	if c.facts != nil {
		f = *c.facts
	}
	switch menu {
	case menuModel:
		return f.Model, "models"
	case menuLevel:
		return f.Level, "thinking levels"
	case menuMode:
		return f.Mode, "modes"
	}
	return control.Choices{}, ""
}

// openChoices opens a list, or moves to the next choice in it when it is open. A
// list with nothing to choose is one line in the chat instead.
func (w *Workspace) openChoices(c composerChat, menu composerMenu) {
	choices, what := c.choices(menu)
	if len(choices.Options) == 0 {
		w.chatNote(chat.Note, c.lacks(what, choices.Options))
		return
	}
	s := &w.chatLine
	s.mu.Lock()
	defer s.mu.Unlock()
	again := s.menu == menu
	if !again {
		s.closeLocked()
		s.menu, s.rows = menu, w.composerPicks(c, menu)
		s.selected = max(0, slices.IndexFunc(s.rows, func(r composerRow) bool { return r.current }))
	}
	if again || menu != menuModel {
		s.moveLocked(1, true)
	}
}

// moveLocked goes to the next row, round the end. allowed skips the rows that
// cannot be chosen, and stays when there is no other.
func (s *composerState) moveLocked(by int, allowed bool) {
	n := len(s.rows)
	for i := 1; i <= n; i++ {
		next := ((s.selected+by*i)%n + n) % n
		if !allowed || s.rows[next].forbidden == "" {
			s.selected = next
			return
		}
	}
}

// pick gives the owner's choice to the host. What is in use changes on the screen
// when the provider reports it.
func (w *Workspace) pick(ctx context.Context, c composerChat) {
	s := &w.chatLine
	s.mu.Lock()
	menu := s.menu
	if s.selected >= len(s.rows) {
		s.closeLocked()
		s.mu.Unlock()
		return
	}
	row, busy := s.rows[s.selected], s.setting
	if row.forbidden != "" {
		s.mu.Unlock()
		w.chatNote(chat.Note, w.composerSafe(row.text+" is not available here: "+row.forbidden))
		return
	}
	if busy != "" {
		s.mu.Unlock()
		w.chatNote(chat.Note, "Still setting "+busy+". Choose again when that is done.")
		return
	}
	s.closeLocked()
	if row.current {
		s.mu.Unlock()
		return
	}
	var op control.SessionOperation
	what := ""
	switch menu {
	case menuModel:
		op, what = control.ChooseModel{Model: row.value}, "the model"
	case menuLevel:
		op, what = control.ChooseLevel{Level: row.value}, "the thinking level"
	case menuMode:
		op, what = control.ChooseMode{Mode: row.value}, "the mode"
	}
	s.setting = what + " " + row.text
	s.mu.Unlock()
	w.startBackground(ctx, func(ctx context.Context) {
		reply, err := w.composerDo(ctx, c.id, op)
		s.mu.Lock()
		if s.conversation == c.id {
			s.setting = ""
		}
		s.mu.Unlock()
		role, text := chat.Note, ""
		switch {
		case composerRefused(err):
			role, text = chat.Error, capital(what)+" was not changed: "+composerRefusal(err)
		case err != nil:
			role, text = chat.Error, "It is not known whether "+what+" changed: "+composerRefusal(err)+" The line above the input shows what "+c.name()+" reports."
		case reply.Facts != nil:
			c.log.know(reply.Facts)
			c.facts = reply.Facts
			now, _ := c.choices(menu)
			if now.Current == row.value {
				text = capital(what) + " is now " + row.text + ", chosen by you for this conversation."
			} else {
				text = "You chose " + row.text + ", but " + c.name() + " reports " + cmp.Or(choiceLabel(now), "no value") + "."
			}
		}
		if now := w.composerChat(); now.id == c.id && text != "" {
			w.chatNote(role, w.composerSafe(text))
		}
		w.requestRepaint()
	})
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// choiceLabel is the present value as the provider names it.
func choiceLabel(c control.Choices) string {
	for _, o := range c.Options {
		if o.ID == c.Current && o.Name != "" {
			return o.Name
		}
	}
	return string(c.Current)
}

// composerKey takes the keys of the menus and of the provider's functions while
// the chat's input has the keyboard. False leaves the key to the input, and then
// nothing was done.
func (w *Workspace) composerKey(ctx context.Context, event KeyEvent) bool {
	if !w.nativeChatShown() || !w.nativeChatFocused() {
		return false
	}
	c := w.composerChat()
	w.composerSync(c)
	s := &w.chatLine
	s.mu.Lock()
	menu, rows, pending := s.menu, len(s.rows), s.pending
	s.mu.Unlock()
	if menu != menuNone {
		if taken, done := w.composerMenuKey(ctx, c, event, menu, rows, pending); done {
			w.requestRepaint()
			return taken
		}
	}
	if editorKey(event) {
		w.editChatMessage(ctx)
		return true
	}
	text, caret, _ := w.composerDraft()
	switch event.Type {
	case KeyAltM:
		w.openChoices(c, menuMode)
	case KeyAltP:
		w.openChoices(c, menuModel)
	case KeyShiftTab:
		w.openChoices(c, menuLevel)
	case KeyRune:
		if event.Rune != '?' || text != "" || event.Burst {
			return false
		}
		s.mu.Lock()
		s.closeLocked()
		s.menu, s.rows = menuHelp, w.composerHelp(c)
		s.mu.Unlock()
	case KeyEsc:
		return w.stopTurnKey(ctx, c)
	case KeyUp:
		return w.composerEarlier(text, 1)
	case KeyDown:
		return w.composerEarlier(text, -1)
	case KeyPaste:
		return w.pastePictures(ctx, c, event.Paste)
	case KeyBackspace:
		s.mu.Lock()
		defer s.mu.Unlock()
		if caret != 0 || len(s.pictures) == 0 {
			return false
		}
		s.pictures = s.pictures[:len(s.pictures)-1]
	case KeyEnter:
		return w.composerEnter(ctx, c, text)
	default:
		return false
	}
	w.requestRepaint()
	return true
}

// composerMenuKey is composerKey for an open menu. done false goes on as if none
// were open.
func (w *Workspace) composerMenuKey(ctx context.Context, c composerChat, event KeyEvent, menu composerMenu, rows int, pending bool) (taken, done bool) {
	s := &w.chatLine
	move := func(by int) (bool, bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if menu == menuHelp {
			s.selected = min(max(s.selected+by, 0), max(len(s.rows)-1, 0))
		} else if len(s.rows) > 0 {
			s.moveLocked(by, false)
			s.moved = true
		}
		return true, true
	}
	shut := func() {
		s.mu.Lock()
		if menu == menuCommands || menu == menuFiles {
			s.closed = s.from + 1
		}
		s.closeLocked()
		s.mu.Unlock()
	}
	if menu == menuCommands && event.Type == KeyEnter && w.takeSlashAction(ctx) {
		return true, true
	}
	switch event.Type {
	case KeyUp:
		return move(-1)
	case KeyDown:
		return move(1)
	case KeyPgUp:
		return move(-min(composerShown, max(rows-1, 1)))
	case KeyPgDn:
		return move(min(composerShown, max(rows-1, 1)))
	case KeyEsc:
		shut()
		return true, true
	}
	if menu == menuCommands || menu == menuFiles {
		switch event.Type {
		case KeyShiftTab:
			return move(-1)
		case KeyTab:
			s.mu.Lock()
			acts := s.selected < len(s.rows) && s.rows[s.selected].act != ""
			s.mu.Unlock()
			if acts {
				return move(1)
			}
			if rows > 0 && !pending {
				w.acceptRow(false)
			}
			return true, true
		case KeyEnter:
			s.mu.Lock()
			// Enter completes what was begun, or takes the command the owner went
			// to. One that only resembles the word is never put in its place: the
			// next Enter would run it.
			take := menu == menuFiles || s.moved || s.selected < len(s.rows) && s.rows[s.selected].act != ""
			if menu == menuCommands && !take && s.word != "" && s.selected < len(s.rows) {
				begun := strings.HasPrefix(strings.ToLower(s.rows[s.selected].insert), "/"+strings.ToLower(s.word))
				take = begun && !w.marshalOwns("/"+s.word)
			}
			s.mu.Unlock()
			if rows > 0 && !pending && take && w.acceptRow(true) {
				return true, true
			}
			s.mu.Lock()
			s.closeLocked()
			s.mu.Unlock()
		}
		return false, false
	}
	switch {
	case event.Type == KeyEnter && menu.picker():
		w.pick(ctx, c)
		return true, true
	case event.Type == KeyTab && menu.picker():
		return move(1)
	case event.Type == KeyMouse:
		return false, false
	case event.Type == KeyAltM && menu == menuMode, event.Type == KeyAltP && menu == menuModel, event.Type == KeyShiftTab && menu == menuLevel:
		return false, false // the key that opened it goes on to the next
	}
	shut()
	if menu == menuHelp && event.Type == KeyRune && event.Rune == '?' {
		return false, true // typed twice, it is a question mark
	}
	// Enter and Ctrl+C only close it. A letter is typed.
	return true, event.Type == KeyEnter || event.Type == KeyCtrlC || event.Type == KeyTab
}

// acceptRow puts the selected row into the draft. It reports false when the draft
// already says it; changed asks for that check.
func (w *Workspace) acceptRow(changed bool) bool {
	s := &w.chatLine
	s.mu.Lock()
	if s.selected >= len(s.rows) {
		s.mu.Unlock()
		return false // another search has begun
	}
	row, from, to := s.rows[s.selected], s.from, s.to
	s.mu.Unlock()
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return row.put(&w.chat.view, from, to, changed)
}

// put is acceptRow for the draft in v, where the row's word stands from from to to.
func (row composerRow) put(v *chat.View, from, to int, changed bool) bool {
	text := []rune(v.Text())
	if from > to || to > len(text) {
		return false
	}
	if changed && strings.EqualFold(string(text[from:to]), row.insert) {
		return false
	}
	insert, rest := []rune(row.insert), text[to:]
	if len(rest) == 0 || !unicode.IsSpace(rest[0]) {
		insert = append(insert, ' ')
	}
	v.Splice(from, to, string(insert))
	return true
}

// composerEnter sends what the plain input cannot: a command of the provider, or
// a message with pictures.
func (w *Workspace) composerEnter(ctx context.Context, c composerChat, text string) bool {
	line := strings.TrimSpace(text)
	if strings.HasPrefix(line, "/") && !strings.ContainsAny(line, "\r\n") {
		if op, listed, ok := w.providerCommand(c, line); ok {
			w.composerSaid(line)
			w.sendProviderCommand(ctx, c, line, op, listed)
			return true
		}
		return false
	}
	if w.attachTyped(ctx, c, line) {
		return true
	}
	s := &w.chatLine
	s.mu.Lock()
	pictures := slices.Clone(s.pictures)
	if len(pictures) == 0 {
		s.typed = nil
	}
	s.mu.Unlock()
	switch {
	case len(pictures) == 0:
		return false
	case line == "":
		w.chatNote(chat.Note, "Write a line to go with the picture, then press Enter.")
		return true
	case slices.ContainsFunc(pictures, func(p composerPicture) bool { return p.id == "" }):
		w.chatNote(chat.Note, "A picture is still being handed over. Press Enter again in a moment.")
		return true
	}
	s.mu.Lock()
	s.pictures, s.typed = nil, nil
	s.mu.Unlock()
	w.composerSaid(line)
	w.chat.mu.Lock()
	tr := w.chat.tr
	v := &w.chat.view
	v.Clear()
	v.ScrollEnd()
	v.Append(chat.Entry{Role: chat.You, At: time.Now(), Text: line})
	v.SetThinking(true)
	w.chat.mu.Unlock()
	w.confirmRequirementsFromChat(line, time.Now())
	w.startBackground(ctx, func(ctx context.Context) {
		err := w.sendWithComposerPictures(ctx, c.id, line, pictures)
		if err == nil {
			return
		}
		w.nativeChatSendFailed(tr)
		if !composerRefused(err) {
			// Back in the input, the next Enter would send it a second time.
			w.chatNote(chat.Error, w.composerSafe("It is not known whether your message with its pictures arrived: "+composerRefusal(err)+" Look at the conversation before you send it again."))
			return
		}
		w.giveBackDraft(line, pictures)
		w.chatNote(chat.Error, w.composerSafe("Not sent: "+composerRefusal(err)+" Your message and its pictures are back in the input."))
	})
	return true
}

// sendWithComposerPictures sends once: a lost answer is asked for again under the
// same ID.
func (w *Workspace) sendWithComposerPictures(ctx context.Context, conversation, text string, pictures []composerPicture) error {
	client := control.Client(w.executionClient)
	if w.executionHost != nil {
		client = w.executionHost
	}
	if client == nil || w.runtime == nil {
		return fmt.Errorf("%w: this window has no Marshal host", model.ErrUnavailable)
	}
	ids := make([]string, len(pictures))
	for i, p := range pictures {
		ids[i] = string(p.id)
	}
	id := chattransport.NewTurn("").ID
	bound := hostedTurn{text: text}
	if w.executionHost != nil {
		bound.dropTarget, bound.mergeTargets = w.chatTurnTargets(text)
	}
	w.chat.mu.Lock()
	if w.chat.sent == nil {
		w.chat.sent = map[string]hostedTurn{}
	}
	w.chat.sent[id] = bound
	w.nameSentLocked(id, text)
	w.chat.mu.Unlock()
	command := control.Command{RequestID: id, IdempotencyKey: id, ProjectID: w.runtime.ProjectIdentity(), TargetID: conversation,
		Operation: control.ChatSend{Session: conversation, TurnID: id, Text: text, Attachments: strings.Join(ids, ",")}}
	for lost := 1; ; lost++ {
		receipt, err := client.Submit(w.hostOwnerContext(ctx), command)
		switch {
		case err == nil && receipt.State == control.Failed:
			return errors.New("the agent did not take it")
		case err == nil:
			return nil
		case composerRefused(err):
			w.chat.mu.Lock()
			delete(w.chat.sent, id)
			w.chat.mu.Unlock()
			return err
		case lost == composerTries:
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(composerPause):
		}
	}
}

// stopTurnKey stops the turn that runs. Without one, or when the provider cannot
// stop, Esc leaves the input as it always does.
func (w *Workspace) stopTurnKey(ctx context.Context, c composerChat) bool {
	if c.facts == nil || c.facts.Turn == nil || c.facts.Turn.State != "running" || c.facts.Turn.ID == "" {
		return false
	}
	turn, can := c.facts.Turn.ID, c.can(canStop)
	s := &w.chatLine
	s.mu.Lock()
	again, said := s.stopped == turn, s.noStop == turn
	if can != nil && *can {
		s.stopped = turn
	} else {
		s.noStop = turn
	}
	s.mu.Unlock()
	switch {
	case again:
		return false // it is being stopped; now Esc leaves the input
	case can == nil || !*can:
		if !said && can == nil {
			w.chatNote(chat.Note, "Not known yet: "+c.name()+" has not said whether a turn can be stopped here.")
		} else if !said {
			w.chatNote(chat.Note, c.name()+" does not offer to stop a turn here.")
		}
		return false
	}
	w.startBackground(ctx, func(ctx context.Context) {
		_, err := w.composerDo(ctx, c.id, control.StopTurn{Turn: turn})
		if err == nil {
			w.chatNote(chat.Note, "This turn was stopped. Workers go on.")
			return
		}
		s.mu.Lock()
		if s.stopped == turn {
			s.stopped = ""
		}
		s.mu.Unlock()
		w.chatNote(chat.Error, w.composerSafe("Not stopped: "+composerRefusal(err)))
	})
	return true
}

// composerSaid keeps an input for the up key.
func (w *Workspace) composerSaid(text string) {
	w.chatLine.mu.Lock()
	defer w.chatLine.mu.Unlock()
	w.chatLine.saidLocked(text)
}

func (s *composerState) saidLocked(text string) {
	s.at = 0
	if strings.TrimSpace(text) == "" || len(s.said) > 0 && s.said[len(s.said)-1] == text {
		return
	}
	s.said = append(s.said, text)
	s.said = s.said[max(0, len(s.said)-composerHistory):]
}

// composerEarlier shows an earlier input, or a later one, while the input is empty
// or shows one already. Anything else is a draft, and the key scrolls.
func (w *Workspace) composerEarlier(text string, by int) bool {
	w.chatLine.mu.Lock()
	next, ok := w.chatLine.earlierLocked(text, by)
	w.chatLine.mu.Unlock()
	if !ok {
		return false
	}
	w.chat.mu.Lock()
	w.chat.view.SetDraft(next, len([]rune(next)))
	w.chat.mu.Unlock()
	w.requestRepaint()
	return true
}

// earlierLocked is the input that takes the place of text.
func (s *composerState) earlierLocked(text string, by int) (next string, ok bool) {
	n := len(s.said)
	shown := s.at > 0 && s.at <= n && s.said[n-s.at] == text
	if text != "" && !shown || n == 0 {
		return "", false
	}
	if text == "" {
		s.at = 0
	}
	at := min(s.at+by, n)
	if at < 0 {
		return "", false
	}
	s.at = at
	if at > 0 {
		next = s.said[n-at]
	}
	if menu, _, from, _ := composerWord([]rune(next), len([]rune(next))); menu != menuNone {
		s.closed = from + 1 // the arrows go on through the inputs
	}
	return next, true
}

// Pictures.

// picturePaths reads a paste as picture files, as a terminal types a dropped one.
// Anything else in the paste makes all of it text.
func picturePaths(paste string) []string {
	paste = strings.TrimSpace(paste)
	if paste == "" || len(paste) > 32<<10 {
		return nil
	}
	words, err := nativeArgs(strings.ReplaceAll(paste, "\n", " "))
	if err != nil {
		return nil
	}
	read := func(names []string) []string {
		var paths []string
		for _, name := range names {
			if u, err := url.Parse(name); err == nil && u.Scheme == "file" {
				name = u.Path
			}
			switch strings.ToLower(filepath.Ext(name)) {
			case ".png", ".jpg", ".jpeg", ".gif", ".webp":
			default:
				return nil
			}
			if info, err := os.Stat(name); !filepath.IsAbs(name) || err != nil || !info.Mode().IsRegular() {
				return nil
			}
			paths = append(paths, name)
		}
		return paths
	}
	if paths := read(words); len(paths) > 0 {
		return paths
	}
	return read([]string{paste}) // a path with spaces, as it is
}

// typedPictures are the picture files that a message names by their full path.
func typedPictures(line string) (paths []string) {
	for _, word := range strings.Fields(line) {
		word = strings.Trim(strings.TrimRight(word, ".,;:!?)"), `"'(`)
		if found := picturePaths(word); len(found) == 1 && !slices.Contains(paths, found[0]) {
			paths = append(paths, found[0])
		}
	}
	return paths
}

// attachTyped attaches the pictures a message names, before it is sent. The
// owner sees them and presses Enter again, or takes them away: a path can also
// be meant as text. Each is offered once.
func (w *Workspace) attachTyped(ctx context.Context, c composerChat, line string) bool {
	if can := c.can(canPictures); can == nil || !*can {
		return false
	}
	s := &w.chatLine
	s.mu.Lock()
	paths := slices.DeleteFunc(typedPictures(line), func(path string) bool { return slices.Contains(s.typed, path) })
	s.typed = append(s.typed, paths...)
	s.mu.Unlock()
	if len(paths) == 0 || !w.attachPictures(ctx, c, paths) {
		return false
	}
	w.chatNote(chat.Note, "The picture named in your message is attached to it. Enter sends both; Backspace at the start of the message removes it.")
	return true
}

// pastePictures attaches pasted picture files to the next message.
func (w *Workspace) pastePictures(ctx context.Context, c composerChat, paste string) bool {
	paths := picturePaths(paste)
	if len(paths) == 0 {
		return false
	}
	switch can := c.can(canPictures); {
	case can == nil:
		w.chatNote(chat.Note, "Not known yet: "+c.name()+" has not said whether it takes pictures. The path stays in your message as text.")
		return false
	case !*can:
		w.chatNote(chat.Note, c.name()+" does not take pictures here. The path stays in your message as text.")
		return false
	}
	return w.attachPictures(ctx, c, paths)
}

// attachPictures hands picture files over for the next message.
func (w *Workspace) attachPictures(ctx context.Context, c composerChat, paths []string) bool {
	s := &w.chatLine
	s.mu.Lock()
	room := max(0, app.MessagePictures-len(s.pictures))
	left := paths[min(room, len(paths)):]
	paths = paths[:len(paths)-len(left)]
	keys := make([]uint64, len(paths))
	for i, path := range paths {
		s.search++ // any number that was not used before
		keys[i] = s.search
		s.pictures = append(s.pictures, composerPicture{key: keys[i], name: filepath.Base(path)})
	}
	s.mu.Unlock()
	if len(left) > 0 {
		names := make([]string, len(left))
		for i, path := range left {
			names[i] = filepath.Base(path)
		}
		w.chatNote(chat.Note, w.composerSafe(fmt.Sprintf("A message takes at most %d pictures. Left out: %s.", app.MessagePictures, strings.Join(names, ", "))))
	}
	w.startBackground(ctx, func(ctx context.Context) {
		for i, path := range paths {
			w.handOverPicture(ctx, c.id, keys[i], path)
		}
	})
	w.requestRepaint()
	return true
}

// picturesLeft names the pictures that do not come along into the conversation
// that is open now.
func (w *Workspace) picturesLeft(pictures []composerPicture) {
	if len(pictures) == 0 {
		return
	}
	names := make([]string, len(pictures))
	for i, p := range pictures {
		names[i] = p.name
	}
	w.chatNote(chat.Note, w.composerSafe("Another conversation is open now. Not attached here: "+strings.Join(names, ", ")+". Paste again what you want to send."))
}

func (w *Workspace) handOverPicture(ctx context.Context, conversation string, key uint64, path string) {
	name := filepath.Base(path)
	data, err := readPicture(path)
	var id control.Ref
	if err == nil {
		var reply control.SessionReply
		reply, err = w.composerDo(ctx, conversation, control.PutAttachment{FileName: name, MediaType: http.DetectContentType(data), Data: data})
		if err == nil && reply.Attachment != nil {
			id = reply.Attachment.ID
		}
	}
	s := &w.chatLine
	s.mu.Lock()
	i := slices.IndexFunc(s.pictures, func(p composerPicture) bool { return p.key == key })
	switch {
	case i < 0: // removed, or another conversation is open
	case err != nil || id == "":
		s.pictures = slices.Delete(s.pictures, i, i+1)
	default:
		s.pictures[i].id, s.pictures[i].size = id, len(data)
	}
	s.mu.Unlock()
	if i >= 0 && err != nil {
		w.chatNote(chat.Error, w.composerSafe(name+" was not attached: "+composerRefusal(err)))
	}
	w.requestRepaint()
}

// readPicture reads no more than one byte over the limit.
func readPicture(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("the file cannot be read")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, control.MaxAttachmentBytes+1))
	switch {
	case err != nil:
		return nil, errors.New("the file cannot be read")
	case len(data) > control.MaxAttachmentBytes:
		return nil, app.ErrPictureSize
	}
	return data, nil
}

// Painting.

// composerHelp is what the keys do, and for each function of the provider its
// present value, "not known yet" or that it is not offered.
func (w *Workspace) composerHelp(c composerChat) []composerRow {
	f := control.SessionFacts{}
	if c.facts != nil {
		f = *c.facts
	}
	var rows []composerRow
	add := func(key, detail string) { rows = append(rows, composerRow{text: key, detail: detail}) }
	const unknown = "not known yet"
	no := c.name() + " does not offer it here"
	list := func(choices control.Choices) string {
		switch {
		case choices.Options == nil:
			return unknown
		case len(choices.Options) == 0:
			return no
		}
		return fmt.Sprintf("%s (%d to choose from)", cmp.Or(choiceLabel(choices), "?"), len(choices.Options))
	}
	yes := func(of func(control.Abilities) *bool, offered string) string {
		switch can := c.can(of); {
		case can == nil:
			return unknown
		case *can:
			return offered
		}
		return no
	}
	commands := unknown
	if f.Commands != nil {
		commands = fmt.Sprintf("%d of %s", len(f.Commands), c.name())
		if len(f.Commands) == 0 {
			commands = no
		}
	}
	add("Ctrl+K Actions", "what you can do now, one click each")
	add("@ files", "finds a project file and adds it to your message")
	add("Alt+P model", list(f.Model))
	add("Shift+Tab thinking level", list(f.Level))
	add("Alt+M mode", list(f.Mode))
	add("Esc", "stops the turn that runs: "+yes(canStop, "offered")+"; otherwise leaves the input")
	add("paste a picture file", yes(canPictures, "attaches it to your message"))
	add("Up, Down", "your earlier inputs, while the input is empty")
	add("Ctrl+G", "opens your message in your editor and brings it back")
	add("Ctrl+Y", "copies the last reply")
	agent := no
	if c.provider == "opencode" {
		agent = "its agents are its modes: Alt+M"
	}
	add("/ and a word", "finds a command by its name; from the provider: "+commands)
	add("choose an agent", agent)
	add("add to the running turn", yes(func(a control.Abilities) *bool { return a.Steer }, "offered"))
	add("questions with choices", yes(func(a control.Abilities) *bool { return a.Question }, "offered"))
	add("shorten the conversation", yes(func(a control.Abilities) *bool { return a.Compact }, "offered"))
	add("copy the conversation", yes(func(a control.Abilities) *bool { return a.Copy }, "offered"))
	add("context", cmp.Or(contextUsed(f.Context), unknown))
	add("account and plan", cmp.Or(strings.TrimSpace(f.Account+" "+f.Plan), unknown))
	steps := unknown
	if f.Todo != nil {
		steps = fmt.Sprintf("%d steps", len(f.Todo))
	}
	add("to-do list", steps)
	servers := unknown
	if f.ToolServers != nil {
		connected := 0
		for _, server := range f.ToolServers {
			if server.Connected != nil && *server.Connected {
				connected++
			}
		}
		servers = fmt.Sprintf("%d, %d connected", len(f.ToolServers), connected)
	}
	add("tool servers", servers)
	for i, line := range wrapWords(neverReported(c), composerHelpDetail) {
		if line == "" {
			break
		}
		key := ""
		if i == 0 {
			key = "what it leaves out"
		}
		add(key, line)
	}
	return rows
}

// composerHelpDetail is the width a long explanation in the list is broken to.
const composerHelpDetail = 56

// neverReported says what the provider of this conversation does not tell
// Marshal, once its facts have arrived.
func neverReported(c composerChat) string {
	if c.facts == nil {
		return ""
	}
	known := chattransport.Facts{Account: c.facts.Account, Plan: c.facts.Plan}
	if c.facts.ToolServers != nil {
		known.Servers = []chattransport.ToolServer{}
	}
	if c.facts.Todo != nil {
		known.Steps = []chattransport.Step{}
	}
	switch c.provider {
	case "agy":
		return acp.AgyNotReported(known)
	case "opencode":
		return acp.OpenCodeNotReported(known)
	}
	return ""
}

// conversationActivity is what goes on beside the answer: the to-do list, the
// sub-agents and the background commands that the provider reports. It is empty
// when there is nothing to say.
func conversationActivity(f *control.SessionFacts, sep string) string {
	if f == nil {
		return ""
	}
	running := f.Turn != nil && f.Turn.State == "running"
	var parts []string
	done, now := 0, -1
	for i, step := range f.Todo {
		switch {
		case step.State == "done":
			done++
		case now < 0 || step.State == "running" && f.Todo[now].State != "running":
			now = i
		}
	}
	if now >= 0 {
		parts = append(parts, fmt.Sprintf("%d of %d", done, len(f.Todo)), string(f.Todo[now].Step))
	} else if done > 0 && running {
		parts = append(parts, fmt.Sprintf("%d of %d done", done, len(f.Todo)))
	}
	count := map[string]int{}
	for _, h := range f.Helpers {
		if h.State == "running" {
			count[h.Kind]++
		}
	}
	add := func(kind, name, after string) {
		if n := count[kind]; n == 1 {
			parts = append(parts, "1 "+name+after)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %ss%s", n, name, after))
		}
	}
	add("agent", "sub-agent", "")
	add("", "helper", " running") // the provider does not say which kind
	after := " still running"
	if running {
		after = " running"
	}
	add("background", "background command", after)
	return strings.Join(parts, sep)
}

// contextUsed is how full the conversation is, "" when that is not known.
func contextUsed(c *control.ContextReading) string {
	if c == nil || c.Used == nil || c.Size == nil || *c.Size <= 0 {
		return ""
	}
	return fmt.Sprintf("%d%%", vm.ContextPercent(*c.Used, *c.Size))
}

// composerFacts is the line about the provider and the place it works in.
func (w *Workspace) composerFacts(c composerChat, view console.ThreadView) string {
	f := control.SessionFacts{}
	if c.facts != nil {
		f = *c.facts
	}
	parts := []console.FactsPart{{Text: c.name(), Drop: 0}, {Text: f.CLIVersion, Drop: 7}, {Text: f.Connection, Drop: 5}}
	if c.id != "" {
		parts = append(parts, console.FactsPart{Text: choiceLabel(f.Model), Drop: 2}, console.FactsPart{Text: choiceLabel(f.Level), Drop: 4}, console.FactsPart{Text: choiceLabel(f.Mode), Drop: 3})
	}
	parts = append(parts, console.FactsPart{Text: ProjectLabel(UIState{}, w.providerRoot(), 32), Drop: 8}, console.FactsPart{Text: w.composerBranch(), Drop: 6})
	if c.id != "" {
		account := strings.TrimSpace(f.Plan + " " + f.Account)
		if f.SignedIn != nil && !*f.SignedIn {
			account = "not signed in"
		}
		parts = append(parts, console.FactsPart{Text: account, Drop: 9}, console.FactsPart{Text: "context " + cmp.Or(contextUsed(f.Context), "?"), Drop: 1})
	}
	return view.FactsLine(parts)
}

// composerBranch is the project's branch, read again now and then while the line
// is painted. It is empty until it is known.
func (w *Workspace) composerBranch() string {
	s := &w.chatLine
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reading || time.Since(s.branchAt) < branchAge {
		return s.branch
	}
	s.reading = w.startBackground(w.workers.context(), func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, branchAge)
		defer cancel()
		out, err := scanGitOutput(ctx, w.providerRoot(), "symbolic-ref", "--short", "-q", "HEAD")
		branch := strings.TrimSpace(string(out))
		if err != nil {
			branch = ""
		}
		s.mu.Lock()
		changed := s.branch != branch
		s.branch, s.branchAt, s.reading = branch, time.Now(), false
		s.mu.Unlock()
		if changed {
			w.requestRepaint()
		}
	})
	return s.branch
}

// composerRows are the lines over the chat's input: the facts line, what is being
// set, the pictures of the next message and the open menu. There are at most
// room of them.
func (w *Workspace) composerRows(v boardVisual, cols, room int) []string {
	if cols < 20 || room < 1 || !w.nativeChatShown() {
		return nil
	}
	c := w.composerChat()
	w.composerSync(c)
	view := console.ThreadView{Cols: cols - 1, ASCII: !v.unicode()}
	inConsole, facts := w.mountedConsole() != nil && w.mountedConsole().focus != nil, ""
	if !inConsole {
		facts = w.composerFacts(c, view)
	}
	hint, note := w.composerHint(), w.noteLine()
	owner := inConsole && w.mountedConsole().actor == "owner"
	sep := v.uniOr(" · ", " - ")

	s := &w.chatLine
	s.mu.Lock()
	defer s.mu.Unlock()
	row := func(tone, text string) string {
		return v.fg(tone, PadCell(" "+Truncate(w.composerSafe(text), cols-1), cols))
	}
	var above, menu []string
	if !inConsole {
		// The Console says the same on its status line.
		above = append(above, row("dim", facts))
	} else if c.id != "" && c.facts != nil && c.facts.SignedIn != nil && !*c.facts.SignedIn {
		above = append(above, row("dim", c.name()+" is not signed in"))
	}
	if doing := conversationActivity(c.facts, sep); doing != "" {
		above = append(above, row("dim", doing))
	}
	if s.setting != "" {
		above = append(above, row("accent", "Setting "+s.setting+v.uniOr("…", "...")))
	}
	if len(s.pictures) > 0 {
		names := make([]string, len(s.pictures))
		for i, p := range s.pictures {
			names[i] = p.name + " (handing over)"
			if p.id != "" {
				names[i] = fmt.Sprintf("%s (%d KB)", p.name, (p.size+1023)/1024)
			}
		}
		above = append(above, row("accent", "Pictures: "+strings.Join(names, ", ")+sep+"Backspace at the start removes the last"))
	}
	if note != "" {
		above = append(above, row("accent", note))
	}
	var choices []boardHit
	if owner && c.id != "" && note == "" {
		text, hits := c.choiceLine(w, len(above), cols, sep)
		above, choices = append(above, row("dim", text)), hits
	}
	if hint != "" && s.menu == menuNone {
		above = append(above, row("dim", hint))
	}
	if s.menu != menuNone {
		setHint, fileHint, commandHint := "Enter sets it", "Tab takes one", "Tab takes one"
		if inConsole {
			setHint, fileHint, commandHint = "Click or Enter to set", "Click or Tab to insert", "Click to run"+sep+"Tab to insert"
		}
		title := map[composerMenu]string{
			menuCommands: "Commands" + sep + commandHint + sep + "Esc closes",
			menuFiles:    "Project files" + sep + fileHint + sep + "Esc closes",
			menuModel:    "Model for this conversation" + sep + setHint + sep + "Esc changes nothing",
			menuLevel:    "Thinking level for this conversation" + sep + setHint + sep + "Esc changes nothing",
			menuMode:     "Mode for this conversation" + sep + setHint + sep + "Esc changes nothing",
			menuHelp:     "This input and " + c.name() + sep + "Esc closes",
		}[s.menu]
		if s.menu == menuCommands && len(s.rows) > 0 && s.rows[0].act != "" {
			title = "Actions" + sep + "click one or press Enter" + sep + "Esc closes"
		}
		note := s.note
		if s.pending && len(s.rows) == 0 {
			note = "Searching" + v.uniOr("…", "...")
		}
		fixed := 1 // the title
		if note != "" {
			fixed++
		}
		if len(above)+fixed+1 > room {
			above, choices = nil, nil // the menu needs the place
		}
		show := min(len(s.rows), composerShown, room-len(above)-fixed)
		if show < 0 {
			return above[:min(len(above), room)]
		}
		// Keep visible rows fixed while the pointer moves across them.
		first := min(max(0, s.firstVisible), len(s.rows)-show)
		if s.selected < first || s.selected >= first+show {
			first = min(max(0, s.selected-show/2), len(s.rows)-show)
		}
		s.firstVisible = first
		if show < len(s.rows) {
			title += fmt.Sprintf("%s%d of %d", sep, s.selected+1, len(s.rows))
		}
		menu = append(menu, row("accent", title))
		width := 0
		for _, r := range s.rows[first : first+show] {
			width = max(width, VisibleLen(cleanBoard(r.text)))
		}
		width = min(width, max(12, cols*2/5))
		for i, r := range s.rows[first : first+show] {
			if s.menu != menuHelp {
				v.hit(boardHit{kind: hitComposerRow, row: len(above) + len(menu), x0: 0, x1: cols, id: r.text, index: first + i, action: rune(s.menu)})
			}
			mark, tone := "  ", "fg"
			if r.forbidden != "" {
				tone, r.detail = "dim", "not available: "+r.forbidden
			}
			if i+first == s.selected && s.menu != menuHelp {
				mark, tone = v.uniOr("› ", "> "), "accent"
			}
			name := w.composerSafe(r.text)
			if s.menu == menuFiles {
				menu = append(menu, row(tone, mark+name))
				continue
			}
			detail := r.detail
			if r.owner != "" {
				detail = strings.TrimSuffix(r.owner+sep+detail, sep)
			}
			menu = append(menu, row(tone, mark+PadCell(name, width)+"  "+detail))
		}
		if note != "" {
			menu = append(menu, row("dim", note))
		}
	}
	for _, h := range choices {
		if h.row < room {
			v.hit(h)
		}
	}
	return slices.Concat(above, menu)[:min(len(above)+len(menu), room)]
}

// choiceLine names the model, the thinking level and the mode of the conversation
// over the message box. A click on one opens its list, and a second one there
// chooses. row is the line's own row.
func (c composerChat) choiceLine(w *Workspace, row, cols int, sep string) (string, []boardHit) {
	text := ""
	var hits []boardHit
	for _, choice := range []struct {
		menu composerMenu
		name string
	}{{menuModel, "Model"}, {menuLevel, "Thinking"}, {menuMode, "Mode"}} {
		now, _ := c.choices(choice.menu)
		if text != "" {
			text += sep
		}
		x := 1 + VisibleLen(text)
		text += choice.name + ": " + w.composerSafe(cmp.Or(choiceLabel(now), "not known yet"))
		hits = append(hits, boardHit{kind: hitKey, row: row, x0: min(x, cols), x1: min(1+VisibleLen(text), cols), id: "chat:" + choice.name, free: true, to: func(context.Context, KeyEvent) {
			s := &w.chatLine
			s.mu.Lock()
			open := s.menu == choice.menu
			if open {
				s.closeLocked()
			}
			s.mu.Unlock()
			if !open {
				w.focusNativeChat(true) // a list closes when the box has no focus
				w.openChoices(w.composerChat(), choice.menu)
			}
		}})
	}
	return text, hits
}

// composerHint is what can follow a command of Marshal that was just typed.
func (w *Workspace) composerHint() string {
	text, caret, focused := w.composerDraft()
	if !focused || w.completer == nil || !strings.HasPrefix(text, "/") || !strings.HasSuffix(text, " ") || caret != len([]rune(text)) {
		return ""
	}
	words := strings.Join(strings.Fields(text), " ")
	next := w.completer.ctx.Subcommands[words]
	if len(next) == 0 {
		return ""
	}
	return words + ": " + strings.Join(next, ", ")
}
