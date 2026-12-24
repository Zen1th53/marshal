package terminal

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/files"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What a click on a numbered thing means; the number is its place in its list.
const (
	openConversation = "conversation."
	chooseModel      = "model." // engine.model
	chooseEffort     = "effort."
	pickFile         = "file."
	removeFile       = "attached."
	answer           = "answer." // card.choice
	pressButton      = "press."  // the entry of a failure
)

func numbered(what string, i int) string { return what + strconv.Itoa(i) }

type pageKind int

const (
	menuPage pageKind = iota
	conversationsPage
	enginesPage
	filesPage
)

// page is the list that is open over the conversation.
type page struct {
	kind     pageKind
	find     editor.Text
	selected int
	shown    []screen.Row // as last painted
	waiting  bool
	failed   string
	cancel   context.CancelFunc // of the search under way

	conversations []Conversation
	folder        string
	items         []files.Item
}

func (w *window) toggleMenu() {
	if w.page != nil {
		w.page = nil
		return
	}
	w.openMenu()
}

func (w *window) openMenu() {
	w.page, w.moved = &page{kind: menuPage}, w.now()
	w.refresh()
}

func (w *window) openConversations() {
	w.page, w.moved = &page{kind: conversationsPage}, w.now()
	w.search()
}

// search lists the conversations that fit Find; the newest search counts.
func (w *window) search() {
	p := w.page
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithCancel(w.ctx)
	p.cancel, p.waiting, p.failed = cancel, true, ""
	find := strings.TrimSpace(p.find.String())
	w.later(func() func() {
		list, err := w.needs.Conversations(ctx, find)
		return func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			if !slices.Equal(list, p.conversations) {
				w.moved = w.now()
			}
			p.waiting, p.conversations, p.selected = false, list, 0
			if err != nil {
				p.failed = "The conversations could not be listed."
			}
		}
	})
}

func (w *window) openEngines() {
	w.page, w.moved = &page{kind: enginesPage}, w.now()
	w.loadEngines()
}

// loadEngines asks for the engines, also at the start: the last line names the
// present one.
func (w *window) loadEngines() {
	p := w.page
	if p != nil {
		p.waiting = true
	}
	if w.listing++; w.listing == 1 {
		w.listingFrom = w.now()
	}
	w.later(func() func() {
		engines, choice, err := w.needs.Engines(w.ctx)
		return func() {
			if w.listing--; w.listing == 0 { // what a reply still waits for says so again
				w.progressed("")
			}
			if p != nil {
				p.waiting = false
				if len(w.engines) == 0 { // else the rows were there already
					w.moved = w.now()
				}
			}
			if err == nil {
				w.engines = engines
				if w.picks == 0 { // else the user's own choice counts
					w.choice = choice
				}
			} else if p != nil {
				p.failed = "The engines could not be listed."
			}
		}
	})
}

func (w *window) openFiles(folder string) {
	p := &page{kind: filesPage, folder: folder, waiting: true}
	w.page, w.moved = p, w.now()
	w.later(func() func() {
		items, err := files.List(folder)
		return func() {
			p.waiting, p.items, w.moved = false, items, w.now()
			if err != nil {
				p.failed = "This folder cannot be read."
			}
		}
	})
}

func (w *window) newConversation() {
	w.change("The new conversation could not be started.", func() (func(), error) {
		var err error
		if w.needs.NewConversation != nil {
			err = w.needs.NewConversation(w.ctx)
		}
		return func() { w.show("", nil) }, err
	})
}

// change runs something that decides where the next message goes; until it is
// done nothing is sent.
func (w *window) change(failed string, work func() (func(), error)) {
	if w.busy {
		return
	}
	w.busy = true
	w.later(func() func() {
		done, err := work()
		return func() {
			w.busy = false
			if err != nil {
				w.notice = failed
				return
			}
			done()
		}
	})
}

// show puts an earlier conversation on the screen, or a new one, whose id is "".
func (w *window) show(conversation string, past []Past) {
	w.conversation = conversation
	w.entries, w.buttons, w.trouble = nil, nil, false
	w.screen.Follow()
	for _, m := range past {
		at := w.clock(m.At)
		if m.FromUser {
			e := screen.Entry{Kind: screen.You, At: at, Text: m.Text}
			for _, f := range m.Files {
				e.Files = append(e.Files, f.Name)
			}
			w.add(e)
			continue
		}
		say := func(kind screen.EntryKind, text string, state screen.StepState) {
			if text != "" {
				w.add(screen.Entry{Kind: kind, At: at, Text: text, State: state})
				at = "" // only the first piece carries the time
			}
		}
		for _, a := range m.Activities {
			say(screen.Step, a.Title, stepState(a.State))
		}
		say(screen.Reply, m.Text, 0)
		say(screen.Facts, factsLine(m.Facts), 0)
		say(screen.Trouble, m.Failure, 0)
		if m.Stopped {
			say(screen.Facts, stoppedWord, 0)
		}
	}
}

