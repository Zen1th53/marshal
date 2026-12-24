package engines

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/engines/adapters"
	"github.com/Zen1th53/marshal/internal/engines/process"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// reach is how the head gets an adapter and starts it.
type reach struct {
	prepare func(ctx context.Context, engine, without string, say func(line string)) (*adapters.Launch, error)
	worked  func(engine, version string)
	start   session.Starter
}

// open is one open conversation.
type open struct {
	talk   *session.Session
	end    func() error
	engine string
}

// Connect gives this branch what it needs. It is called once, before the rest.
func (h *Head) Connect(n Needs) {
	h.needs = n
	if h.reach.start == nil {
		k := h.keeper()
		h.reach = reach{prepare: k.Prepare, worked: k.Worked, start: startProcess}
	}
}

func (h *Head) keeper() *adapters.Keeper {
	return &adapters.Keeper{Folder: h.needs.AdapterFolder, Env: os.Environ(),
		Run: func(ctx context.Context, program string, args []string, folder string, env []string, line func(string)) error {
			return process.Run(ctx, process.Order{Program: program, Args: args, Folder: folder, Env: env, Errors: true}, line)
		}}
}

func startProcess(program string, args []string, folder string, env []string) (session.Process, error) {
	p, err := process.Start(process.Order{Program: program, Args: args, Folder: folder, Env: env})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// Open starts an engine in a folder. The first time it installs the adapter,
// which can take minutes; see Needs.Progress. The end of ctx gives up the
// opening; an open session does not depend on it.
func (h *Head) Open(ctx context.Context, o Order) (Session, *Failure) {
	return h.OpenTelling(ctx, o, nil)
}

// OpenTelling is Open, and tells say what happens while an adapter is being
// installed or upgraded: one plain sentence at a time, each instead of the one
// before, and never two within two seconds. When nothing is installed it says
// nothing. say must return at once. It is called from other goroutines, but not
// any more once OpenTelling has returned.
func (h *Head) OpenTelling(ctx context.Context, o Order, say func(line string)) (Session, *Failure) {
	ctx, leave, ok := h.enter(ctx)
	if !ok {
		return "", closing()
	}
	defer leave()
	if say != nil {
		calm := &pace{say: say}
		defer calm.end()
		say = calm.line
	}
	one, err := h.open(ctx, o, say)
	if err != nil {
		return "", h.failure(err)
	}
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		_ = one.end()
		return "", closing()
	}
	h.last++
	id := Session("session-" + strconv.Itoa(h.last))
	if h.sessions == nil {
		h.sessions = map[Session]*open{}
	}
	h.sessions[id] = one
	h.mu.Unlock()
	return id, nil
}

// enter lets something be opened that Stop ends and waits for. It reports false
// when Marshal is closing.
func (h *Head) enter(ctx context.Context) (_ context.Context, leave func(), ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return nil, nil, false
	}
	h.opening.Add(1)
	ctx, cancel := context.WithCancel(ctx)
	apart := context.AfterFunc(h.life, cancel)
	return ctx, func() {
		apart()
		cancel()
		h.opening.Done()
	}, true
}

func (h *Head) open(ctx context.Context, o Order, say func(string)) (*open, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if h.reach.start == nil {
		return nil, &session.Problem{Text: "Marshal has no folder for its adapters."}
	}
	if info, err := os.Stat(o.Folder); err != nil || !info.IsDir() || !filepath.IsAbs(o.Folder) {
		return nil, &session.Problem{Text: "The project folder is not there."}
	}
	var told atomic.Bool
	tell := func(line string) {
		told.Store(true)
		if h.needs.Progress != nil {
			h.needs.Progress(o.Engine, line)
		}
		if say != nil {
			say(line)
		}
	}
	defer func() {
		if told.Load() && h.needs.Progress != nil {
			h.needs.Progress(o.Engine, "")
		}
	}()
	one, version, err := h.try(ctx, o, "", tell)
	var problem *session.Problem
	if errors.As(err, &problem) && problem.Adapter {
		// The version before it may still be there.
		if older, _, again := h.try(ctx, o, version, tell); again == nil {
			return older, nil
		}
	}
	return one, err
}

// try opens a session with one version of the adapter, another one than without.
func (h *Head) try(ctx context.Context, o Order, without string, tell func(string)) (_ *open, version string, err error) {
	launch, err := h.reach.prepare(ctx, o.Engine, without, tell)
	if err != nil {
		return nil, "", err
	}
	var servers []session.Server
	for _, tool := range o.Tools {
		servers = append(servers, session.Server(tool))
	}
	var changed func(session.Modes)
	if o.ModesChanged != nil {
		changed = func(m session.Modes) { o.ModesChanged(modes(m, true)) }
	}
	talk, err := session.Open(ctx, session.Order{
		Engine: o.Engine, Program: launch.Program, Args: launch.Args, Env: os.Environ(), Extra: launch.Env,
		Folder: o.Folder, Model: o.Model, Effort: o.Effort, Instructions: o.Instructions, Servers: servers, Mode: o.Mode,
		SignedIn: func(in bool) { h.signed(o.Engine, in) }, ModesChanged: changed,
	}, h.reach.start)
	if err != nil {
		launch.Release()
		return nil, launch.Version, err
	}
	h.reach.worked(o.Engine, launch.Version)
	h.offers(o, talk.Modes())
	release := sync.OnceFunc(launch.Release)
	return &open{engine: o.Engine, talk: talk, end: func() error {
		defer release()
		return talk.Close()
	}}, launch.Version, nil
}

