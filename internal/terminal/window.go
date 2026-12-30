package terminal

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/answers"
	"github.com/Zen1th53/marshal/internal/terminal/attention"
	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/queue"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

const (
	beat      = 120 * time.Millisecond
	step      = 16 * time.Millisecond // between two steps of a text that is written out
	settles   = 300 * time.Millisecond
	leaveWait = 5 * time.Second // for a stopped turn to end, on leaving
)

// limitsEvery is how often the limits in the last line are asked for again.
const limitsEvery = time.Minute

// window is the state of the terminal window. Only run's goroutine touches it;
// what takes time runs in goroutines of its own and posts its result.
type window struct {
	tree   *architectureView
	needs  Needs
	device *device.Device
	screen *screen.Screen
	now    func() time.Time
	able   device.Ability

	ctx   context.Context
	posts chan func()
	gone  chan struct{} // closed when nobody takes posts any more

	cols, rows        int
	frame             screen.Frame
	beat              int
	leaving           bool
	removing, removed bool

	project Project
	web     string
	engines []Engine
	states  []EngineState // how all engines stand, also those that cannot be chosen
	stating int           // how often that is being asked for now
	choice  Choice        // as the user made it, or as it was given; see present

	main  *talk        // the conversation
	at    *talk        // what is on the screen: main or one of jobs
	jobs  []*talk      // of the functions, since the window was opened
	early []earlyOrder // what waits for an engine, in its order

	setup       string    // what Head.Progress says is being done
	listing     int       // how often the engines are being asked for now
	listingFrom time.Time // since when
	freshList   int       // the first request that tells what a new conversation begins with
	freshPairs  int       // what pairs was when that conversation began
	lists       int       // how often they were asked for at all
	listed      int       // which of these is shown
	complete    bool      // a whole list has come
	lastKey     int
	busy        bool // the conversation or the engine is being changed

	full, limits string    // how full the context is, and what is left of the limits
	limiting     bool      // the limits are being asked for
	limitsAgain  bool      // and are to be asked for once more
	silent       []silence // the lines about one of two that gave no reply, while the turn lasts
	resetting    bool      // they are asked for again when the one that is used up is free
	style        Look
	styled       bool // the settings have told the look

	others   []other // the conversations in which a reply is coming
	behind   bool    // the conversation on the screen may lack something
	stale    bool    // what is on the screen of it is not right any more, though nothing is missing
	catching bool    // that is being looked up
	opening  string  // the conversation that was read for the screen last

	notices []Said          // what Marshal has said and the user has not put away
	merged  map[string]bool // the branches whose work the user has accepted
	putAway map[string]bool // the IDs of those that the user has
	vacated takenBack       // the one that was taken back just before
	crash   *CrashQuestion
	crashes int     // how often it was asked for or answered
	looking bool    // it is being asked for
	checks  []Check // what is missing for the first use
	waiting []Candidate

	memoryRead int
	decided    map[string]bool // memories the user has decided about here

	asking  bool            // it is being asked what is at work
	asked   int             // the key of the worker's question that stands in the conversation
	joining map[string]bool // jobs that are about to be followed

	updating bool         // Marshal is being updated
	updated  []UpdateLine // what that has said

	queue     queue.Line[Message] // messages that wait and that this window keeps
	queued    []Queued            // those of the conversation on the screen that somebody else keeps
	queueing  []func()            // clicks on those, on their way
	queueRead uint64
	first     string // the one to send when the reply has ended

	presence    attention.Watch
	ended       attention.Now // only what has ended is counted here
	quitting    *page         // the question before leaving
	quitWarning string        // short enough for a small window
	counting    bool          // the workers are being counted for it

	last         Conversation // the newest one
	results      []Run        // work that waits for the user: finished, or ended by a limit
	resultsAsked int          // counts how often it was asked for
	resultsShown int          // which of these is shown
	tally        tally        // what connected work changes
	cutReplies   []cut        // the replies that were cut off, and the work
	cutWork      []cut
	cutLater     map[string]bool       // those that the user wants to see later
	cutsAsked    int                   // counts how often they were asked for
	used         map[string]knownLimit // the limits that are used up, by the engine
	worked       map[string]time.Time  // when an engine last answered to the end
	designed     *design               // one that was written while the user looked at something else
	newer        string                // a newer Marshal
	versions     bool                  // it is being asked for
	versionAt    time.Time             // when it was asked for last
	warnings     []string              // what is too much on this computer
	items        map[string]string     // texts of the status line that come from outside
	tokens       Facts                 // of the last reply

	place screen.Place // where a page is to stand
	boxed bool         // the keys go to the message box beside it

	draft   editor.Text
	pasted  []string // long pastes, sent behind the text
	aside   []draft
	files   []File
	notice  string
	page    *page
	picks   int               // how often an engine was chosen
	unsent  bool              // no message has gone out with the last choice made here
	held    Choice            // what a conversation goes on with whose effort nobody chose
	before  *picked           // the choice from before a conversation was opened
	allowed allowed           // the permission mode of the conversation on the screen
	second  Choice            // the model that advises in it; without an engine there is none
	who     Who               // who is to answer the message in the box
	modes   map[string]string // the permission modes of engines that have led it before
	pairs   int               // how often the two models were changed here
	telling []func() error    // those changes, on their way
	untold  bool              // the last one was made before the conversation had an ID
	heard   *News             // what another window chose in the meantime
	offers  []int             // the entries with buttons that go when the two models change
	next    Next              // what GetReady or a message has told last
	ahead   bool              // GetReady is under way
	freed   time.Time         // when Send last came back in the place of Stop
	moved   time.Time         // when buttons last came to where others were
	clicked time.Time         // the last click on something that counted
	noticed time.Time         // the moved of the last painting
	stood   screen.Frame      // what was there before they began to come
	toggled time.Time         // when Actions was last pressed

	choosing  bool // the recipient choices are open
	highlight int  // keyboard position among them
	discuss   bool // the two are to discuss the message in the box first
}

