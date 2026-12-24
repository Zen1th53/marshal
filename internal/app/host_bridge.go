package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/acpadapter"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/usage"
)

// This file opens a conversation over the ACP adapter of its provider. In the
// governed edition Marshal's own connection takes over when the adapter cannot be
// used, see host_direct_default.go. The choice is made at each start of a
// provider process, never while one runs.

// hostBridge takes the conversations of one provider to its ACP adapter.
type hostBridge struct {
	// convert turns a launch, as the client gave it, into one for the adapter.
	// It is asked before anything is downloaded. An error says what cannot be
	// carried over, see notCarried; the conversation then does not start. What
	// the table's prepare and open add, such as the rules against commands as
	// root, is not in the launch: convert adds its own form of it or returns an
	// error.
	convert func(HostLaunch) (bridgedLaunch, error)
	// sharesSessions: each of the two connections opens the sessions of the other.
	// Set it only where that is proved. Without it, a conversation that changes
	// its connection is told again from Marshal's own record. Only the governed
	// edition reads it.
	sharesSessions bool
	// anyVersion, when set, picks the errors of a start that every version of the
	// adapter would give, such as a rule of the owner's company. The version is
	// then not marked as one that fails, and no other one is tried.
	anyVersion func(error) bool
}

// bridgedLaunch is a launch for the adapter.
type bridgedLaunch struct {
	// Open builds the driver. The opener passes the adapter's program, its
	// arguments and the folder in Session.
	Open func(chattransport.DriverOptions) (chattransport.SessionDriver, error)
	// Env is the whole environment, without what the adapter itself needs. nil
	// means that of the launch.
	Env []string
	// Choices are the model, level and mode that the launch names. The owner's
	// own choices in the conversation come before them.
	Choices []chattransport.Choice
	// OwnTools are the full names of Marshal's own tools, as the adapter's
	// permission requests name them. Marshal says yes to them by itself.
	OwnTools []string
	// Notices are whole lines for the owner about what is different over the adapter.
	Notices []string
}

// notCarried is the error of convert for a setting that the adapter cannot take.
// setting is in the owner's words, as in "the option --add-dir".
func notCarried(setting string) error {
	return fmt.Errorf("%s %w", setting, errNotCarried)
}

var errNotCarried = errors.New("cannot be used over the ACP adapter")

var hostBridges = map[string]hostBridge{}

// registerHostBridge is called from an init function in the provider's own file.
// The table says in which conversations the bridge is used.
func registerHostBridge(provider string, b hostBridge) { hostBridges[provider] = b }

// ACPAdapters gives out the ACP adapters of this machine.
type ACPAdapters interface {
	// Wanted is false when the owner of a governed Marshal chose Marshal's own
	// connection for a provider. The default edition does not ask.
	Wanted(provider string) bool
	// Adapter finds, installs or updates the adapter of a provider. The error is
	// a *ACPAdapterProblem when there is none to start.
	Adapter(ctx context.Context, provider string, wish ACPAdapterWish) (*ACPAdapter, error)
}

// ACPAdapterWish is what one start asks for.
type ACPAdapterWish struct {
	CLI string // the provider's program that Marshal uses
	// NoDownload: the first download needs the owner's word.
	NoDownload bool
	After      *ACPAdapter        // it was just rejected: another version is wanted
	Progress   func(title string) // may be called repeatedly with the same title
}

// ACPAdapter is an adapter that can be started. The functions may be nil.
type ACPAdapter struct {
	Version string
	Binary  string   // the runner
	Command []string // what follows it
	Env     []string // what the adapter needs besides the environment of the launch
	Notices []string // whole lines for the owner, although the adapter starts

	Opened      func()             // the session is open
	Failed      func(error) string // it could not be opened; a line when another version comes next
	Explain     func(error) string // the whole line when the error comes from the owner's own setup, or ""
	Launch      any                // for the one who gave it out
	TurnDone    func()             // a turn was finished
	TurnCrashed func() string      // the adapter ended inside a turn; a line for the owner, or ""
	Close       func()             // its process has ended
}

// ACPAdapterProblem says why there is no adapter.
type ACPAdapterProblem struct{ Line string } // the whole line for the owner

func (p *ACPAdapterProblem) Error() string { return p.Line }

var acpAdapters atomic.Pointer[ACPAdapters]

// SetACPAdapters says where the adapters come from. Until then a process that
// is not the host opens a desk of its own, see adaptersHere.
func SetACPAdapters(a ACPAdapters) (restore func()) {
	before := acpAdapters.Swap(&a)
	return func() { acpAdapters.Store(before) }
}