func (h *Head) signed(engine string, in bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.signIn == nil {
		h.signIn = map[string]SignIn{}
	}
	h.signIn[engine] = SignedOut
	if in {
		h.signIn[engine] = SignedIn
	}
}

func closing() *Failure { return &Failure{Text: "Marshal is closing."} }

// failure puts why an opening failed into words.
func (h *Head) failure(err error) *Failure {
	if errors.Is(err, context.Canceled) && h.life.Err() != nil {
		return closing()
	}
	return failure(err)
}

func button(label, page string) *Button {
	if page == "" {
		return nil
	}
	return &Button{Label: label, Page: page}
}

func failure(err error) *Failure {
	var setup *adapters.Problem
	var problem *session.Problem
	switch {
	case errors.As(err, &setup):
		return &Failure{Text: setup.Text, Button: button(setup.Label, setup.Page)}
	case errors.As(err, &problem):
		return &Failure{Text: problem.Text, Button: button(problem.Label, problem.Page)}
	case errors.Is(err, context.Canceled):
		return &Failure{Text: "You stopped the opening of the engine."}
	}
	return &Failure{Text: "The engine did not open in time."}
}

func (h *Head) find(s Session) *open {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessions[s]
}

// Alive reports whether a session can still take a message. One that is not
// alive any more is closed with Close and opened anew.
func (h *Head) Alive(s Session) bool {
	one := h.find(s)
	return one != nil && one.talk.Alive()
}

// Notes are plain sentences for the user about what an open session goes without,
// such as the tools of a server that is not there. Mostly there are none.
func (h *Head) Notes(s Session) []string {
	if one := h.find(s); one != nil {
		return one.talk.Notes()
	}
	return nil
}

// Now is what is known about an open session at this moment: the model that it
// uses, with its ID and Name, and how full its context is.
func (h *Head) Now(s Session) (Model, Context) {
	one := h.find(s)
	if one == nil {
		return Model{}, Context{}
	}
	facts := one.talk.Facts()
	return Model{ID: facts.ModelID, Name: facts.Model}, Context(facts.Context)
}

const notOpen = "This conversation with the engine is not open."

// Send gives the engine a message and returns its reply. The channel is closed
// after the last event, which is KindFinished or KindFailed. The end of ctx stops
// the reply. A session gives one reply at a time.
func (h *Head) Send(ctx context.Context, s Session, m Message) <-chan Event {
	out, q := make(chan Event), newQueue()
	go q.pass(ctx, out)
	one := h.find(s)
	if one == nil {
		q.put(Event{Kind: KindFailed, Failed: Failed{Text: notOpen}})
		return out
	}
	var files []session.File
	for _, f := range m.Files {
		files = append(files, session.File(f))
	}
	one.talk.Send(ctx, m.Text, files, func(e session.Event) {
		if e.Kind != session.Context || m.Context {
			q.put(event(e))
		}
	})
	return out
}

func event(e session.Event) Event {
	switch e.Kind {
	case session.Text:
		return Event{Kind: KindText, Text: e.Text}
	case session.Thinking:
		return Event{Kind: KindThinking, Thinking: Thinking{On: e.On, Text: e.Text}}
	case session.Activity:
		return Event{Kind: KindActivity, Activity: Activity{ID: e.ID, Title: e.Text, State: State(e.State), Took: e.Took}}
	case session.Question:
		q := Question{ID: e.ID, Text: e.Text}
		for _, c := range e.Choices {
			q.Choices = append(q.Choices, Choice{ID: c.ID, Label: c.Name, No: c.No})
		}
		return Event{Kind: KindQuestion, Question: q}
	case session.Context:
		return Event{Kind: KindContext, Context: Context(e.Facts.Context)}
	case session.Finished:
		return Event{Kind: KindFinished, Finished: Finished{Context: Context(e.Facts.Context),
			Engine: e.Facts.Engine, Model: e.Facts.Model, ModelID: e.Facts.ModelID, TokensIn: e.Facts.In, TokensOut: e.Facts.Out, Duration: e.Facts.Took}}
	}
	return Event{Kind: KindFailed, Failed: Failed{Text: e.Text, Stopped: e.Stopped, Button: button(e.Label, e.Page),
		Engine: e.Facts.Engine, Model: e.Facts.Model, ModelID: e.Facts.ModelID}}
}

// Answer gives the engine the user's choice. question and choice are the IDs of
// an event KindQuestion.
func (h *Head) Answer(s Session, question, choice string) *Failure {
	one := h.find(s)
	if one == nil {
		return &Failure{Text: notOpen}
	}
	if err := one.talk.Answer(question, choice); err != nil {
		return failure(err)
	}
	return nil
}

// Cancel stops the running reply, which then ends with KindFailed and Stopped.
// Without one it does nothing.
func (h *Head) Cancel(s Session) {
	if one := h.find(s); one != nil {
		one.talk.Cancel()
	}
}

// Close ends a session with every process of it. It can take some seconds.
func (h *Head) Close(s Session) *Failure {
	h.mu.Lock()
	one := h.sessions[s]
	delete(h.sessions, s)
	h.mu.Unlock()
	if one != nil && one.end() != nil {
		return &Failure{Text: "A program of the engine did not end."}
	}
	return nil
}

// Stop closes every session, and ends what is still being opened, a list of models
// too, and waits for the end of their processes. It is called once, when
// Marshal ends.
func (h *Head) Stop() {
	h.mu.Lock()
	h.stopped = true
	sessions := h.sessions
	h.sessions = nil
	h.mu.Unlock()
	h.endLife()
	var all sync.WaitGroup
	for _, one := range sessions {
		all.Go(func() { _ = one.end() })
	}
	all.Wait()
	h.opening.Wait()
}
