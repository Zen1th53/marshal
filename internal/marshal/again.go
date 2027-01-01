package marshal

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/project"
)

// Marshal starts itself anew, in the same program, when another folder is opened or a
// saved copy is brought back: everything is closed, and all branches are made and opened
// again. So nothing holds on to what was there before.

// program is what stays the same over such a start.
type program struct {
	ask       func(context.Context, *root, bool) (bool, error)
	confirmed string
	state     string // where everything is kept, or empty; see open
	port      int
	heads     func() *heads
	// show shows the windows until ctx ends or the user leaves. again says that this is
	// not the first start.
	show func(ctx context.Context, r *root, again bool) error
}

// opening is what one start opens.
type opening struct {
	folder string
	back   string // the folder to go back to when this one cannot be opened; "" for none
	again  bool
	notes  []string // sentences for the windows
	// previous names the page of the start before, so that a tab that slept meanwhile opens
	// itself again.
	previous string
	held     held // the project of the start before, when it is still open
}

// held is a project that a start hands to the next one, so that no other Marshal can open it
// between a restored copy and the start that reads it.
type held struct {
	project  *project.Project
	presence *project.Presence
}

// after is what is done between the end of one start and the next one.
type after struct {
	folder string // the project folder to open, or
	copy   string // the ID of the saved copy to bring back
}

// run returns when the user has left or ctx has ended.
func (p program) run(ctx context.Context) error {
	next := &opening{folder: "."}
	for {
		var err error
		if next, err = p.once(ctx, *next); next == nil {
			return err
		}
	}
}

// once is one start until its end. It returns the next one, or nil.
func (p program) once(ctx context.Context, o opening) (*opening, error) {
	r, err := p.openAfter(ctx, p.heads(), o)
	if err == errDeclined {
		if o.back == "" || ctx.Err() != nil {
			return nil, nil
		}
		return &opening{folder: o.back, again: true, previous: r.previous}, nil
	}
	if err != nil {
		if o.back == "" {
			return nil, err
		}
		return &opening{folder: o.back, again: true, previous: o.previous, notes: []string{"Marshal could not open the folder " + o.folder + ": " + err.Error()}}, nil
	}
	for _, sentence := range o.notes {
		r.before.tell(sentence)
	}
	shown, end := context.WithCancel(ctx)
	defer end()
	var then *after
	previous := ""
	heard := make(chan struct{})
	go func() {
		defer close(heard)
		select {
		case a := <-r.again:
			then, previous = &a, r.window.Restarting()
			r.answerFirst(shown)
			end()
		case <-r.quit:
			r.answerFirst(shown)
			end()
		case <-shown.Done():
		}
	}()
	last := false
	err = func() error {
		r.crashes.watch(r.install)
		defer r.crashes.stop()
		defer func() {
			end()
			<-heard
			if last = then == nil || ctx.Err() != nil; last {
				r.window.Closing() // the open pages say so; after a restart they open again
			}
			r.endAll()
		}()
		return p.show(shown, r, o.again)
	}()
	if !last && then.copy != "" {
		told, back := r.bringBack(then.copy)
		o := &opening{folder: r.opened.Folder, again: true, previous: previous, notes: []string{told}}
		if back {
			o.held = held{r.opened, r.here}
		} else { // the next start opens it anew, and that mends what was left half done
			r.here.Leave()
		}
		return o, nil
	}
	defer r.here.Leave()
	if last {
		return nil, err
	}
	r.keepBrowsers(then.folder)
	return &opening{folder: then.folder, back: r.opened.Folder, again: true, previous: previous}, nil
}

// browserKind and browserKey name the record by which a page that is open finds Marshal again.
const browserKind, browserKey = "web", "browsers"

// bringBack puts a saved copy in the place of what is kept now. Everything has ended, so
// nothing writes any more, and the project is still held. It returns what the user is told.
func (r *root) bringBack(id string) (told string, back bool) {
	browsers, known, _ := r.opened.Get(browserKind, browserKey)
	before, err := r.opened.RestoreCopy(id, r.staysForgotten()...)
	if known { // that of the copy is of another time
		_ = r.opened.Put(browsers)
	}
	more := ""
	if err == nil {
		if bad := r.conversation.BroughtBack(); bad != nil { // everything has ended, but this only saves
			more = " " + bad.Error()
		}
		if !r.lastForgotten().IsZero() {
			more += " What you have forgotten stays forgotten."
		}
	}
	switch {
	case err != nil:
		return "The saved copy was not brought back: " + err.Error() + ".", false
	case before.ID == "":
		return "The saved copy was brought back." + more, true
	}
	return "The saved copy was brought back. What was here before it is now a saved copy too." + more, true
}