// The connections of a conversation, as its record and the status line name them.
const (
	connectionDirect = "direct"
	connectionACP    = "ACP" // followed by the version
)

func overACP(connection string) bool { return strings.HasPrefix(connection, connectionACP) }

// errNotBuilt: the adapter was not started at all.
var errNotBuilt = errors.New("this launch does not fit the adapter")

// bridgeOpenTime bounds the start of an adapter. Installing it has its own bound.
const bridgeOpenTime = 60 * time.Second

// bridgedDriver is the driver of a conversation that may run over an adapter.
// Each process that starts has the driver of the connection chosen for it.
type bridgedDriver struct {
	launch     HostLaunch // as the client gave it
	bridge     hostBridge
	adapters   ACPAdapters
	direct     chattransport.DriverFactory // Marshal's own connection, or nil
	options    chattransport.DriverOptions
	noDownload bool
	openTime   time.Duration
	host       *HostSession // set before the first start

	out chan chattransport.Observation

	starting sync.Mutex // one start at a time; also held while the driver closes
	session  chattransport.Session
	started  bool
	next     uint64 // the number of the process that starts next
	line     string // the newest reason the owner has read

	mu     sync.Mutex
	run    *bridgeRun // the newest that opened
	trying *bridgeRun
	stop   context.CancelFunc // of a start
	closed bool
	// mode is the owner's choice that Marshal's own connection has to be started
	// with, and modeArgs are its options; see keepMode.
	mode     string
	modeArgs []string

	closing sync.Once
}

// bridgeRun is the driver of one connection with its stream.
type bridgeRun struct {
	chattransport.SessionDriver
	adapter   *ACPAdapter // nil for Marshal's own connection
	converted bridgedLaunch
	verdict   chan bool // whether what it said while it started is passed on
	sync      chan chan struct{}
	done      chan struct{} // its stream has ended
	over      atomic.Bool   // Marshal ends it
	turnDone  bool

	mu         sync.Mutex
	generation uint64
	turn       chattransport.TurnID // the running one
	exited     bool
}

// sees keeps what is known about the process.
func (r *bridgeRun) sees(o chattransport.Observation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if o.Event == nil {
		return
	}
	switch o.Event.Kind {
	case chattransport.EventResult:
		if o.Turn == r.turn {
			r.turn = ""
		}
	case chattransport.EventExit:
		r.turn, r.exited = "", true
	}
}

func newBridgedDriver(l HostLaunch, b hostBridge, adapters ACPAdapters, direct chattransport.DriverFactory, o chattransport.DriverOptions) *bridgedDriver {
	return &bridgedDriver{launch: l, bridge: b, adapters: adapters, direct: direct, options: o, openTime: bridgeOpenTime,
		noDownload: hostEdition() == hostEditionGoverned, next: max(o.Generation, 1), out: make(chan chattransport.Observation, 64)}
}

// name is that of the product, as the adapters' own lines have it.
func (d *bridgedDriver) name() string {
	if d.launch.Provider == "claude" {
		return "Claude Code"
	}
	return providerspec.Must(d.launch.Provider).Name
}

func (d *bridgedDriver) Events() <-chan chattransport.Observation { return d.out }

func (d *bridgedDriver) Start(ctx context.Context, s chattransport.Session) error {
	return d.begin(ctx, func(ctx context.Context) error {
		if d.started {
			return chattransport.Refuse(chattransport.ErrAlreadyStarted)
		}
		d.session = s
		return d.open(ctx, s.SessionID)
	})
}

func (d *bridgedDriver) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	return d.begin(ctx, func(ctx context.Context) error {
		run := d.current()
		if run == nil {
			return chattransport.Refuse(chattransport.ErrNotRunning)
		}
		if run.adapter == nil {
			err := run.Resume(ctx, ref)
			if err == nil {
				d.next++
			}
			return err
		}
		d.end(run)
		run.mu.Lock()
		silent, turn := !run.exited, run.turn
		run.exited = true
		run.mu.Unlock()
		if silent {
			// A driver that is closed does not say that its process has ended.
			d.out <- chattransport.Observation{Generation: run.generation, At: time.Now(), Turn: turn,
				Event: &chattransport.Event{Kind: chattransport.EventExit, TurnID: string(turn)}}
		}
		return d.open(ctx, ref.ID)
	})
}

// begin runs one start, which Close ends.
func (d *bridgedDriver) begin(ctx context.Context, start func(context.Context) error) error {
	d.starting.Lock()
	defer d.starting.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d.mu.Lock()
	closed := d.closed
	d.stop = cancel
	d.mu.Unlock()
	if closed {
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	}
	return start(ctx)
}

