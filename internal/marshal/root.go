package marshal

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/web"
)

// root is the running program: the heads, the open project and the Web window.
type root struct {
	*heads
	askedTrust bool
	place      string // where everything of this user is kept
	opened     *project.Project
	mapped     *architecture.Project // nil when this folder cannot have a map
	window     *web.Window
	before     earlier           // what an earlier Marshal left here
	talks      talks             // the engine sessions of the conversations
	next       nextNew           // what was chosen for the next new conversation
	firsts     atomic.Int32      // how many replies to a first message run
	taking     sync.Mutex        // held while a first message takes the engine that waits, and while one is opened that no reply asked for
	heard      turnNews          // what the conversations tell without a window
	quiet      time.Duration     // an engine that says nothing for so long is told of
	computer   computer          // the last reading of this computer
	here       *project.Presence // holds the project, so that no other Marshal opens it
	life       context.Context   // ends when the root closes
	end        context.CancelFunc
	cleaning   cleaning       // of the saved copies
	beside     sync.WaitGroup // what is done beside the turns, and ends with life
	joining    sync.Map       // the runs that a click connects now
	marks      sync.Mutex     // one look at the user's folder at a time
	gate       gate           // counts what the windows have begun, and lets nothing begin while Marshal is being removed
	removals   moved          // tells the terminal window when a removal begins or was refused
	again      chan after     // what is to be done for the next start; see again.go
	quit       chan struct{}  // closed when a window closes Marshal
	ending     ending         // whether that, or the next start, was asked for
	remove     func() error   // takes the program away; the tests have their own
	crashes    crashWatch
	merges     deliveries
	places     newPlaces
	forgot     forgetting
	asked      asking // the question to all engines that is under way
	begun      begunInTerminal
	onPage     given    // the clicks there, for the terminal
	inTerminal given    // and the other way round
	clicking   sync.Map // a lock for each question that was clicked
	held       heldUp
	moved      moved // the terminal changed how an engine stands or what a limit has left
	branches   branches
	orders     placeOrders
	closing    atomic.Bool
	previous   string // names the page session of the start before this one, or empty; see again.go
}

// openAfter opens the project of o, connects the branches and serves the Web window. state is
// where everything is kept, or empty for the project branch's own place. Nothing is
// connected before the project is held by this Marshal alone.
func (p program) openAfter(ctx context.Context, h *heads, o opening) (*root, error) {
	state, port := p.state, p.port
	r := &root{heads: h, previous: o.previous, talks: newTalks(), again: make(chan after, 1), quit: make(chan struct{}), computer: computer{there: make(chan struct{})}, quiet: 20 * time.Second}
	if state != "" {
		h.project.KeepIn(state)
	}
	var err error
	if r.place, err = h.project.Place(); err != nil {
		return nil, err
	}
	if !o.again {
		if err := h.project.ImportTrust(); err != nil {
			return nil, err
		}
	}
	r.life, r.end = context.WithCancel(context.Background())
	if r.opened, r.here = o.held.project, o.held.presence; r.here == nil {
		if r.opened, err = h.project.Open(o.folder); err == nil {
			r.here, err = r.opened.Enter()
		}
		if err != nil {
			defer r.end()
			return nil, r.whyNotOpened(err)
		}
	}
	yes, err := h.project.Admit(r.opened, func() (bool, error) {
		if !o.again && p.confirmed == r.opened.Folder {
			return true, nil
		}
		return p.ask(ctx, r, o.again)
	})
	if err != nil || !yes || ctx.Err() != nil {
		if err == nil {
			err = errDeclined
		}
		if o.back != "" && ctx.Err() == nil {
			r.keepBrowsers(o.back)
		}
		r.here.Leave()
		r.end()
		return r, err
	}
	r.before.records = r.opened
	r.readPlaceOrders()
	r.readForgetting()
	r.remove = h.install.Uninstall
	h.engines.Connect(engines.Needs{
		AdapterFolder: filepath.Join(r.place, "adapters"),
		Progress:      func(_, line string) { h.terminal.Progress(line) },
	})
	h.settings.Connect(r.needsOfSettings())
	h.memory.Connect(r.needsOfMemory())
	if r.mapped, err = r.openMap(); err != nil { // everything else works without a map
		r.note("map", "The map of this project is not available: "+err.Error())
	}
	r.openTree()
	h.work.ClearLeft() // before it makes folders of its own
	h.work.Connect(r.needsOfWork(state))
	h.install.Connect(r.needsOfInstall())
	h.conversation.Connect(r.needsOfConversation())
	r.branches.connected()
	r.lookAtTree(nil)
	r.followTurns()
	r.beside.Go(r.followModes)
	r.before.over, r.before.left = make(chan struct{}), make(chan struct{})
	r.tellKept()
	r.askMoved()
	r.tellWithheld()
	go r.readEarlier() // it can take a while, and only the windows' notices wait for it
	if r.window, err = h.web.Serve(port, r.needsOfWeb()); err != nil {
		r.close()
		return nil, err
	}
	r.cleanCopies(false)                           // what the last end cut off, or could not be done then
	r.beside.Go(func() { r.work.ResumeReviews() }) // those that the last end of Marshal cut off
	return r, nil
}