// actOn carries out a click on a numbered thing.
func (w *window) actOn(id string) {
	what, rest, _ := strings.Cut(id, ".")
	first, second, _ := strings.Cut(rest, ".")
	i, err := strconv.Atoi(first)
	if err != nil {
		return
	}
	j, _ := strconv.Atoi(second)
	switch what + "." {
	case answer:
		w.answerQuestion(i, j)
	case removeFile:
		if i < len(w.files) {
			w.files = slices.Concat(w.files[:i], w.files[i+1:])
		}
	case openConversation:
		if w.page == nil || i >= len(w.page.conversations) {
			return
		}
		id := w.page.conversations[i].ID
		w.page = nil
		w.change("This conversation could not be opened.", func() (func(), error) {
			past, err := w.needs.OpenConversation(w.ctx, id)
			return func() { w.show(id, past) }, err
		})
	case pressButton:
		w.press(i)
	case pickFile:
		w.pick(i)
	case chooseModel:
		if i >= len(w.engines) || j >= len(w.engines[i].Models) {
			return
		}
		m := w.engines[i].Models[j]
		c := Choice{EngineID: w.engines[i].ID, ModelID: m.ID}
		if m.effort(w.choice.Effort).ID != "" {
			c.Effort = w.choice.Effort
		}
		w.choose(c)
	case chooseEffort:
		if _, m, _ := w.chosen(); i < len(m.efforts()) {
			c := w.present() // the effort belongs to the model on the screen
			c.Effort = m.efforts()[i].ID
			w.choose(c)
		}
	}
}

// choose leaves the page open: after the model comes the effort.
func (w *window) choose(c Choice) {
	if !w.busy {
		w.picks++
	}
	w.change("The engine could not be changed.", func() (func(), error) {
		var err error
		if w.needs.Choose != nil {
			err = w.needs.Choose(w.ctx, c)
		}
		return func() { w.choice = c }, err
	})
}

func (w *window) pick(i int) {
	if w.page == nil || i > len(w.page.items) {
		return
	}
	if i == 0 {
		w.openFiles(filepath.Dir(w.page.folder))
		return
	}
	item := w.page.items[i-1]
	if item.Folder {
		w.openFiles(item.Path)
		return
	}
	w.page = nil
	if !slices.ContainsFunc(w.files, func(f File) bool { return f.Path == item.Path }) {
		w.files = append(slices.Clone(w.files), File{Path: item.Path, Name: item.Name})
	}
}

// present is the choice with what is usual in the place of what was not chosen:
// the first engine, its usual model, and the usual effort of that.
func (w *window) present() Choice {
	c := w.choice
	if c.EngineID == "" && len(w.engines) > 0 {
		c.EngineID = w.engines[0].ID
	}
	e := w.engine(c.EngineID)
	c.ModelID = cmp.Or(c.ModelID, e.Usual)
	c.Effort = cmp.Or(c.Effort, e.model(c.ModelID).UsualEffort)
	return c
}

// chosen is the present engine, model and effort, empty when they are not known.
func (w *window) chosen() (Engine, Model, Effort) {
	c := w.present()
	e := w.engine(c.EngineID)
	m := e.model(c.ModelID)
	return e, m, m.effort(c.Effort)
}

func (w *window) engine(id string) Engine {
	for _, e := range w.engines {
		if e.ID == id {
			return e
		}
	}
	return Engine{}
}

func (e Engine) model(id string) Model {
	for _, m := range e.Models {
		if m.ID == id {
			return m
		}
	}
	return Model{}
}

func (m Model) efforts() []Effort {
	if len(m.Levels) > 0 {
		return m.Levels
	}
	var all []Effort
	for _, id := range m.Efforts {
		all = append(all, Effort{ID: id, Name: id})
	}
	return all
}

func (m Model) effort(id string) Effort {
	for _, e := range m.efforts() {
		if e.ID == id {
			return e
		}
	}
	return Effort{}
}

func (w *window) engineName() string {
	e, m, effort := w.chosen()
	return strings.Join(slices.DeleteFunc([]string{e.Name, m.Name, effort.Name}, func(s string) bool { return s == "" }), " ")
}