func (d *bridgedDriver) driverOptions() chattransport.DriverOptions {
	o := d.options
	o.Generation = d.next
	return o
}

// openAdapter opens the session over the adapter. afresh leaves it out, and the
// new one is told what was said. An error with a line has its reason in words for
// the owner; one without is final.
func (d *bridgedDriver) openAdapter(ctx context.Context, session string, afresh bool) (line string, err error) {
	if afresh {
		session = ""
	}
	own := func(why error) string {
		return acpadapter.NotUsed(d.name(), strings.TrimRight(chattransport.OneLine(why.Error(), 300), "."))
	}
	given := d.launch
	given.Args, given.Env = slices.Clone(given.Args), slices.Clone(given.Env)
	converted, err := d.bridge.convert(given)
	if err != nil {
		return own(err), err
	}
	if converted.Env == nil {
		converted.Env = d.launch.Env
	}
	lines := slices.Clone(converted.Notices)
	var after *ACPAdapter
	for again := false; ; again = true {
		a, err := d.adapters.Adapter(ctx, d.launch.Provider, ACPAdapterWish{CLI: d.launch.Binary, NoDownload: d.noDownload, After: after, Progress: d.progress()})
		if err == nil && a == nil {
			err = errors.New("no ACP adapter was found")
		}
		if err != nil {
			var problem *ACPAdapterProblem
			switch {
			case ctx.Err() != nil:
				return "", err
			case errors.As(err, &problem):
				return problem.Line, err
			}
			return own(err), err
		}
		err = d.startAdapter(ctx, a, converted, session, afresh, append(slices.Clone(lines), a.Notices...))
		if err == nil {
			return "", nil
		}
		if ctx.Err() != nil || errors.Is(err, acp.ErrSignIn) {
			a.close()
			return "", err
		}
		stepped := ""
		if own := d.bridge.anyVersion; a.Failed != nil && !errors.Is(err, errNotBuilt) && (own == nil || !own(err)) {
			stepped = a.Failed(err)
		}
		a.close()
		if stepped == "" || again {
			if a.Explain != nil {
				if line := a.Explain(err); line != "" {
					return line, err
				}
			}
			return own(fmt.Errorf("the ACP adapter %s did not open the conversation (%w)", a.Version, err)), err
		}
		lines, after = append(lines, stepped), a
	}
}

func (a *ACPAdapter) close() {
	if a.Close != nil {
		a.Close()
	}
}

func (d *bridgedDriver) startAdapter(ctx context.Context, a *ACPAdapter, converted bridgedLaunch, session string, afresh bool, lines []string) error {
	ctx, cancel := context.WithTimeout(ctx, d.openTime)
	defer cancel()
	inner, err := converted.Open(d.driverOptions())
	if err != nil {
		return fmt.Errorf("%w: %w", errNotBuilt, err)
	}
	s := chattransport.Session{Binary: a.Binary, Args: slices.Clone(a.Command), Dir: d.session.Dir,
		Env: append(slices.Clone(converted.Env), a.Env...), SessionID: session}
	if err := d.start(ctx, &bridgeRun{SessionDriver: inner, adapter: a, converted: converted}, s, afresh, lines); err != nil {
		return err
	}
	if a.Opened != nil {
		a.Opened()
	}
	return nil
}

// start starts a new driver. What it says is held back until it has started: a
// connection that was only tried leaves nothing in the conversation.
func (d *bridgedDriver) start(ctx context.Context, run *bridgeRun, s chattransport.Session, afresh bool, lines []string) error {
	run.generation = d.next
	run.verdict, run.sync, run.done = make(chan bool), make(chan chan struct{}), make(chan struct{})
	d.mu.Lock()
	d.trying = run
	d.mu.Unlock()
	go d.follow(run)
	err := run.Start(ctx, s)
	d.mu.Lock()
	d.trying = nil
	if err == nil && d.closed {
		err = chattransport.ErrDriverClosed
	}
	if err == nil {
		d.run = run
	}
	d.mu.Unlock()
	if err != nil {
		// The first start of Marshal's own connection keeps its last words.
		run.over.Store(true)
		run.verdict <- run.adapter == nil && !d.started
		_ = run.Close()
		<-run.done
		return err
	}
	connection := connectionDirect
	if run.adapter != nil {
		connection = connectionACP + " " + run.adapter.Version
	}
	if d.host != nil {
		d.host.connected(connection, d.next, afresh)
	}
	run.verdict <- true
	run.catchUp()
	for _, line := range lines {
		if run.adapter != nil || line != d.line {
			d.say(d.next, line)
		}
	}
	if d.line = ""; run.adapter == nil && len(lines) > 0 {
		d.line = lines[len(lines)-1]
	}
	d.started = true
	d.next++
	return nil
}

