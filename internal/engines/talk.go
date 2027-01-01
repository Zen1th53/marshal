package engines

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/adapters"
	"github.com/Zen1th53/marshal/internal/engines/limits"
	"github.com/Zen1th53/marshal/internal/engines/process"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// reach is how the head gets an adapter and starts it.
type reach struct {
	prepare func(ctx context.Context, engine, without string, say func(line string)) (*adapters.Launch, error)
	worked  func(engine, version string)
	start   session.Starter
	quiet   time.Duration // 0 for the usual one
	faster  int           // divides the pauses of the played engine; 0 leaves them
}

// open is one open conversation.
type open struct {
	talk *session.Session
	end  func() error
	who  key
}

// Connect gives this branch what it needs. It is called once, before the rest.
func (h *Head) Connect(n Needs) {
	h.needs = n
	if h.reach.prepare == nil {
		k := h.keeper()
		h.reach.prepare, h.reach.worked = k.Prepare, k.Worked
	}
	if h.reach.start == nil {
		h.reach.start = h.startProcess
	}
}

// Process is a running program that speaks ACP over its input and output. Stop ends it
// with everything that it started.
type Process interface {
	Input() io.WriteCloser
	Output() io.ReadCloser
	Stop() error
}

// StartWith puts another way to start the programs that speak ACP, so that a test
// outside this branch can play one. It is called once, before anything is opened; before
// or after Connect. The rest stays as it is: the engine's own program has to be found on
// the PATH, and for Claude Code and Codex Node.js and npm are still started to prepare the
// adapter. For Antigravity nothing else is started.
func (h *Head) StartWith(start func(program string, args []string, folder string, env []string) (Process, error)) {
	h.reach.start = func(program string, args []string, folder string, env []string) (session.Process, error) {
		p, err := start(program, args, folder, env)
		if err != nil {
			return nil, err
		}
		return p, nil
	}
}

func (h *Head) keeper() *adapters.Keeper {
	return &adapters.Keeper{Folder: h.needs.AdapterFolder, Env: os.Environ(),
		Run: func(ctx context.Context, program string, args []string, folder string, env []string, line func(string)) error {
			return process.Run(ctx, process.Order{Program: program, Args: args, Folder: folder, Env: env, Errors: true, Book: h.running()}, line)
		}}
}