// keepBrowsers lets the pages that are open find Marshal again in another project.
func (r *root) keepBrowsers(folder string) {
	browsers, known, _ := r.opened.Get(browserKind, browserKey)
	if to, err := r.project.Open(folder); err == nil && known {
		_ = to.Put(browsers)
	}
}

// answerFirst gives the page a moment for the answer to its press.
func (r *root) answerFirst(shown context.Context) {
	select {
	case <-time.After(300 * time.Millisecond):
	case <-shown.Done():
	}
}

// ending is what a window has asked for: only one end of this start is carried out.
type ending struct {
	mu    sync.Mutex
	asked string // what is said to everybody who asks after that
}

func (e *ending) ask(is string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.asked != "" {
		return errors.New(e.asked)
	}
	e.asked = is
	return nil
}

// takeBack lets a window ask again, after what was asked for could not be done.
func (e *ending) takeBack() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked = ""
}

// crashWatch is the record of a crash of this start. Removing Marshal has to end it first,
// because it is one of the files that go.
type crashWatch struct {
	mu  sync.Mutex
	end func()
}

func (c *crashWatch) watch(i *install.Head) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if end, err := i.WatchCrashes(); err == nil { // without it Marshal works all the same
		c.end = end
	}
}

func (c *crashWatch) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.end != nil {
		c.end()
		c.end = nil
	}
}

// gate counts what the windows have begun and what has not ended yet. Shut, it lets nothing
// begin: between the look that nothing runs and the end of Marshal no order may come in, because
// it would be cut off.
type gate struct {
	mu   sync.Mutex
	shut bool
	in   int
}

func (g *gate) enter() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.shut {
		return errors.New("Marshal is being removed. No new work can start.")
	}
	g.in++
	return nil
}

func (g *gate) leave() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.in--
}

func (g *gate) busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.in > 0
}

func (g *gate) closed() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.shut
}

// close is refused while anything is inside.
func (g *gate) close() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.shut = g.in == 0
	return g.shut
}

func (g *gate) open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.shut = false
}

var errStillRuns = errors.New("Something still runs in this Marshal. Wait for its end or stop it, then press again.")

// uninstall takes Marshal off this computer after the user's click, and then ends it. The
// projects stay as they are. Nothing is removed while anything runs, here or in another
// project: the program would go away under it. From before that look on, both windows take no
// new order, until the end or until the removal is refused.
func (r *root) uninstall() error {
	if err := r.ending.ask("Marshal is being removed."); err != nil {
		return err
	}
	if err := r.removeAlone(); err != nil {
		r.ending.takeBack()
		return err
	}
	close(r.quit)
	return nil
}

func (r *root) removeAlone() error {
	if err := r.merges.begin(); err != nil { // the end of Marshal waits until this is done
		return err
	}
	defer r.merges.run.Done()
	if r.atWork() || !r.window.Removing() {
		return errStillRuns
	}
	if !r.gate.close() {
		r.window.RemovalFailed()
		return errStillRuns
	}
	r.removals.tell()
	if err := r.removeNow(); err != nil {
		r.gate.open()
		r.removals.tell()
		r.window.RemovalFailed()
		return err
	}
	r.window.Removed()
	return nil
}

func (r *root) removeNow() error {
	if r.atWork() || r.replies() {
		return errStillRuns
	}
	all, err := r.opened.Running()
	if err != nil {
		return errors.New("Marshal could not see whether it is open in another project too, so nothing was removed.")
	}
	for _, m := range all {
		if !m.Self {
			return errors.New("Marshal is open in " + m.Name + " too. Close it there first.")
		}
	}
	r.crashes.stop()
	if err := r.remove(); err != nil {
		r.crashes.watch(r.install)
		return err
	}
	return nil
}

// replies says whether a reply runs in any conversation, or a message waits that goes out by
// itself. It asks the conversations: their news of a reply that has just begun comes later.
func (r *root) replies() bool {
	all, err := r.conversation.Conversations()
	if err != nil {
		return true
	}
	ctx, end := context.WithCancel(r.life)
	defer end()
	for _, c := range all {
		if waits, err := r.conversation.Waiting(c.ID); err != nil || slices.ContainsFunc(waits, func(w conversation.Waiting) bool { return !w.Held }) {
			return true
		}
		if _, runs := r.conversation.Follow(ctx, c.ID); runs {
			return true
		}
	}
	return false
}

// leave ends Marshal as Quit in the terminal window does. It returns at once. When the next
// start was asked for already, that one comes and can be closed.
func (r *root) leave() {
	if r.ending.ask("Marshal is being closed.") == nil {
		close(r.quit)
	}
}