// pageKey is what a key does while a page is open. Every key has a click beside it.
func (w *window) pageKey(e device.Event) {
	p := w.page
	switch e.Kind {
	case device.Escape:
		w.page = nil
	case device.Up:
		p.move(-1)
	case device.Down:
		p.move(1)
	case device.PageUp:
		p.move(-10)
	case device.PageDown:
		p.move(10)
	case device.Enter:
		if p.selected < len(p.shown) && p.shown[p.selected].ID != "" && !p.shown[p.selected].Off {
			w.act(p.shown[p.selected].ID)
		}
	default:
		if p.kind != conversationsPage && p.kind != filesPage {
			return
		}
		before := p.find.String()
		e.Text = strings.Join(strings.FieldsFunc(e.Text, func(r rune) bool { return r == '\n' || r == '\r' }), " ")
		edit(&p.find, e, 1<<30)
		if p.find.String() == before {
			return
		}
		p.selected = 0
		if p.kind == conversationsPage {
			w.search()
		}
	}
}

// move moves the selected row, past headings and what is not possible now.
func (p *page) move(by int) {
	step := 1
	if by < 0 {
		step = -1
	}
	for i := p.selected + step; i >= 0 && i < len(p.shown); i += step {
		if row := p.shown[i]; !row.Head && !row.Off {
			p.selected = i
			if by -= step; by == 0 {
				return
			}
		}
	}
}

// view is the page as the screen shows it.
func (p *page) view(w *window, now actions.Now) *screen.Page {
	v := &screen.Page{Back: true}
	row := func(id, label, note string) {
		v.Rows = append(v.Rows, screen.Row{Button: screen.Button{ID: id, Label: label}, Note: note})
	}
	none := ""
	switch p.kind {
	case menuPage:
		v.Title, v.Back = "Actions", false
		for _, a := range actions.Menu(now) {
			v.Rows = append(v.Rows, screen.Row{Button: screen.Button{ID: a.ID, Label: a.Label}, Note: a.Note, Off: a.Off})
		}
	case conversationsPage:
		v.Title, v.Find, none = "Conversations", true, "No conversations yet."
		if p.find.String() != "" {
			none = "Nothing found."
		}
		for i, c := range p.conversations {
			title := c.Title
			if strings.TrimSpace(title) == "" {
				title = "Untitled"
			}
			row(numbered(openConversation, i), title, w.clock(c.At))
		}
	case enginesPage:
		v.Title, none = "Model and effort", "No engine is ready."
		engine, model, present := w.chosen()
		for i, e := range w.engines {
			v.Rows = append(v.Rows, screen.Row{Button: screen.Button{Label: e.Name}, Head: true})
			for j, m := range e.Models {
				row(numbered(numbered(chooseModel, i)+".", j), m.Name, "")
				v.Rows[len(v.Rows)-1].Mark = e.ID == engine.ID && m.ID == model.ID
			}
		}
		if len(model.efforts()) > 0 {
			v.Rows = append(v.Rows, screen.Row{Button: screen.Button{Label: "Effort"}, Head: true})
			for i, effort := range model.efforts() {
				row(numbered(chooseEffort, i), effort.Name, "")
				v.Rows[len(v.Rows)-1].Mark = effort == present
			}
		}
	case filesPage:
		v.Title, v.Back, v.Find = "Files in "+filepath.Base(p.folder), false, true
		find := strings.ToLower(strings.TrimSpace(p.find.String()))
		if find == "" {
			row(numbered(pickFile, 0), "..", "the folder above")
		}
		none = "Nothing found."
		for i, item := range p.items {
			if strings.Contains(strings.ToLower(item.Name), find) {
				note := ""
				if item.Folder {
					note = "folder"
				}
				row(numbered(pickFile, i+1), item.Name, note)
			}
		}
	}
	if v.Find {
		v.FindText = p.find.String()
		v.FindCol = p.find.Lines(1 << 30).Col
	}
	switch {
	case p.failed != "":
		v.Remark, v.RemarkBad = p.failed, true
	case p.waiting && len(v.Rows) <= 1:
		v.Remark = "One moment…"
		if p.kind == enginesPage && w.progress != "" {
			v.Remark = w.progress
		}
	case len(v.Rows) == 0:
		v.Remark = none
	}
	p.shown = v.Rows
	p.selected = min(p.selected, max(len(v.Rows)-1, 0))
	if len(v.Rows) > 0 && (v.Rows[p.selected].Head || v.Rows[p.selected].Off) {
		p.move(1)
	}
	v.Selected = p.selected
	return v
}