func (h *Head) startProcess(program string, args []string, folder string, env []string) (session.Process, error) {
	p, err := process.Start(process.Order{Program: program, Args: args, Folder: folder, Env: env, Book: h.running()})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// running is the folder in which is written which programs of the engines run.
func (h *Head) running() string {
	if h.needs.AdapterFolder == "" {
		return ""
	}
	return filepath.Join(h.needs.AdapterFolder, ".running")
}

// EndLeftovers ends the programs of engines that a Marshal left behind which crashed or
// was killed, and returns how many there were. Those of another Marshal that runs are
// left alone. It can take some seconds; it is called once at the start, after Connect.
func (h *Head) EndLeftovers() int {
	if h.needs.AdapterFolder == "" {
		return 0
	}
	return process.EndLeft(h.running())
}

// OpenTelling starts an engine in a folder. The first time it installs the adapter,
// which can take minutes. The end of ctx gives up the opening; an open session does not
// depend on it. say is told what happens while an adapter is being
// installed or upgraded: one plain sentence at a time, each instead of the one
// before, and never two within two seconds. When nothing is installed it says
// nothing, or with Order.TellStart that the engine starts, which comes at once and
// waits for no other line. say can be nil and must return at once. It is called from other goroutines, but not
// any more once OpenTelling has returned.
func (h *Head) OpenTelling(ctx context.Context, o Order, say func(line string)) (Session, *Failure) {
	ctx, leave, ok := h.enter(ctx)
	if !ok {
		return "", closing()
	}
	defer leave()
	if say != nil {
		calm := &pace{say: say}
		if o.TellStart {
			calm.atOnce = starting(o.Engine)
		}
		defer calm.end()
		say = calm.line
	}
	came := h.comes(o.Engine)
	one, err := h.open(ctx, o, false, say)
	came()
	if err != nil {
		failed := h.failure(err, key{o.Engine, o.Account})
		if failed.Missing {
			failed.Text += " Choose another engine, or install this one."
		}
		return "", failed
	}
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		_ = one.end()
		return "", closing()
	}
	id := Session("session-" + rand.Text())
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

// open opens the engine of an order. With bare only its adapter is started, without a
// session.
func (h *Head) open(ctx context.Context, o Order, bare bool, say func(string)) (*open, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if h.reach.prepare == nil {
		return nil, &session.Problem{Text: "Marshal has no folder for its adapters."}
	}
	if info, err := os.Stat(o.Folder); err != nil || !info.IsDir() || !filepath.IsAbs(o.Folder) {
		return nil, &session.Problem{Text: "The project folder is not there."}
	}
	who, extra, err := h.whose(o.Engine, o.Account)
	if err != nil {
		return nil, err
	}
	order := session.Order{Life: h.life, Engine: o.Engine, Env: os.Environ(), Extra: extra, Commands: o.Env, Folder: o.Folder, Model: o.Model, Effort: o.Effort,
		Mode: o.Mode, Resume: o.Resume, Copy: o.Copy, Services: o.Services, Advises: o.Advises, ToolTitle: o.ToolTitle, Look: bare, Quiet: h.reach.quiet,
		SignedIn: func(in bool, a *session.Account) { h.signed(who, in, a) }}
	for _, a := range adapters.Table {
		if a.Engine == o.Engine {
			order.Download = a.Page
		}
	}
	for _, tool := range o.Tools {
		order.Servers = append(order.Servers, session.Server(tool))
	}
	if o.ModesChanged != nil {
		order.ModesChanged = func(m session.Modes) { o.ModesChanged(modes(m, true)) }
	}
	defer h.does(o.Engine)()
	var told atomic.Bool
	tell := func(line string) {
		told.Store(true)
		h.says(o.Engine, line)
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
	if o.TellStart && say != nil {
		say(starting(o.Engine)) // only here; the rest is for what is being installed
	}
	one, version, err := h.try(ctx, who, order, "", tell)
	var problem *session.Problem
	if errors.As(err, &problem) && problem.Adapter && ctx.Err() == nil {
		// The version before it may still be there.
		if older, _, again := h.try(ctx, who, order, version, tell); again == nil {
			return older, nil
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return one, err
}

// try opens a session with one version of the adapter, another one than without.
func (h *Head) try(ctx context.Context, who key, o session.Order, without string, tell func(string)) (_ *open, version string, err error) {
	reach := h.reachOf(o.Engine)
	launch, err := reach.prepare(ctx, o.Engine, without, tell)
	if err != nil {
		return nil, "", err
	}
	o.Program, o.Args, o.Extra = launch.Program, launch.Args, slices.Concat(o.Extra, launch.Env)
	talk, err := session.Open(ctx, o, reach.start)
	if err != nil {
		launch.Release()
		return nil, launch.Version, err
	}
	if !o.Look {
		h.reach.worked(o.Engine, launch.Version)
		// Advisers and earlier conversations can start in a mode of their own.
		if !o.Advises && o.Resume == "" {
			h.offers(who, o.Folder, talk.Modes())
		}
		h.told(who, o, talk)
	}
	release := sync.OnceFunc(launch.Release)
	return &open{who: who, talk: talk, end: func() error {
		defer release()
		return talk.Close()
	}}, launch.Version, nil
}

// starting is the same line as the adapters have after an installation.
func starting(engine string) string { return "Starting " + session.Title(engine) + "…" }

func closing() *Failure { return &Failure{Text: "Marshal is closing."} }

// failure puts why an opening failed into words.
func (h *Head) failure(err error, who key) *Failure {
	if errors.Is(err, context.Canceled) && h.life.Err() != nil {
		return closing()
	}
	return failure(err, who)
}

// button is nil without a page. With signIn it can also start the sign-in, where the
// engine has one that needs no terminal.
func button(label, page string, signIn bool, who key) *Button {
	if page == "" {
		return nil
	}
	b := &Button{Label: label, Page: page}
	if signIn && session.SignsIn(who.engine) {
		b.SignIn, b.Account = who.engine, who.account
	}
	return b
}

func reached(l session.Limit, who key) LimitReached {
	if !l.Reached {
		return LimitReached{}
	}
	return LimitReached{Reached: true, Engine: who.engine, Account: who.account, Model: !limits.Whole(l.Pool), Resets: l.Resets}
}

func failure(err error, who key) *Failure {
	var setup *adapters.Problem
	var problem *session.Problem
	switch {
	case errors.As(err, &setup):
		return &Failure{Text: setup.Text, Button: button(setup.Label, setup.Page, false, who), Missing: setup.Missing}
	case errors.As(err, &problem):
		return &Failure{Text: problem.Text, Uncertain: problem.Uncertain, Gone: problem.Gone,
			Button: button(problem.Label, problem.Page, problem.SignIn, who), AccountGone: problem == accountGone, Limit: reached(problem.Limit, who)}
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

// Chosen is the model and the effort that an open session is set to, by their IDs: also
// where nobody chose one and the engine took its own. "" is what it does not tell.
func (h *Head) Chosen(s Session) (model, effort string) {
	one := h.find(s)
	if one == nil {
		return "", ""
	}
	return one.talk.Current(session.Model), one.talk.Current(session.Effort)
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
	one.talk.Send(ctx, m.Text, files, m.Anew, func(e session.Event) {
		switch e.Kind {
		case session.Context:
			if !m.Context {
				return
			}
		case session.Todo, session.Retry, session.Quiet:
			if !m.Steps {
				return
			}
		case session.Waits:
			if !m.Waits {
				return
			}
		case session.Failed:
			if e.Limit.Reached {
				h.usedUp(one.who, e.Limit, e.Facts.ModelID)
				// Whoever hears of it looks at the figures next, so they come first. The
				// session is not asked from here, see its Send.
				go func() {
					if m.Waits && one.talk.TellsLimits() {
						q.put(Event{Kind: KindWaits, Waits: "A limit is reached. Reading how much is left…"})
					}
					h.askRefused(one)
					q.put(event(e, one.who))
				}()
				return
			}
		case session.Finished: // so there was room
			h.answers(one.who, e.Facts.ModelID)
		}
		q.put(event(e, one.who))
	})
	return out
}

// Add gives the engine a message while it answers another one; it takes it into account
// at its next step, and what it says to it comes in the same reply. A failure means
// the message was refused or unsent unless Uncertain is set. Antigravity does not take one.
func (h *Head) Add(ctx context.Context, s Session, m Message) *Failure {
	one := h.find(s)
	if one == nil {
		return &Failure{Text: notOpen}
	}
	var files []session.File
	for _, f := range m.Files {
		files = append(files, session.File(f))
	}
	if err := one.talk.Add(ctx, m.Text, files); err != nil {
		return failure(err, one.who)
	}
	return nil
}

func event(e session.Event, who key) Event {
	switch e.Kind {
	case session.Text:
		return Event{Kind: KindText, Text: e.Text}
	case session.Thinking:
		return Event{Kind: KindThinking, Thinking: Thinking{On: e.On, Text: e.Text}}
	case session.Activity:
		return Event{Kind: KindActivity, Activity: Activity{ID: e.ID, Command: e.Command, Code: e.Code, Title: e.Text, State: State(e.State), Took: e.Took,
			Output: e.Printed, Cut: e.Cut, Why: e.Why, Change: e.Change, Declined: e.Declined, Helper: e.Helper, Of: e.Of}}
	case session.Question:
		q := Question{ID: e.ID, About: e.About, Withdrawn: e.Withdrawn, Text: e.Text, Reason: e.Reason, Plan: e.Plan, Form: e.Form}
		for _, c := range e.Choices {
			q.Choices = append(q.Choices, Choice{ID: c.ID, Label: c.Name, No: c.No})
		}
		return Event{Kind: KindQuestion, Question: q}
	case session.Context:
		return Event{Kind: KindContext, Context: Context(e.Facts.Context)}
	case session.Todo:
		var steps []TodoStep
		for _, step := range e.Todos {
			steps = append(steps, TodoStep{Text: step.Text, State: State(step.State)})
		}
		return Event{Kind: KindTodo, Todo: steps}
	case session.Retry:
		return Event{Kind: KindRetry, Retry: e.Text}
	case session.Quiet:
		return Event{Kind: KindQuiet, Quiet: Quiet{Activity: e.ID, Title: e.Text, For: e.Took}}
	case session.Anew:
		return Event{Kind: KindAnew, Anew: e.Text}
	case session.Waits:
		return Event{Kind: KindWaits, Waits: e.Text}
	case session.Finished:
		return Event{Kind: KindFinished, Finished: Finished{
			Engine: e.Facts.Engine, Model: e.Facts.Model, TokensIn: e.Facts.In, TokensOut: e.Facts.Out, Duration: e.Facts.Took}}
	}
	return Event{Kind: KindFailed, Failed: Failed{Text: e.Text, Stopped: e.Stopped, Button: button(e.Label, e.Page, e.SignIn, who), Limit: reached(e.Limit, who),
		Engine: e.Facts.Engine, Model: e.Facts.Model, TokensIn: e.Facts.In, TokensOut: e.Facts.Out, Duration: e.Facts.Took}}
}

// Answer gives the engine the user's choice. question and choice are the IDs of
// an event KindQuestion.
func (h *Head) Answer(s Session, question, choice string) *Failure {
	one := h.find(s)
	if one == nil {
		return &Failure{Text: notOpen}
	}
	if err := one.talk.Answer(question, choice); err != nil {
		return failure(err, one.who)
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
	if one != nil {
		h.opening.Add(1)
		defer h.opening.Done()
	}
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

// ActiveHelpers counts the helpers reporting activity in all open sessions.
// Tool IDs are local to a reply. Release the head lock before asking each session.
func (h *Head) ActiveHelpers() int {
	h.mu.Lock()
	var sessions []*session.Session
	for _, one := range h.sessions {
		sessions = append(sessions, one.talk)
	}
	h.mu.Unlock()
	total := 0
	for _, s := range sessions {
		total += s.ActiveHelpers()
	}
	return total
}