// close ends everything and lets another Marshal have the project.
func (r *root) close() {
	r.endAll()
	r.here.Leave()
}

// closingWork includes orders which have no run to mark as cut off yet.
func (r *root) closingWork() {
	r.closing.Store(true)
	r.work.Closing()
}

// endAll stops the windows first, then the workers and the turns, then the engines. The
// project is still held afterwards.
func (r *root) endAll() {
	r.closingWork() // what the windows had started is not stopped by the user
	r.end()
	r.merges.close() // a merge that began comes to its end, and says where the user's changes are
	if r.window != nil {
		r.window.Close()
	}
	r.work.Close()
	r.conversation.Close()
	if r.heard.over != nil {
		<-r.heard.over // its last lines are in the journal
	}
	r.beside.Wait()
	r.engines.Stop()
	if r.before.left != nil {
		<-r.before.left // it writes into the project
	}
	if r.mapped != nil {
		_ = r.mapped.Close()
	}
}

// take gives a message of either window to the conversation branch and notes in
// the journal how the turn went.
func (r *root) take(ctx context.Context, m conversation.Message) <-chan conversation.Event {
	m, err := r.goingOn(m)
	if err == nil {
		err = r.gate.enter()
	}
	if err != nil {
		out := make(chan conversation.Event, 1)
		out <- conversation.Event{Kind: conversation.Failed, Text: err.Error()}
		close(out)
		return out
	}
	r.leadChosen(m.Conversation, leadOf(m))
	r.makes(m.About)
	if m.Conversation == "" { // it takes the engine that waits
		r.next.forget()
		r.taking.Lock()
		r.firsts.Add(1)
	}
	in, out := r.conversation.Take(ctx, m), make(chan conversation.Event)
	if m.Conversation == "" {
		r.taking.Unlock()
	}
	go func() {
		defer close(out)
		defer r.gate.leave()
		if m.Conversation == "" {
			defer r.firsts.Add(-1)
		}
		started := false
		for e := range in {
			if !started {
				started = true
				r.noteTurn(m.Engine)
			}
			switch e.Kind {
			case conversation.Finished:
				r.noteEnd(e.Stopped, e.EndedByMarshal, "", e.Facts.Duration)
			case conversation.Failed:
				r.noteEnd(false, false, e.Text, 0)
			}
			out <- e
		}
	}()
	return out
}

// leading is the engine for a message when nobody chose one.
func (r *root) leading() string {
	all := r.usable()
	for _, e := range all {
		if e.Leads {
			return e.Name
		}
	}
	for _, e := range all { // the one that would lead is switched off
		if e.Found && e.SignIn != engines.SignedOut {
			return e.Name
		}
	}
	return ""
}

// offer is an engine that can be used, with its models.
type offer struct {
	engine engines.Engine
	models engines.Models
}

// offers asks every engine on this computer for its models. One that does not
// answer is left out; the error is the first failure when none answers. The
// engine a new conversation starts with comes first, and what the settings say
// about its model and effort takes the place of what is usual there.
func (r *root) offers(ctx context.Context) ([]offer, error) {
	var found []engines.Engine
	for _, e := range r.usable() {
		if e.Found {
			found = append(found, e)
		}
	}
	models, failures := make([]engines.Models, len(found)), make([]*engines.Failure, len(found))
	accounts := r.accounts()
	var asked sync.WaitGroup
	for i, e := range found {
		asked.Go(func() { models[i], failures[i] = r.engines.ModelsOf(ctx, e.Name, accounts[e.Name]) })
	}
	asked.Wait()
	now := r.engines.Engines() // while they were asked, they told their permission modes too
	var all []offer
	for i, e := range found {
		if at := slices.IndexFunc(now, func(n engines.Engine) bool { return n.Name == e.Name }); at >= 0 {
			e = now[at]
		}
		if failures[i] == nil {
			all = append(all, offer{e, models[i]})
		}
	}
	if len(all) == 0 {
		if len(failures) > 0 {
			return nil, failed(failures[0])
		}
		return nil, errors.New("No engine that Marshal can use is installed on this computer.")
	}
	r.asChosen(all) // only now: the lists have told who is signed in
	r.work.LearnNames()
	return all, nil
}

