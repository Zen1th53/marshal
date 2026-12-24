package terminal

import (
	"context"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

const (
	beat      = 120 * time.Millisecond
	settles   = 300 * time.Millisecond
	leaveWait = 5 * time.Second // for a stopped turn to end, on leaving
)

// window is the state of the terminal window. Only run's goroutine touches it;
// what takes time runs in goroutines of its own and posts its result.
type window struct {
	needs  Needs
	device *device.Device
	screen *screen.Screen
	now    func() time.Time
	colour bool

	ctx   context.Context
	posts chan func()
	gone  chan struct{} // closed when nobody takes posts any more

	cols, rows int
	frame      screen.Frame
	beat       int
	leaving    bool

	project Project
	web     string
	engines []Engine
	choice  Choice // as the user made it, or as it was given; see present

	conversation string    // where the next message goes, "" for a new one
	progress     string    // what is being done before a reply can begin
	listing      int       // how often the engines are being asked for now
	listingFrom  time.Time // since when

	entries []screen.Entry
	lastKey int
	turn    *turn          // nil while no reply is coming
	trouble bool           // the last reply failed
	buttons map[int]Button // of failures, by the key of their entry
	busy    bool           // the conversation or the engine is being changed

	draft  editor.Text
	files  []File
	notice string
	page   *page
	picks  int       // how often an engine was chosen
	moved  time.Time // when buttons last came to where others were
}

func newWindow(n Needs, d *device.Device, colour bool) *window {
	return &window{needs: n, device: d, colour: colour, screen: &screen.Screen{}, now: time.Now,
		posts: make(chan func(), 256), gone: make(chan struct{})}
}

func (w *window) run(ctx context.Context) {
	ctx, stop := context.WithCancel(ctx)
	w.ctx = ctx
	defer w.device.Close()
	w.refresh()
	w.loadEngines()
	ticker := time.NewTicker(beat)
	defer ticker.Stop()
	for !w.leaving {
		var ticks <-chan time.Time
		if w.turn != nil || w.progress != "" {
			ticks = ticker.C
		}
		select {
		case <-ctx.Done():
			w.leaving = true
		case e, open := <-w.device.Events():
			w.happened(e, open)
		case do := <-w.posts:
			do()
		case <-ticks:
			w.beat++
		}
		w.takeWaiting()
		if !w.leaving {
			w.paint()
		}
	}
	stop()
	close(w.gone)
	w.device.Close()
	if w.turn != nil {
		select {
		case <-w.turn.closed:
		case <-time.After(leaveWait):
		}
	}
}

// takeWaiting takes what has come in the meantime, so that a fast reply is
// painted once and not for every piece. It never waits, and a click is judged by
// the screen the user saw, so events of the terminal are left for run.
func (w *window) takeWaiting() {
	for range cap(w.posts) {
		select {
		case do := <-w.posts:
			do()
		default:
			return
		}
	}
}

// later runs work away from the painting and then, on the window's own
// goroutine, what it returned.
func (w *window) later(work func() func()) {
	go func() {
		defer w.closeOnPanic()
		w.post(work())
	}()
}

// closeOnPanic gives the terminal back before the program dies, so that the
// message can be read and the shell can be used.
func (w *window) closeOnPanic() {
	if r := recover(); r != nil {
		w.device.Close()
		panic(r)
	}
}

func (w *window) post(do func()) {
	select {
	case w.posts <- do:
	case <-w.gone:
	}
}

// refresh asks again for what can change while the window is open.
func (w *window) refresh() {
	web := w.web
	w.later(func() func() {
		project := w.needs.Project(w.ctx)
		if web == "" { // later only a click asks: every asking may make a new address
			web = w.needs.WebAddress(w.ctx)
		}
		return func() { w.project, w.web = project, web }
	})
}

func (w *window) happened(e device.Event, open bool) {
	if !open {
		w.leaving = true
		return
	}
	switch e.Kind {
	case device.Resized:
		w.cols, w.rows = e.Cols, e.Rows
		return
	case device.Ended:
		w.leaving = true
		return
	case device.Click:
		w.notice = ""
		w.click(w.frame.At(e.X, e.Y), e)
		return
	case device.WheelUp, device.WheelDown:
		by := 3
		if e.Kind == device.WheelDown {
			by = -3
		}
		if w.page != nil {
			w.page.move(-by)
		} else {
			w.screen.Scroll(by)
		}
		return
	case device.Interrupt:
		if w.turn != nil && !w.turn.stopped {
			w.stop()
		} else {
			w.leaving = true
		}
		return
	case device.Menu:
		w.toggleMenu()
		return
	}
	w.notice = ""
	if w.page != nil {
		w.pageKey(e)
	} else {
		w.writeKey(e)
	}
}

func (w *window) writeKey(e device.Event) {
	width := screen.BoxWidth(w.cols)
	switch e.Kind {
	case device.Enter:
		w.send()
	case device.NewLine:
		w.draft.Insert("\n")
	case device.Up:
		w.draft.Up(width)
	case device.Down:
		w.draft.Down(width)
	case device.PageUp:
		w.screen.ScrollPage(1)
	case device.PageDown:
		w.screen.ScrollPage(-1)
	default:
		edit(&w.draft, e, width)
	}
}

// edit is what a key does to a text, in the message box and in Find alike.
func edit(t *editor.Text, e device.Event, width int) {
	switch e.Kind {
	case device.Typed, device.Pasted:
		t.Insert(e.Text)
	case device.Backspace:
		t.Backspace()
	case device.Delete:
		t.Delete()
	case device.DeleteWord:
		t.DeleteWord()
	case device.Left:
		t.Left()
	case device.Right:
		t.Right()
	case device.WordLeft:
		t.WordLeft()
	case device.WordRight:
		t.WordRight()
	case device.Home:
		t.Home(width)
	case device.End:
		t.End(width)
	}
}

// click does what the clicked thing means. The second half of a double click
// must not press what has just come under the pointer, so for a moment only what
// can do no harm is taken.
func (w *window) click(id string, e device.Event) {
	if w.now().Sub(w.moved) < settles && id != actions.Quit && id != screen.Box && id != screen.Newest {
		return
	}
	switch id {
	case "":
	case screen.Actions:
		w.toggleMenu()
	case screen.Attach:
		w.openFiles(w.project.Folder)
	case screen.Send:
		w.send()
	case screen.Newest:
		w.screen.Follow()
	case screen.Box:
		row, col := w.frame.Place(e.X, e.Y)
		w.draft.Place(screen.BoxWidth(w.cols), row, col)
	case screen.Close:
		w.page = nil
	case screen.Back:
		w.openMenu()
	case screen.Earlier:
		w.page.move(-10)
	case screen.Later:
		w.page.move(10)
	default:
		w.act(id)
	}
}

// act carries out an entry of the menu, a chip or a row of a page.
func (w *window) act(id string) {
	switch id {
	case actions.Quit:
		w.leaving = true
	case actions.Stop:
		w.page = nil
		w.stop()
	case actions.Web:
		w.page = nil
		w.openBrowser()
	case actions.New, actions.Conversations, actions.Engines:
		if w.turn != nil {
			w.notice = "The reply is still coming."
			return
		}
		switch id {
		case actions.New:
			w.page = nil
			w.newConversation()
		case actions.Conversations:
			w.openConversations()
		default:
			w.openEngines()
		}
	default:
		w.actOn(id)
	}
}

// openBrowser asks for the address now, since an earlier one may be too old.
func (w *window) openBrowser() {
	w.later(func() func() {
		address := w.needs.WebAddress(w.ctx)
		opened := address != "" && w.needs.OpenBrowser != nil && w.needs.OpenBrowser(w.ctx, address) == nil
		return func() {
			switch shown := "The Web window is at " + address; {
			case opened:
			case address == "":
				w.notice = "The Web window cannot be reached now."
			case len(shown) > w.cols-4: // half an address is of no use
				w.notice = address
			default:
				w.notice = shown
			}
		}
	})
}

// progressed takes a line of what is being done before a reply can begin.
func (w *window) progressed(line string) {
	waiting := w.listing > 0
	if w.turn != nil {
		waiting = !w.turn.began && !w.turn.ended && !w.turn.stopped
	}
	if !waiting {
		line = ""
	}
	line = strings.Join(strings.Fields(line), " ")
	if w.turn == nil && (line == "") != (w.progress == "") {
		w.moved = w.now() // the buttons below it move
	}
	w.progress = line
}

func (w *window) add(e screen.Entry) *screen.Entry {
	w.lastKey++
	e.Key = w.lastKey
	w.entries = append(w.entries, e)
	return &w.entries[len(w.entries)-1]
}

func (w *window) paint() {
	if w.cols == 0 {
		return // the size is the first event
	}
	now := actions.Now{Running: w.turn != nil, Web: w.web != "", Empty: len(w.entries) == 0, Trouble: w.trouble}
	quit := actions.Get(actions.Quit)
	v := screen.View{
		Cols: w.cols, Rows: w.rows, Colour: w.colour,
		Quit:    screen.Button{ID: quit.ID, Label: quit.Label},
		Entries: w.entries,
		Notice:  w.notice,
		Status:  screen.Status{Project: w.project.Name, Engine: w.engineName(), State: w.state()},
		Moving:  w.moving(),
	}
	if w.project.Folder != "" {
		v.Greeting = []string{"A new conversation in " + w.project.Folder}
	}
	if !w.busy {
		for _, a := range actions.Chips(now) {
			v.Chips = append(v.Chips, screen.Button{ID: a.ID, Label: a.Label})
		}
	}
	if w.web != "" {
		web := actions.Get(actions.Web)
		v.Status.Web = screen.Button{ID: web.ID, Label: web.Label}
	}
	lines := w.draft.Lines(screen.BoxWidth(w.cols))
	v.Writing = screen.Writing{Rows: lines.Rows, Row: lines.Row, Col: lines.Col, Ready: w.ready()}
	for i, file := range w.files {
		v.Writing.Files = append(v.Writing.Files, screen.Button{ID: numbered(removeFile, i), Label: file.Name})
	}
	if w.turn != nil {
		stop := actions.Get(actions.Stop)
		v.Writing.Stop = screen.Button{ID: stop.ID, Label: stop.Label}
	}
	if w.page != nil {
		v.Page = w.page.view(w, now)
	}
	w.frame = w.screen.Paint(v)
	w.device.Paint(w.frame.Painted, w.cols, w.frame.CursorX, w.frame.CursorY)
}

// ready reports whether there is a message to send now.
func (w *window) ready() bool {
	return w.turn == nil && !w.busy && (strings.TrimSpace(w.draft.String()) != "" || len(w.files) > 0)
}

func (w *window) state() string {
	switch t := w.turn; {
	case t == nil && w.busy:
		return "One moment"
	case t == nil:
		return "Ready"
	case t.stopped:
		return "Stopping"
	case w.asking() != nil:
		return "Waiting for your answer"
	case w.progress != "":
		return "Getting ready"
	default:
		return t.word()
	}
}

func (w *window) moving() screen.Moving {
	t := w.turn
	if t == nil && w.progress != "" {
		return screen.Moving{Word: w.progress, Beat: w.beat, For: w.now().Sub(w.listingFrom)}
	}
	if t == nil || !t.stopped && w.asking() != nil {
		return screen.Moving{}
	}
	m := screen.Moving{Word: w.state(), Beat: w.beat, For: w.now().Sub(t.since)}
	if w.progress != "" {
		m.Word = w.progress
	} else if t.thinking {
		m.Thought = t.thought
	}
	return m
}