// startAgain asks for the next start. It returns at once.
func (r *root) startAgain(a after) error {
	if r.atWork() {
		return errStillRuns
	}
	if err := r.ending.ask("Marshal starts anew already."); err != nil {
		return err
	}
	r.again <- a // it has room for the one
	return nil
}

// atWork says that a reply, a job, a merge or the drawing of the map runs, whichever window
// or chat began it.
func (r *root) atWork() bool {
	r.heard.mu.Lock()
	replies := len(r.heard.running)
	r.heard.mu.Unlock()
	return replies > 0 || r.gate.busy() || len(r.work.Jobs()) > 0
}

func (r *root) openFolder(folder string) error {
	if was, ask := r.movedFrom(); ask && was.Folder == folder {
		return r.joinMoved()
	}
	to, err := r.project.Open(folder)
	switch {
	case err != nil:
		return err
	case to.Folder == r.opened.Folder:
		return errors.New("Marshal works in this folder already.")
	case to.ID == r.opened.ID: // it was renamed or moved while it is open here
		return r.startAgain(after{folder: to.Folder})
	}
	if err := alreadyOpen(to); err != nil {
		return err
	}
	return r.startAgain(after{folder: to.Folder})
}

// movedFrom is the folder that is gone and may be this project, before it was moved to another
// disk. It is asked about until the user has answered.
func (r *root) movedFrom() (was project.Recent, ask bool) {
	was, ask, err := r.project.MaybeMoved(r.opened)
	return was, ask && err == nil
}

const movedFolder = "moved-folder"

// askMoved asks in the terminal whether this project was in another folder before; the page asks
// that itself, with a button for each answer. The no is also to put the question away.
func (r *root) askMoved() {
	if was, ask := r.movedFrom(); ask {
		r.before.say(notice{id: movedFolder, text: "Is this the project that was at " + was.Folder + "? If it is, press Yes, it is this project on Marshal's page. " +
			"Its conversations and memories are here then. If it is not, close this question."})
	}
}

// joinMoved is that yes. What this project has kept until now is saved as a copy first.
func (r *root) joinMoved() error {
	if r.atWork() {
		return errStillRuns
	}
	if err := r.project.AnswerMoved(r.opened, true, inACopy...); err != nil {
		return err
	}
	return r.startAgain(after{folder: r.opened.Folder})
}

// answerMoved is the click on the page.
func (r *root) answerMoved(yes bool) error {
	if yes {
		return r.joinMoved()
	}
	if err := r.project.AnswerMoved(r.opened, false); err != nil {
		return err
	}
	r.before.putAway(movedFolder, false)
	return nil
}

// folders are those that were open before. One that was moved here stands there as that.
func (r *root) folders() ([]project.Recent, error) {
	all, err := r.project.Recent()
	if was, ask := r.movedFrom(); ask {
		for i := range all {
			if all[i].Folder == was.Folder {
				all[i].Name += " (this project, before it was moved)"
			}
		}
	}
	return all, err
}

// putAway is the click that closes a notice.
func (r *root) putAway(id string, inTerminal bool) {
	if id == movedFolder {
		_ = r.project.AnswerMoved(r.opened, false) // else it is asked again at the next start
	}
	r.before.putAway(id, inTerminal)
}

func (r *root) restoreCopy(id string) error {
	if err := r.opened.CheckCopy(id); err != nil {
		return err
	}
	return r.startAgain(after{copy: id})
}

// alreadyOpen is an error when another Marshal has this project open.
func alreadyOpen(p *project.Project) error {
	all, err := p.Running()
	if slices.ContainsFunc(all, func(m project.Running) bool { return m.Same && !m.Self }) {
		return errors.New("Another Marshal has this project open. Close it first.")
	}
	return err
}

// openedElsewhere refuses a second start in a project. link opens the page of the Marshal
// that has it, or is empty.
type openedElsewhere struct{ link string }

func (*openedElsewhere) Error() string {
	return "Marshal is already open in this folder, in another window or terminal."
}

// whyNotOpened names the Marshal that has the project, when that is the reason.
func (r *root) whyNotOpened(err error) error {
	if !errors.Is(err, project.ErrOpenElsewhere) {
		return err
	}
	link := ""
	if r.opened != nil {
		if beside, err := r.project.Open(r.opened.Folder); err == nil { // the one that was refused writes nothing any more
			link, _ = r.web.LinkOfRunning(r.life, browsersOf(beside))
		}
	}
	return &openedElsewhere{link}
}

// startsAnew is what the page says until it is no longer connected.
const startsAnew = "Marshal starts anew now. This page opens again by itself."