// say shows a line to the owner in the conversation.
func (d *bridgedDriver) say(generation uint64, line string) {
	e := &chattransport.Event{Kind: chattransport.EventError, Text: line}
	e.Note = chattransport.NoteWarning
	d.out <- chattransport.Observation{Generation: generation, At: time.Now(), Event: e}
}

// progress tells the owner's Activity each new step of an installation.
func (d *bridgedDriver) progress() func(string) {
	var mu sync.Mutex
	last := ""
	return func(title string) {
		mu.Lock()
		defer mu.Unlock()
		if title != last && d.launch.note != nil {
			d.launch.note(title)
		}
		last = title
	}
}

// follow passes on the stream of one connection.
func (d *bridgedDriver) follow(run *bridgeRun) {
	defer close(run.done)
	in, verdict := run.Events(), run.verdict
	var held []chattransport.Observation
	pass := func(o chattransport.Observation) { d.pass(run, o) }
	for in != nil || verdict != nil {
		select {
		case o, ok := <-in:
			switch {
			case !ok:
				in = nil
			case verdict != nil:
				held = append(held, o)
			default:
				pass(o)
			}
		case keep := <-verdict:
			verdict = nil
			if !keep {
				pass = func(chattransport.Observation) {}
			}
			for _, o := range held {
				pass(o)
			}
			held = nil
		case done := <-run.sync:
			for more := in != nil; more; {
				select {
				case o, ok := <-in:
					if !ok {
						in, more = nil, false
						break
					}
					pass(o)
				default:
					more = false
				}
			}
			close(done)
		}
	}
}

// catchUp returns when everything the driver has already said was passed on.
func (r *bridgeRun) catchUp() {
	done := make(chan struct{})
	select {
	case r.sync <- done:
		<-done
	case <-r.done:
	}
}

func (d *bridgedDriver) pass(run *bridgeRun, o chattransport.Observation) {
	run.sees(o)
	d.out <- o
	if a := run.adapter; a != nil && o.Event != nil {
		switch {
		case o.Event.Kind == chattransport.EventResult && !o.Event.IsError && !run.turnDone:
			if run.turnDone = true; a.TurnDone != nil {
				a.TurnDone()
			}
		case o.Event.Kind == chattransport.EventExit && o.Turn != "" && !run.over.Load() && a.TurnCrashed != nil:
			if line := a.TurnCrashed(); line != "" {
				d.say(o.Generation, line)
			}
		}
	}
}

// end ends a connection and waits for the last of its stream.
func (d *bridgedDriver) end(run *bridgeRun) {
	if run.over.Swap(true) {
		return
	}
	_ = run.Close()
	<-run.done
	if run.adapter != nil {
		run.adapter.close()
	}
}

func (d *bridgedDriver) Close() error {
	d.closing.Do(func() {
		d.mu.Lock()
		d.closed = true
		if d.stop != nil {
			d.stop()
		}
		trying := d.trying
		d.mu.Unlock()
		if trying != nil {
			_ = trying.Close()
		}
		d.starting.Lock()
		defer d.starting.Unlock()
		if run := d.current(); run != nil {
			d.end(run)
		}
		close(d.out)
	})
	return nil
}

func (d *bridgedDriver) current() *bridgeRun {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.run
}

// opened is the running connection, or the refusal of an action without one.
func (d *bridgedDriver) opened() (*bridgeRun, error) {
	if run := d.current(); run != nil {
		return run, nil
	}
	return nil, chattransport.Refuse(chattransport.ErrNotRunning)
}

// record is the connection that the conversation had, and whether its next
// session has to be told everything again.
func (d *bridgedDriver) record() (connection string, afresh bool) {
	if d.host == nil {
		return "", false
	}
	d.host.mu.Lock()
	defer d.host.mu.Unlock()
	return d.host.conversation.Connection, d.host.conversation.Afresh
}

// choices are those of the launch, when the adapter has to be told them.
func (d *bridgedDriver) choices() []chattransport.Choice {
	if run := d.current(); run != nil {
		return run.converted.Choices
	}
	return nil
}

func (d *bridgedDriver) ownTools() []string {
	if run := d.current(); run != nil {
		return run.converted.OwnTools
	}
	return nil
}