func newWindow(n Needs, d *device.Device) *window {
	k := &talk{}
	return &window{needs: n, device: d, screen: &screen.Screen{}, now: time.Now,
		main: k, at: k, decided: map[string]bool{}, putAway: map[string]bool{}, joining: map[string]bool{}, posts: make(chan func(), 256), gone: make(chan struct{})}
}

func (w *window) run(ctx context.Context) {
	ctx, stop := context.WithCancel(ctx)
	w.ctx = ctx
	defer w.device.Close()
	w.openTree()
	w.refresh()
	w.beginNew()
	w.followLook()
	w.followNews()
	w.askNotices()
	w.askLimits()
	w.askFirstUse()
	w.askCrashed()
	w.askMemories()
	w.askLast()
	w.awaitLast(time.Second, seldom*changesEvery)
	w.askCuts()
	w.askResults()
	w.askVersion()
	w.askItems()
	w.watchComputer()
	w.watchLimits(limitsEvery)
	w.followMemories()
	w.followJobs()
	w.followChanges(changesEvery)
	ticker := time.NewTicker(beat)
	defer ticker.Stop()
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	for !w.leaving {
		var ticks, seconds, steps <-chan time.Time
		if w.frame.Hides {
			steps = time.After(step)
		}
		still := w.still()
		if !still && (w.at.turn != nil || w.progress() != "" || w.page != nil && w.page.waiting) {
			ticks = ticker.C
		} else if still && w.at.turn != nil || slices.Contains(w.style.StatusLine, "clock") {
			seconds = clock.C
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
		case <-seconds:
		case <-steps:
		}
		w.takeWaiting()
		if !w.leaving {
			w.beginEarly()
			w.getReady()
			w.call()
			w.paint()
		}
	}
	stop()
	close(w.gone)
	w.device.Close()
	ended := time.After(leaveWait)
	for _, k := range append([]*talk{w.main}, w.jobs...) {
		if k.turn != nil {
			select {
			case <-k.turn.closed:
			case <-ended:
				return
			}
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

// askLimits asks what is left of the limits. That may take longer than the rest, so when
// it is asked for in the meantime, it is asked once more afterwards.
func (w *window) askLimits() {
	if w.needs.Limits == nil {
		return
	}
	if w.limiting {
		w.limitsAgain = true
		return
	}
	w.limiting = true
	w.later(func() func() {
		limits := strings.TrimSpace(w.needs.Limits(w.ctx))
		return func() {
			w.limits, w.limiting = limits, false
			if w.limitsAgain {
				w.limitsAgain = false
				w.askLimits()
			} else {
				w.watchReset()
			}
		}
	})
}

// watchLimits asks again once a minute while a limit is shown: it can be free by now, or
// be used somewhere else.
func (w *window) watchLimits(each time.Duration) {
	if w.needs.Limits == nil {
		return
	}
	w.stream(func(ctx context.Context) {
		every := time.NewTicker(each)
		defer every.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-every.C:
			}
			w.post(func() {
				if w.limits != "" && !w.limiting {
					w.askLimits()
				}
			})
		}
	})
}

func (w *window) removalPending() bool {
	return w.removing || w.removed || w.needs.Removing != nil && w.needs.Removing()
}

func (w *window) happened(e device.Event, open bool) {
	if !open {
		w.leaving = true
		return
	}
	switch e.Kind {
	case device.LookedAt, device.LookedAway:
		w.presence.Looks(e.Kind == device.LookedAt)
		return
	case device.Ground:
		w.able.Light = e.Light
		return
	case device.Resized:
		w.cols, w.rows = e.Cols, e.Rows
		return
	case device.Ended:
		w.leaving = true
		return
	}
	if w.removalPending() {
		return
	}
	w.presence.Pressed(w.now())
	switch e.Kind {
	case device.Click:
		w.click(w.frame.At(e.X, e.Y), e)
		return
	case device.WheelUp, device.WheelDown:
		by := 3
		if e.Kind == device.WheelDown {
			by = -3
		}
		if w.page != nil && (w.covers() || w.frame.OnPage(e.X, e.Y)) {
			w.page.scroll(-by)
		} else {
			w.screen.Scroll(by)
		}
		return
	case device.Interrupt:
		w.choosing = false
		if w.quitting != nil && w.page == w.quitting {
			w.leaving = !w.frame.QuitBlocked // asked for twice
		} else if t := w.at.turn; t != nil && !t.stopped && w.stoppable(w.at) {
			w.stop(w.at)
		} else if t := w.main.turn; t != nil && !t.stopped && w.stoppable(w.main) {
			w.stop(w.main)
		} else {
			w.quit()
		}
		return
	case device.Menu:
		w.choosing = false
		w.toggleMenu()
		return
	}
	w.notice = ""
	if w.choosing && w.paired() {
		switch e.Kind {
		case device.Up, device.Left:
			w.highlight = (w.highlight + len(answers.All) - 1) % len(answers.All)
			return
		case device.Down, device.Right:
			w.highlight = (w.highlight + 1) % len(answers.All)
			return
		case device.Enter:
			w.act(numbered(whoAnswers, w.highlight))
			return
		case device.Escape:
			w.choosing = false
			return
		}
	}
	w.choosing = false
	if w.toBox() {
		w.writeKey(e)
	} else {
		w.pageKey(e)
	}
}

func (w *window) writeKey(e device.Event) {
	width := w.recipientsForDraft().BoxWidth(w.cols)
	switch e.Kind {
	case device.Escape:
		w.closePage()
	case device.Pasted:
		w.paste(e.Text)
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
		if e.Kind == device.Typed && e.Text == "@" && w.page == nil {
			w.mention()
		}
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
// can do no harm is taken. Some buttons always have their place: Stop is
// held back only right after the click on Send, which stood there before, Send only
// right after the end of the reply, and Actions only right after a click on itself.
func (w *window) click(id string, e device.Event) {
	last := w.moved
	if id == actions.Stop && w.main.turn != nil {
		last = w.main.turn.shown
	} else if id == screen.Send {
		last = w.freed
	} else if id == screen.Attach || id == actions.Web && w.page == nil {
		last = time.Time{}
	} else if id == screen.Actions {
		last = w.toggled
	}
	if w.now().Sub(last) < settles && id != actions.Quit && id != screen.Box && id != screen.Newest && id != screen.Field &&
		!(opensList(id) && w.stood.At(e.X, e.Y) == id) {
		w.missed(id, e)
		return
	}
	if id != "" {
		w.clicked = w.now()
	}
	if id != recipients {
		w.choosing = false
	}
	w.notice = "" // only by a click that counts
	if !w.frame.OnPage(e.X, e.Y) {
		w.leaveMention()
	}
	if w.page != nil {
		w.page.keys = false
		if w.boxed = id == screen.Box || w.boxed && !w.frame.OnPage(e.X, e.Y); id == screen.Box && w.covers() {
			w.boxed = false
		}
	}
	switch id {
	case "":
	case screen.Actions:
		w.toggleMenu()
	case screen.Attach:
		w.openFiles(w.project.Folder, false)
	case screen.Send:
		w.send()
	case screen.Newest:
		w.screen.Follow()
	case screen.Box:
		row, col := w.frame.Place(e.X, e.Y)
		w.draft.Place(w.recipientsForDraft().BoxWidth(w.cols), row, col)
	case screen.Field:
		if w.page != nil && w.page.written() {
			row, col := w.frame.FieldPlace(e.X, e.Y)
			w.page.sheet.field.Place(w.page.fieldWidth(w), row, col)
		}
	case turnPage:
		w.place, w.moved = w.nextPlace(), w.now()
	case screen.ConfirmQuit:
		if w.quitting != nil && w.page == w.quitting {
			w.leaving = true
		}
	case screen.Close:
		w.closePage()
	case screen.Back:
		w.back()
	case screen.Earlier:
		w.page.scroll(-max(w.frame.PageRoom-1, 1))
	case screen.Later:
		w.page.scroll(max(w.frame.PageRoom-1, 1))
	default:
		w.act(id)
	}
}

// missed says that a click came too soon to count. It says nothing to the second half of a
// double click, to a click where nothing is or was, and over a line that may not be read yet.
func (w *window) missed(id string, e device.Event) {
	if w.notice != "" || w.now().Sub(w.clicked) < settles || id == "" && w.stood.At(e.X, e.Y) == "" {
		return
	}
	line, short := "The page had just moved, so your click did nothing. Click again.", "Too soon. Click again."
	switch id { // another click in the same place would stop what has begun, or send what is written
	case actions.Stop:
		line, short = "The reply had just begun, so your click did nothing.", "The reply had just begun."
	case screen.Send:
		line, short = "The reply had just ended, so your click did nothing.", "The reply had just ended."
	}
	if len(line) > w.cols-4 {
		line = short
	}
	w.notice = line
}

// opensList reports whether a button always opens the same list. When it stood in its place
// all the time, a click on it counts whatever has just come beside it, as at the start. The
// IDs of other buttons can mean another thing in the same place.
func opensList(id string) bool {
	return id == actions.Conversations || id == actions.Engines || id == actions.Functions
}

// act carries out an entry of the menu, a chip or a row of a page.
func (w *window) act(id string) {
	switch id {
	case recipients:
		if w.paired() {
			w.closePage()
			w.choosing, w.highlight = !w.choosing, answers.At(w.who, w.discuss)
		}
	case actions.Quit:
		w.quit()
	case retryWait:
		if w.longWait() {
			w.main.turn.resend = true
			w.stop(w.main)
		}
	case actions.Stop:
		w.page = nil
		w.stop(w.main)
	case actions.Web:
		w.page = nil
		w.openBrowser()
	case actions.Functions:
		w.openFunctions()
	case actions.Settings:
		w.openSettings()
	case actions.Help:
		w.openHelp()
	case "treeMap":
		w.treeMap(0)
	case architecture:
		w.openArchitecture()
	case actions.Memory:
		w.openMemories()
	case actions.States:
		w.openStates()
	case actions.Activity:
		w.openActivity()
	case actions.Find:
		w.openFind()
	case actions.Folder:
		w.openFiles(w.project.Folder, true)
	case actions.Report:
		w.openReport(w.main.failure(), w.closePage)
	case newVersion:
		w.openUpdate()
	case goOnWithLast:
		w.open(w.last.ID)
	case pressResult:
		w.openResults()
	case actions.Security, actions.Auto:
		// The menu goes, so a second click must not press what lay behind it.
		w.page, w.moved, w.notice = nil, w.now(), actions.SecurityLine
		if id == actions.Auto {
			w.notice = actions.AutoLine
		}
	case actions.New, actions.Conversations, actions.Engines, actions.Permissions, actions.Back:
		if w.bound() {
			w.notice = "The reply is still coming."
			return
		}
		switch id {
		case actions.New:
			w.page = nil
			w.newConversation()
		case actions.Conversations:
			w.openConversations()
		case actions.Permissions:
			w.openPermissions()
		case actions.Back:
			w.openBack()
		default:
			w.openEngines()
		}
	default:
		if address, ok := strings.CutPrefix(id, screen.Open); ok {
			w.browse(address)
			return
		}
		w.actOn(id)
	}
}

// bound reports whether a reply is coming that was begun here, so that the
// conversation cannot be left.
func (w *window) bound() bool { return w.main.turn != nil && !w.main.turn.followed }

// browse opens a page in the browser, or shows its address.
func (w *window) browse(address string) {
	w.later(func() func() {
		opened := w.needs.OpenBrowser != nil && w.needs.OpenBrowser(w.ctx, address) == nil
		return func() {
			if !opened {
				w.notice = w.fitting("The page is at ", address)
			}
		}
	})
}

// fitting leaves the words away when the address does not fit beside them: half
// an address is of no use.
func (w *window) fitting(words, address string) string {
	if len(words)+len(address) > w.cols-4 {
		return address
	}
	return words + address
}

// openBrowser asks for the address now, since an earlier one may be too old.
func (w *window) openBrowser() {
	w.later(func() func() {
		address := w.needs.WebAddress(w.ctx)
		opened := address != "" && w.needs.OpenBrowser != nil && w.needs.OpenBrowser(w.ctx, address) == nil
		return func() {
			switch {
			case opened:
			case address == "":
				w.notice = "The Web window cannot be reached now."
			default:
				w.notice = w.fitting("The Web window is at ", address)
			}
		}
	})
}

// progressed takes a line of what is being done, from Head.Progress. It is shown for the
// list of engines only: a reply carries such lines itself.
func (w *window) progressed(line string) {
	t := w.main.turn
	if w.listing == 0 || t != nil {
		line = ""
	}
	line = oneLine(line)
	if t == nil && (line == "") != (w.setup == "") {
		w.moved = w.now() // the buttons below it move
	}
	w.setup = line
}

// progress is the line of what is being done now for what is on the screen.
func (w *window) progress() string {
	if w.at == w.main {
		return cmp.Or(w.main.progress, w.setup)
	}
	return w.at.progress
}

// look puts a talk on the screen, at its end.
func (w *window) look(k *talk) {
	if w.at != k {
		w.at, w.moved = k, w.now()
		w.screen.Whole()
	}
	w.screen.Follow()
}

func (w *window) paint() {
	if w.cols == 0 {
		return // the size is the first event
	}
	w.seeAsker()
	now := w.possible()
	button := func(id string) screen.Button {
		e := actions.Get(id)
		return screen.Button{ID: e.ID, Label: e.Label}
	}
	v := screen.View{
		Cols: w.cols, Rows: w.rows, Colour: !w.able.None, OnLight: w.able.Light, Few: w.able.Few, Plain: w.able.Plain, Appearance: w.style.Appearance,
		Quit:    button(actions.Quit),
		Calls:   w.calls(),
		Entries: w.at.entries,
		ToDo:    w.at.toDo(),
		Notice:  w.notice,
		Moving:  w.moving(),
		Now:     time.Now(), // of the motion only; what is told of times comes from w.now
		Arrives: w.writesOut(w.at),
	}
	if b := w.at.beside; b != nil {
		v.Beside, v.Second = b.entries, w.movingOf(b)
		v.SecondArrives = w.writesOut(b)
		v.SecondToDo = b.toDo()
		v.Together = !w.at.turn.unasked
	}
	v.Status.Parts = w.status()
	// Its rows are there at once, so that nothing below them moves later.
	v.Greeting = []string{"A new conversation", "", "", "Write below what you want done, or begin here:"}
	if w.project.Folder != "" {
		v.Greeting[1] = "in " + w.project.Folder
	}
	switch {
	case w.at != w.main:
		v.Place, v.Chips = w.at.job.title, w.jobChips(w.at)
	case w.busy:
	default:
		v.Waiting = w.waitingEntries()
		v.Card = w.card()
		v.Cards = w.treeCards()
		if w.longWait() {
			v.Cards = append(v.Cards, screen.Entry{
				Kind: screen.Facts, Text: "No answer text yet.",
				Choices: []screen.Button{{ID: retryWait, Label: "Stop and send again"}},
			})
		}
		for _, a := range actions.Chips(now) {
			v.Chips = append(v.Chips, screen.Button{ID: a.ID, Label: a.Label})
		}
		// These come a moment later, so they stand behind what is there already.
		if b, ok := w.lastButton(); ok {
			v.Chips = append(v.Chips, b)
		}
		if w.newer != "" && now.Empty {
			v.Chips = append(v.Chips, screen.Button{ID: newVersion, Label: "Marshal " + w.newer + " is out"})
		}
	}
	if w.web != "" {
		v.Status.Web = button(actions.Web)
	}
	v.Writing = w.recipientsForDraft()
	lines := w.draft.Lines(v.Writing.BoxWidth(w.cols))
	v.Writing.Rows, v.Writing.Row, v.Writing.Col = lines.Rows, lines.Row, lines.Col
	v.Writing.Ready, v.Writing.Label, v.Writing.Hint = w.ready(), "Message", "Write to the Marshal"
	if w.at != w.main {
		v.Writing.Label = "Message to the conversation"
	} else if w.tree != nil && w.tree.growing {
		v.Writing.Label, v.Writing.Hint = "Grow a branch", "What would you like this branch to do?"
	}
	for i, file := range w.files {
		v.Writing.Files = append(v.Writing.Files, screen.Button{ID: numbered(removeFile, i), Label: file.Name})
	}
	for i, text := range w.pasted {
		v.Writing.Folded = append(v.Writing.Folded, screen.Button{ID: numbered(openPaste, i), Label: pasteName(text)})
	}
	if now.Running {
		v.Writing.Stop = button(actions.Stop)
	}
	if w.main.turn != nil {
		v.Writing.Later = true
	}
	if w.page != nil {
		v.Page = w.page.view(w, now)
		v.Page.Place, v.Page.Turn, v.Page.Asleep = w.placed(), w.turnButton(), w.toBox()
	}
	if w.quitting != nil && w.page == w.quitting {
		v.QuitWarning = w.quitWarning
	}
	if w.removalPending() {
		v.Writing.Ready = false
		v.Notice = "Marshal is being removed. No new work can start."
		if w.removed {
			v.Notice = "Marshal was removed."
		}
	}
	before := w.frame
	w.frame = w.screen.Paint(v)
	if before.Painted == nil {
		w.stood, w.noticed = w.frame, w.moved
	} else if w.moved != w.noticed {
		if w.moved.Sub(w.noticed) >= settles { // else more comes in the same moment
			w.stood = before
		}
		w.noticed = w.moved
	}
	if w.page != nil {
		w.page.first, w.page.show = w.frame.PageFirst, -1
	}
	w.device.Paint(w.frame.Painted, w.cols, w.frame.CursorX, w.frame.CursorY)
}

// possible is what decides about the entries of the menu and the next steps.
func (w *window) possible() actions.Now {
	n := w.needs
	return actions.Now{Running: w.stoppable(w.main), Bound: w.bound(), Web: w.web != "", Functions: n.Work.Functions != nil,
		Empty: len(w.main.entries) == 0, Trouble: w.main.trouble, Limited: w.main.limited, Said: len(w.at.entries) > 0,
		Memory: n.Memory.Search != nil, States: n.EngineStates != nil || n.LimitList != nil || n.Computer != nil,
		Permitted: len(w.engine(w.present().EngineID).Permissions) > 0, Activity: n.Journal != nil, Folder: n.Install.OpenFolder != nil,
		Back:   n.CopyConversation != nil && w.main.conversation != "" && len(w.main.turns) > 0,
		Report: n.Install.PrepareReport != nil && n.Install.SendReport != nil}
}

// still reports whether nothing is to move.
func (w *window) still() bool { return w.able.Still || w.style.Still }

// writesOut reports whether the text that comes in a talk is written out evenly. That is
// motion only: the entries hold what has come. A reply that has ended or was stopped, and
// one that was begun elsewhere, is shown as it is.
func (w *window) writesOut(k *talk) bool {
	t := k.turn
	return t != nil && !w.still() && !t.followed && !t.ended && !t.stopped && !t.ending
}

// newVersion is the button that a newer Marshal gets.
const newVersion = "newer.0"

// ready reports whether there is a message to send now, or to let wait.
func (w *window) ready() bool {
	if v := w.tree; v != nil && v.growing {
		return !w.busy && !v.busy && v.suggestion == nil && len(w.files) == 0 && w.written() != ""
	}
	return !w.busy && (w.written() != "" || len(w.files) > 0)
}

// usualLine is what the last line shows until the settings say something else.
var usualLine = []string{"project", "engine", "context", "turn"}

// ofConversation is what the last line leaves out while a worker is shown: it is
// about the conversation.
var ofConversation = []string{"context", "tokens", "speed"}

// status is the last line. What is not known is left out.
func (w *window) status() []screen.Part {
	line := usualLine
	if w.styled {
		line = w.style.StatusLine
	}
	var parts []screen.Part
	engine, names, permission := w.atWork()
	for _, item := range line {
		if w.at.job != nil && slices.Contains(ofConversation, item) {
			continue
		}
		text := ""
		var shorter, less []string
		switch item {
		case "project":
			text = w.project.Name
		case "engine":
			text, less = engine, names
		case "turn":
			text = w.state(w.at)
			if first, _, more := strings.Cut(text, ","); more { // how long it has waited
				less = append(less, first)
			}
			if strings.HasPrefix(text, "Waiting ") {
				less = append(less, "Waiting")
			}
		case "context":
			text = w.full
		case "limits":
			text, shorter = w.limitsNow()
		case "clock":
			text = w.now().Local().Format("15:04")
		case "workers":
			if n := len(w.atWorkNow()); n > 0 {
				text = numbered("", n) + " at work"
			}
		case "tokens":
			if n := w.tokens.TokensIn + w.tokens.TokensOut; n > 0 {
				text = grouped(n) + " tokens"
			}
		case "speed":
			if s := w.tokens.Took.Seconds(); s >= 1 && w.tokens.TokensOut > 0 {
				text = grouped(int(float64(w.tokens.TokensOut)/s+0.5)) + " tokens/s"
			}
		default:
			text = w.items[item]
		}
		if text != "" {
			parts = append(parts, screen.Part{Text: text, Shorter: shorter, Less: less, Main: item == "turn", Keep: item == "engine", Calm: item == "turn" && text == "Ready"})
		}
		if item == "engine" && permission.Name != "" {
			parts = append(parts, screen.Part{Text: permission.Name, Whole: true})
		}
		if item == "engine" && w.at.job == nil && w.paired() {
			parts = append(parts, w.secondPart())
		}
	}
	return parts
}

var leftOf = regexp.MustCompile(`^(.*?)(?: limit)? (\d+)% left$`)

// shorterLimits are shorter ways to say what is left of the limits, the longest
// first. What runs out first stands first, so that it is the last to go.
func shorterLimits(limits string) []string {
	type limit struct {
		name []string
		left int
	}
	var all []limit
	for _, one := range strings.Split(limits, between) {
		m := leftOf.FindStringSubmatch(one)
		if m == nil {
			return []string{} // other words: whole or not at all
		}
		left, _ := strconv.Atoi(m[2])
		all = append(all, limit{strings.Fields(m[1]), left})
	}
	slices.SortStableFunc(all, func(a, b limit) int { return cmp.Compare(a.left, b.left) })
	var ways []string
	said, before := "", []string(nil)
	for _, l := range all {
		// The name of the engine is said once.
		same := 0
		for same < len(l.name)-1 && same < len(before)-1 && l.name[same] == before[same] {
			same++
		}
		if said != "" {
			said += between
		}
		said += strings.Join(append(slices.Clone(l.name[same:]), strconv.Itoa(l.left)+"% left"), " ")
		ways, before = append(ways, said), l.name
	}
	slices.Reverse(ways)
	return ways
}

func (w *window) state(k *talk) string {
	if t := k.turn; t != nil && t.ended && k.beside != nil && !k.beside.turn.ended {
		k = k.beside // only that one still comes
	}
	switch t := k.turn; {
	case t == nil && w.busy:
		return "One moment"
	case t == nil:
		return "Ready"
	case w.leftOut(k) && !t.stopped:
		return stoppedWord
	case t.stopped || t.ending && !t.ended:
		return "Stopping"
	case k.asking() != nil:
		return "Waiting for your answer" + w.waited(k)
	case k.job != nil && k.job.paused:
		return "Paused"
	case k.rests():
		return "Waiting"
	case strings.HasPrefix(k.progress, "Waiting "): // for a limit, says the moving line
		return "Waiting"
	case k.progress != "" || k == w.main && w.setup != "":
		return "Getting ready"
	case w.awaits(k) != "":
		return w.awaits(k)
	default:
		return t.word(k, w.now())
	}
}

// waited is how long the oldest open question of a talk has waited, from a minute on.
func (w *window) waited(k *talk) string {
	open := k.openCards()
	if len(open) == 0 || open[0].at.IsZero() {
		return ""
	}
	minutes := int(w.now().Sub(open[0].at).Minutes())
	switch {
	case minutes < 1:
		return ""
	case minutes < 60:
		return ", " + strconv.Itoa(minutes) + " min"
	}
	return ", " + strconv.Itoa(minutes/60) + " h " + strconv.Itoa(minutes%60) + " min"
}

func (w *window) moving() screen.Moving { return w.movingOf(w.at) }

func (w *window) movingOf(k *talk) screen.Moving {
	t, line := k.turn, ""
	if k == w.at {
		line = w.progress()
	}
	if t != nil && t.ended && (k.beside != nil || k != w.at) {
		return screen.Moving{} // the other one can still come
	}
	if t == nil && line != "" {
		return screen.Moving{Word: line, Beat: w.beat, Still: w.still(), For: w.now().Sub(w.listingFrom)}
	}
	if t == nil || !t.stopped && (k.asking() != nil || k.rests()) {
		if t != nil && k.asking() == nil && k.rests() { // it stands still, and says why
			return screen.Moving{Reply: true, Word: cmp.Or(oneLine(k.job.standing), w.state(k)), Still: true}
		}
		return screen.Moving{}
	}
	if w.leftOut(k) && !t.stopped {
		return screen.Moving{Reply: true, Word: stoppedWord, Still: true}
	}
	m := screen.Moving{Reply: true, Word: w.state(k), Beat: w.beat, Still: w.still(), For: w.now().Sub(t.since) - t.rested}
	if line != "" {
		m.Word = line
	} else if t.hint != "" && !t.stopped {
		m.Word = t.hint
	} else if t.thinking {
		m.Thought = t.thought
	}
	if t.by != nil && (k.beside != nil || k != w.at) {
		m.Stop = w.stopButton(k)
	}
	return m
}