// asChosen puts the engine of a new conversation first, with the model and the effort of
// the settings as its usual ones.
func (r *root) asChosen(all []offer) {
	start := r.start()
	first(all, r.leading())
	first(all, start.Engine)
	if one := &all[0]; one.engine.Name == start.Engine {
		one.models.Usual = cmp.Or(start.Model, one.models.Usual)
		one.models.List = slices.Clone(one.models.List)
		for i := range one.models.List {
			if m := &one.models.List[i]; m.ID == start.Model {
				m.UsualEffort = cmp.Or(start.Effort, m.UsualEffort)
			}
		}
	}
}

// asking is one round of offers beside the windows. It needs mu.
type asking struct {
	mu    sync.Mutex
	done  chan struct{} // nil while nobody is asked
	all   []offer
	err   error
	ended time.Time // when all and err came; zero once a window has them
	old   bool      // something changed while they were asked, so that they are asked again
}

// anew sees to it that no window gets an answer from before a sign-in or a changed setting.
func (a *asking) anew() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.old, a.ended = a.done != nil, time.Time{}
}

// offersSoon is offers for a window that does not wait: while the engines are still
// asked, it returns them with the models that are known already, some only by their names,
// and coming is true.
func (r *root) offersSoon(ctx context.Context) (all []offer, coming bool, err error) {
	a := &r.asked
	a.mu.Lock()
	if a.done == nil && time.Since(a.ended) > 5*time.Second { // an older answer is not given any more
		done := make(chan struct{})
		a.done = done
		r.beside.Go(func() {
			for {
				all, err := r.offers(r.life)
				a.mu.Lock()
				if a.old { // what was read is read at once this time
					a.old = false
					a.mu.Unlock()
					continue
				}
				a.all, a.err, a.ended, a.done = all, err, time.Now(), nil
				a.mu.Unlock()
				close(done)
				return
			}
		})
	}
	done := a.done
	a.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(300 * time.Millisecond):
			accounts := r.accounts()
			for _, e := range r.usable() {
				if e.Found {
					all = append(all, offer{e, r.engines.Known(e.Name, accounts[e.Name])})
				}
			}
			if len(all) > 0 {
				r.asChosen(all)
			}
			return all, true, nil
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ended = time.Time{}
	return a.all, false, a.err
}

// first moves the engine of that name to the front, if it is there.
func first(all []offer, name string) {
	slices.SortStableFunc(all, func(a, b offer) int {
		switch {
		case a.engine.Name == name && b.engine.Name != name:
			return -1
		case b.engine.Name == name && a.engine.Name != name:
			return 1
		}
		return 0
	})
}

// convert converts a list one by one.
func convert[A, B any](all []A, one func(A) B) []B {
	var out []B
	for _, a := range all {
		out = append(out, one(a))
	}
	return out
}

// relay converts a stream event by event. Its reader reads to the end.
func relay[A, B any](in <-chan A, one func(A) B) <-chan B {
	out := make(chan B)
	go func() {
		defer close(out)
		for a := range in {
			out <- one(a)
		}
	}()
	return out
}

// some is relayUntil for a reader who gets only what one says true for.
func some[A, B any](ctx context.Context, in <-chan A, one func(A) (B, bool)) <-chan B {
	out := make(chan B)
	go func() {
		defer close(out)
		for a := range in {
			b, is := one(a)
			if !is {
				continue
			}
			select {
			case out <- b:
			case <-ctx.Done():
				for range in { // the sender ends with ctx as well
				}
				return
			}
		}
	}()
	return out
}

// relayUntil is relay for a reader that may leave by ending ctx.
func relayUntil[A, B any](ctx context.Context, in <-chan A, one func(A) B) <-chan B {
	return some(ctx, in, func(a A) (B, bool) { return one(a), true })
}