func (d *bridgedDriver) Capabilities() chattransport.Capabilities {
	if run := d.current(); run != nil {
		return run.Capabilities()
	}
	return chattransport.Capabilities{}
}

func (d *bridgedDriver) Send(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) error {
	run, err := d.opened()
	if err != nil {
		return err
	}
	if how.Steer != "" {
		return run.Send(ctx, turn, how)
	}
	// Before the message goes out: its result can come before Send returns.
	run.mu.Lock()
	before := run.turn
	if before == "" {
		run.turn = chattransport.TurnID(turn.ID)
	}
	run.mu.Unlock()
	err = run.Send(ctx, turn, how)
	if before == "" && errors.Is(err, chattransport.ErrRefused) {
		run.mu.Lock()
		run.turn = ""
		run.mu.Unlock()
	}
	return err
}

func (d *bridgedDriver) Interrupt(ctx context.Context, turn chattransport.TurnID) error {
	run, err := d.opened()
	if err != nil {
		return err
	}
	return run.Interrupt(ctx, turn)
}

func (d *bridgedDriver) Decide(ctx context.Context, ask chattransport.PermissionAsk, answer chattransport.Decision) error {
	run, err := d.opened()
	if err != nil {
		return err
	}
	return run.Decide(ctx, ask, answer)
}

func (d *bridgedDriver) Answer(ctx context.Context, ask chattransport.PermissionAsk, answers []chattransport.Answer) error {
	run, err := d.opened()
	if err != nil {
		return err
	}
	return chattransport.AnswerQuestions(ctx, run.SessionDriver, ask, answers)
}

// Configure returns when the facts that changed with the choice are on Events.
func (d *bridgedDriver) Configure(ctx context.Context, c chattransport.Choice) error {
	run, err := d.opened()
	if err != nil {
		return err
	}
	if err := chattransport.Configure(ctx, run.SessionDriver, c); err != nil {
		return err
	}
	run.catchUp()
	return nil
}

func (d *bridgedDriver) Fork(ctx context.Context, ref chattransport.SessionRef) (chattransport.SessionRef, error) {
	run, err := d.opened()
	if err != nil {
		return chattransport.SessionRef{}, err
	}
	return run.Fork(ctx, ref)
}

func (d *bridgedDriver) Limits(ctx context.Context) (usage.Quota, error) {
	run, err := d.opened()
	if err != nil {
		return usage.Quota{}, err
	}
	return run.Limits(ctx)
}

// bridged returns the part of the driver that chooses the connection, or nil.
func (d *hostedDriver) bridged() *bridgedDriver {
	b, _ := d.SessionDriver.(*bridgedDriver)
	return b
}

// connected records the connection of a process that has just opened, before the
// host hears anything from it. afresh: its session knows nothing of what was
// said here before.
func (c *HostSession) connected(connection string, generation uint64, afresh bool) {
	c.mu.Lock()
	changed := c.conversation.Connection != connection || afresh
	c.conversation.Connection = connection
	if afresh {
		c.conversation.ProviderSession, c.conversation.Afresh, c.unproven = "", true, 0
	}
	conversation := c.conversation
	c.mu.Unlock()
	if changed {
		conversation.Generation = max(conversation.Generation, generation)
		c.save(func(ctx context.Context) error { return c.sessions.note(ctx, conversation) })
	}
}

// adaptersHere are the adapters of this process. The host opens its desk when it
// starts; another process, such as a command that asks a model by itself, gets a
// desk when it first needs one.
func adaptersHere() (ACPAdapters, error) {
	if a := acpAdapters.Load(); a != nil && *a != nil {
		return *a, nil
	}
	if a := testAdapters.Load(); a != nil {
		return *a, nil
	}
	if testing.Testing() { // a test never downloads an adapter
		return nil, errors.New("this test has given no ACP adapters")
	}
	ownDesk.Lock()
	defer ownDesk.Unlock()
	if a := acpAdapters.Load(); a != nil && *a != nil {
		return *a, nil
	}
	m, err := acpadapter.New(buildversion.Version)
	if err != nil {
		return nil, err
	}
	SetACPAdapters(newAdapterDesk(context.Background(), m, nil))
	return *acpAdapters.Load(), nil
}

var ownDesk sync.Mutex

// testAdapters stand for the desk that a process opens by itself.
var testAdapters atomic.Pointer[ACPAdapters]

// SetOwnAdaptersForTest gives a test package the adapters that a process without
// a host's desk would open for itself.
func SetOwnAdaptersForTest(a ACPAdapters) { testAdapters.Store(&a) }
