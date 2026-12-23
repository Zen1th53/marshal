// Package sessiontest holds what the tests of a session driver share: a fake
// provider that can fail on purpose and a conformance suite that every driver
// has to pass. No production file may import it.
package sessiontest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

// Step is a point in a session where a provider can fail.
type Step string

const (
	StepStart     Step = "start"     // the first process starts
	StepResume    Step = "resume"    // a later process starts
	StepSend      Step = "send"      // a message is on its way; the provider has not seen it
	StepReceived  Step = "received"  // the provider has the message; Marshal does not know yet
	StepOutput    Step = "output"    // the provider is about to write text
	StepAsk       Step = "ask"       // the provider is about to ask for permission
	StepDecide    Step = "decide"    // an answer is on its way to the provider
	StepResult    Step = "result"    // the provider is about to finish the turn
	StepInterrupt Step = "interrupt" // an interrupt is on its way
	StepFork      Step = "fork"
	StepLimits    Step = "limits"
	StepConfigure Step = "configure" // a choice of the owner is on its way
)

// Fault is what goes wrong at a step.
type Fault struct {
	kind  faultKind
	delay time.Duration
}

type faultKind int

const (
	faultDelay faultKind = iota + 1
	faultRefuse
	faultCrash
	faultSilent
)

var (
	// Refuse makes the provider say no. Before it has the message this is a
	// refused call; afterwards the provider reports the failure on Events.
	Refuse = Fault{kind: faultRefuse}
	// Crash ends the provider process.
	Crash = Fault{kind: faultCrash}
	// Silent makes the provider do nothing more at this step. A call waits
	// until its context or the driver ends; output just never comes.
	Silent = Fault{kind: faultSilent}
)

// Delay makes the step take longer and then go on.
func Delay(d time.Duration) Fault { return Fault{kind: faultDelay, delay: d} }

var (
	// ErrInjected is the reason of a Refuse fault.
	ErrInjected = errors.New("the fake provider refused")
	// ErrCrashed is returned by a call during which the provider died.
	ErrCrashed = errors.New("the fake provider ended")
)

// Provider is the fake provider. It outlives its drivers, so a test can throw a
// driver away, continue with a new one, and still count what really arrived.
type Provider struct {
	caps chattransport.Capabilities

	mu       sync.Mutex
	faults   map[Step][]Fault
	launches []string
	received []chattransport.Turn
	attached map[string][]chattransport.Attachment // by the ID of the message
	forks    int
	quota    usage.Quota
}

// NewProvider returns a provider with the given optional actions.
func NewProvider(caps chattransport.Capabilities) *Provider {
	return &Provider{caps: caps, faults: map[Step][]Fault{}, attached: map[string][]chattransport.Attachment{}}
}

// Fail adds a fault to a step. Each fault is used once, in order.
func (p *Provider) Fail(step Step, f Fault) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.faults[step] = append(p.faults[step], f)
}

// SetLimits sets what Limits reports.
func (p *Provider) SetLimits(q usage.Quota) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.quota = q
}

// Launches lists every started process by the session it was asked to continue;
// a fresh session is "".
func (p *Provider) Launches() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.launches...)
}

// Received lists every message the provider got, repeats included.
func (p *Provider) Received() []chattransport.Turn {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]chattransport.Turn(nil), p.received...)
}

// Attached lists what came with the messages of this ID.
func (p *Provider) Attached(id string) []chattransport.Attachment {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]chattransport.Attachment(nil), p.attached[id]...)
}

func (p *Provider) take(step Step) Fault {
	p.mu.Lock()
	defer p.mu.Unlock()
	queue := p.faults[step]
	if len(queue) == 0 {
		return Fault{}
	}
	p.faults[step] = queue[1:]
	return queue[0]
}

// request is a permission or a question that waits.
type request struct {
	decision  chan chattransport.Decision
	questions []chattransport.Question // none for a permission
	answers   chan []chattransport.Answer
}

// Driver is the session driver of the fake provider. Say, Think, Ask, Question,
// HelperSays, HelperAsks, TakeBack, Report, Finish, FinishUsing, Late and LateFacts play the provider's side;
// nothing happens on its own.
type Driver struct {
	provider *Provider
	out      chan chattransport.Observation
	done     chan struct{}

	emitMu sync.Mutex // orders the stream and guards closing it
	shut   bool

	mu        sync.Mutex
	launching bool
	started   bool
	closed    bool
	live      bool
	next, gen uint64
	running   chattransport.TurnID
	session   string
	late      string
	lateFacts *chattransport.Facts
	facts     chattransport.Facts // of the present process
	message   int
	asked     int
	asks      map[string]request // waiting requests by ID
}

// Driver returns a new, unstarted driver of this provider.
func (p *Provider) Driver(o chattransport.DriverOptions) *Driver {
	if o.Generation == 0 {
		o.Generation = 1
	}
	return &Driver{
		provider: p, next: o.Generation,
		out: make(chan chattransport.Observation, 4096), done: make(chan struct{}),
		asks: map[string]request{},
	}
}

func (d *Driver) Capabilities() chattransport.Capabilities { return d.provider.caps }
func (d *Driver) Events() <-chan chattransport.Observation { return d.out }
func refusef(err error, format string, args ...any) error {
	return chattransport.Refuse(fmt.Errorf("%w: "+format, append([]any{err}, args...)...))
}

// reach runs the faults of a step inside a call.
func (d *Driver) reach(ctx context.Context, step Step) error {
	for {
		f := d.provider.take(step)
		switch f.kind {
		case faultDelay:
			if err := d.sleep(ctx, f.delay); err != nil {
				return err
			}
			continue
		case faultRefuse:
			return chattransport.Refuse(ErrInjected)
		case faultCrash:
			d.crash()
			return ErrCrashed
		case faultSilent:
			return d.sleep(ctx, -1)
		}
		return nil
	}
}

// sleep waits for a time, or without end when the time is negative.
func (d *Driver) sleep(ctx context.Context, wait time.Duration) error {
	var over <-chan time.Time
	if wait >= 0 {
		over = time.After(wait)
	}
	select {
	case <-over:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-d.done:
		return chattransport.ErrDriverClosed
	}
}

func (d *Driver) emit(o chattransport.Observation) {
	o.At = time.Now()
	d.emitMu.Lock()
	defer d.emitMu.Unlock()
	if d.shut {
		return
	}
	select {
	case d.out <- o:
	case <-d.done:
	}
}

func (d *Driver) event(gen uint64, turn chattransport.TurnID, e chattransport.Event) {
	d.helperEvent(gen, turn, "", e)
}

// helperEvent is an event of the helper that the tool call parent started.
func (d *Driver) helperEvent(gen uint64, turn chattransport.TurnID, parent string, e chattransport.Event) {
	e.TurnID = string(turn)
	d.emit(chattransport.Observation{Generation: gen, Turn: turn, Call: e.ToolID, Parent: parent, Event: &e})
}

// endLocked ends the process and answers every waiting request with no.
func (d *Driver) endLocked() (uint64, chattransport.TurnID) {
	turn := d.running
	d.live, d.running = false, ""
	for id, waiting := range d.asks {
		waiting.decision <- chattransport.Decision{Message: "The provider ended before the owner decided."}
		delete(d.asks, id)
	}
	return d.gen, turn
}

func (d *Driver) crash() {
	d.mu.Lock()
	if !d.live {
		d.mu.Unlock()
		return
	}
	gen, turn := d.endLocked()
	d.mu.Unlock()
	d.exit(gen, turn)
}

func (d *Driver) exit(gen uint64, turn chattransport.TurnID) {
	d.event(gen, turn, chattransport.Event{Kind: chattransport.EventExit, Text: ErrCrashed.Error(), IsError: true})
}

func (d *Driver) Start(ctx context.Context, s chattransport.Session) error {
	d.mu.Lock()
	switch {
	case d.closed:
		d.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	case d.started || d.launching:
		d.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrAlreadyStarted)
	}
	d.launching = true
	d.mu.Unlock()
	return d.launch(ctx, StepStart, s.SessionID)
}

func (d *Driver) launch(ctx context.Context, step Step, session string) error {
	err := d.reach(ctx, step)
	d.mu.Lock()
	d.launching = false
	if d.closed {
		err = chattransport.ErrDriverClosed
	}
	if err != nil {
		d.mu.Unlock()
		return chattransport.Refuse(err)
	}
	d.provider.mu.Lock()
	d.provider.launches = append(d.provider.launches, session)
	if session == "" {
		session = fmt.Sprintf("fake-session-%d", len(d.provider.launches))
	}
	d.provider.mu.Unlock()
	d.started, d.live, d.session = true, true, session
	d.facts = chattransport.Facts{}
	d.gen = d.next
	d.next++
	gen := d.gen
	d.mu.Unlock()
	d.event(gen, "", chattransport.Event{Kind: chattransport.EventSession, SessionID: session, Model: "fake"})
	return nil
}

func (d *Driver) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	if !d.provider.caps.Resume {
		return chattransport.Unsupported("fake", "resuming a session")
	}
	if strings.TrimSpace(ref.ID) == "" {
		return chattransport.Refuse(errors.New("no session to resume"))
	}
	d.mu.Lock()
	switch {
	case d.closed:
		d.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	case !d.started || d.launching:
		d.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrNotRunning)
	}
	d.launching = true
	wasLive, late, facts := d.live, d.late, d.lateFacts
	d.late, d.lateFacts = "", nil
	gen, turn := d.endLocked()
	d.mu.Unlock()
	heard := late != "" || facts != nil
	if wasLive && !heard {
		d.exit(gen, turn)
	}
	err := d.launch(ctx, StepResume, ref.ID)
	if wasLive && heard {
		// The old process is heard after the new one has started.
		if facts != nil {
			d.report(gen, *facts)
		}
		if late != "" {
			d.event(gen, turn, chattransport.Event{Kind: chattransport.EventText, MessageID: "late", Text: late})
			d.event(gen, turn, chattransport.Event{Kind: chattransport.EventResult})
		}
		d.exit(gen, turn)
	}
	return err
}

// usableLocked says whether the process takes work.
func (d *Driver) usableLocked() error {
	if d.closed {
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	}
	if !d.live {
		return chattransport.Refuse(chattransport.ErrNotRunning)
	}
	return nil
}

func (d *Driver) usable() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.usableLocked()
}

func (d *Driver) Send(ctx context.Context, t chattransport.Turn, how chattransport.Delivery) error {
	steer := how.Steer != ""
	if steer && !d.provider.caps.Steer {
		return chattransport.Unsupported("fake", "steering a running turn")
	}
	if t.ID == "" || strings.TrimSpace(t.Text) == "" {
		return chattransport.Refuse(errors.New("a message needs an ID and text"))
	}
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	for _, a := range how.Attachments {
		if a.Picture() && !d.provider.caps.Pictures {
			return chattransport.Unsupported("fake", "a picture")
		}
		if !a.Picture() && !d.provider.caps.EmbeddedFiles {
			return chattransport.Unsupported("fake", "a file")
		}
	}
	d.mu.Lock()
	err := d.usableLocked()
	switch {
	case err != nil:
	case steer && d.running != how.Steer:
		err = refusef(chattransport.ErrNotRunning, "turn %s", how.Steer)
	case !steer && d.running != "":
		err = refusef(chattransport.ErrTurnBusy, "message %s", d.running)
	}
	if err != nil {
		d.mu.Unlock()
		return err
	}
	if !steer {
		d.running = chattransport.TurnID(t.ID)
	}
	gen, turn := d.gen, d.running
	d.mu.Unlock()

	if err := d.reach(ctx, StepSend); err != nil {
		if errors.Is(err, chattransport.ErrRefused) && !steer {
			d.finishTurn(gen, turn)
		}
		return err
	}
	// The process can have ended while the message was on its way.
	d.mu.Lock()
	if d.gen != gen || !d.live {
		d.mu.Unlock()
		return ErrCrashed
	}
	d.provider.mu.Lock()
	d.provider.received = append(d.provider.received, t)
	d.provider.attached[t.ID] = append(d.provider.attached[t.ID], how.Attachments...)
	d.provider.mu.Unlock()
	d.mu.Unlock()

	err = d.reach(ctx, StepReceived)
	if errors.Is(err, chattransport.ErrRefused) {
		// It has the message, so this is the outcome of a turn and not a
		// refused call. A refused addition leaves the turn as it is.
		if steer {
			d.event(gen, turn, chattransport.Event{Kind: chattransport.EventError, Text: ErrInjected.Error(), IsError: true})
		} else if d.finishTurn(gen, turn) {
			d.event(gen, turn, chattransport.Event{Kind: chattransport.EventResult, Text: ErrInjected.Error(), IsError: true})
		}
		return nil
	}
	return err
}

// finishTurn ends a turn once and reports whether it did.
func (d *Driver) finishTurn(gen uint64, turn chattransport.TurnID) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gen != gen || turn == "" || d.running != turn {
		return false
	}
	d.running = ""
	return true
}

func (d *Driver) Interrupt(ctx context.Context, turn chattransport.TurnID) error {
	if !d.provider.caps.Interrupt {
		return chattransport.Unsupported("fake", "interrupting a turn")
	}
	d.mu.Lock()
	err := d.usableLocked()
	if err == nil && (turn == "" || d.running != turn) {
		err = refusef(chattransport.ErrNotRunning, "turn %s", turn)
	}
	gen := d.gen
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if err := d.reach(ctx, StepInterrupt); err != nil {
		return err
	}
	if d.finishTurn(gen, turn) {
		d.event(gen, turn, chattransport.Event{Kind: chattransport.EventResult, Text: "interrupted", IsError: true})
	}
	return nil
}

func (d *Driver) Decide(ctx context.Context, ask chattransport.PermissionAsk, answer chattransport.Decision) error {
	if !d.provider.caps.Permissions {
		return chattransport.Unsupported("fake", "answering permission requests")
	}
	return d.settle(ctx, ask.ID, func(waiting request) error {
		if answer.Allow && len(waiting.questions) > 0 {
			return refusef(chattransport.ErrBadAnswer, "a question wants an answer")
		}
		return nil
	}, func(waiting request) { waiting.decision <- answer })
}

// Answer answers the questions of a request made with Question.
func (d *Driver) Answer(ctx context.Context, ask chattransport.PermissionAsk, answers []chattransport.Answer) error {
	if !d.provider.caps.Questions {
		return chattransport.Unsupported("fake", "answering a question")
	}
	return d.settle(ctx, ask.ID, func(waiting request) error {
		return chattransport.CheckAnswers(waiting.questions, answers)
	}, func(waiting request) { waiting.answers <- answers })
}

// settle gives the provider the reply to a waiting request, once, unless check
// refuses it. The request then still waits.
func (d *Driver) settle(ctx context.Context, id string, check func(request) error, reply func(request)) error {
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	d.mu.Lock()
	err := d.usableLocked()
	waiting, ok := d.asks[id]
	switch {
	case err != nil:
	case !ok:
		err = refusef(chattransport.ErrNotPending, "%s", id)
	default:
		err = check(waiting)
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if err := d.reach(ctx, StepDecide); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if waiting, ok = d.asks[id]; !ok {
		return refusef(chattransport.ErrNotPending, "%s", id)
	}
	delete(d.asks, id)
	reply(waiting)
	return nil
}

func (d *Driver) Fork(ctx context.Context, ref chattransport.SessionRef) (chattransport.SessionRef, error) {
	if !d.provider.caps.Fork {
		return chattransport.SessionRef{}, chattransport.Unsupported("fake", "copying a session")
	}
	if strings.TrimSpace(ref.ID) == "" {
		return chattransport.SessionRef{}, chattransport.Refuse(errors.New("no session to copy"))
	}
	if err := d.usable(); err != nil {
		return chattransport.SessionRef{}, err
	}
	if err := d.reach(ctx, StepFork); err != nil {
		return chattransport.SessionRef{}, err
	}
	d.provider.mu.Lock()
	defer d.provider.mu.Unlock()
	d.provider.forks++
	return chattransport.SessionRef{ID: fmt.Sprintf("%s-fork-%d", ref.ID, d.provider.forks)}, nil
}

func (d *Driver) Limits(ctx context.Context) (usage.Quota, error) {
	if !d.provider.caps.Limits {
		return usage.Quota{}, chattransport.Unsupported("fake", "reading limits")
	}
	if err := d.usable(); err != nil {
		return usage.Quota{}, err
	}
	if err := d.reach(ctx, StepLimits); err != nil {
		return usage.Quota{}, err
	}
	d.provider.mu.Lock()
	defer d.provider.mu.Unlock()
	return d.provider.quota, nil
}

// Configure takes a choice from the lists of the last Report.
func (d *Driver) Configure(ctx context.Context, c chattransport.Choice) error {
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	d.mu.Lock()
	err := d.usableLocked()
	if err == nil {
		err = d.facts.Offers(c)
	}
	gen := d.gen
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if err := d.reach(ctx, StepConfigure); err != nil {
		return err
	}
	d.mu.Lock()
	if d.gen != gen || !d.live {
		d.mu.Unlock()
		return ErrCrashed
	}
	switch c.Option {
	case chattransport.OptionModel:
		d.facts.Model.Current, d.facts.Model.ChosenBy = c.Value, chattransport.ChosenByOwner
	case chattransport.OptionLevel:
		d.facts.Level.Current = c.Value
	case chattransport.OptionMode:
		d.facts.Mode.Current = c.Value
	}
	facts := d.facts
	d.mu.Unlock()
	d.report(gen, facts)
	return nil
}

func (d *Driver) report(gen uint64, f chattransport.Facts) {
	d.emit(chattransport.Observation{Generation: gen, Event: &chattransport.Event{Kind: chattransport.EventFacts}, Facts: &f})
}

// Report makes the present process say these facts about its session.
func (d *Driver) Report(f chattransport.Facts) {
	d.mu.Lock()
	gen, live := d.gen, d.live
	if live {
		d.facts = f
	}
	d.mu.Unlock()
	if live {
		d.report(gen, f)
	}
}

// LateFacts makes the present process say these facts only while the next
// Resume replaces it.
func (d *Driver) LateFacts(f chattransport.Facts) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lateFacts = &f
}

// TakeBack makes the provider take back every request that waits.
func (d *Driver) TakeBack() {
	d.mu.Lock()
	gen, turn := d.gen, d.running
	var taken []string
	for id := range d.asks {
		taken = append(taken, id)
		delete(d.asks, id)
	}
	d.mu.Unlock()
	for _, id := range taken {
		d.emit(chattransport.Observation{Generation: gen, Turn: turn, Withdrawn: id,
			Event: &chattransport.Event{Kind: chattransport.EventAskWithdrawn, TurnID: string(turn)}})
	}
}

func (d *Driver) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	d.endLocked()
	d.mu.Unlock()
	close(d.done)
	d.emitMu.Lock()
	defer d.emitMu.Unlock()
	d.shut = true
	close(d.out)
	return nil
}

// speak runs the faults of an output step and returns the running turn. It
// reports false when the provider does not get to say it.
func (d *Driver) speak(step Step) (gen uint64, turn chattransport.TurnID, refused, ok bool) {
	d.mu.Lock()
	gen, turn, ok = d.gen, d.running, d.live
	d.mu.Unlock()
	for ok {
		f := d.provider.take(step)
		switch f.kind {
		case faultDelay:
			ok = d.sleep(context.Background(), f.delay) == nil
			continue
		case faultRefuse:
			return gen, turn, true, true
		case faultCrash:
			d.crash()
			return gen, turn, false, false
		case faultSilent:
			return gen, turn, false, false
		}
		break
	}
	return gen, turn, false, ok
}

// Say writes one piece of assistant text.
func (d *Driver) Say(text string) { d.HelperSays("", text) }

// HelperSays writes text of the helper that the tool call parent started.
func (d *Driver) HelperSays(parent, text string) {
	gen, turn, refused, ok := d.speak(StepOutput)
	if !ok {
		return
	}
	if refused {
		d.helperEvent(gen, turn, parent, chattransport.Event{Kind: chattransport.EventError, Text: ErrInjected.Error(), IsError: true})
		return
	}
	d.mu.Lock()
	d.message++
	id := fmt.Sprintf("message-%d", d.message)
	d.mu.Unlock()
	d.helperEvent(gen, turn, parent, chattransport.Event{Kind: chattransport.EventText, MessageID: id, Text: text})
}

// Ask makes a tool call that needs the owner's permission. The channel gives
// the answer the provider gets.
func (d *Driver) Ask(call string) <-chan chattransport.Decision { return d.HelperAsks("", call) }

// HelperAsks is Ask by the helper that the tool call parent started.
func (d *Driver) HelperAsks(parent, call string) <-chan chattransport.Decision {
	return d.ask(parent, call, "Bash", "make check", json.RawMessage(`{"command":"make check"}`), nil).decision
}

// Question asks the owner. The first channel gives the answers the provider
// gets, the second one the refusal when the owner turns the questions down.
func (d *Driver) Question(call string, questions ...chattransport.Question) (<-chan []chattransport.Answer, <-chan chattransport.Decision) {
	r := d.ask("", call, "Question", "a question", json.RawMessage(`{}`), questions)
	return r.answers, r.decision
}

func (d *Driver) ask(parent, call, tool, summary string, input json.RawMessage, questions []chattransport.Question) request {
	answer := request{decision: make(chan chattransport.Decision, 1), questions: questions, answers: make(chan []chattransport.Answer, 1)}
	gen, turn, refused, ok := d.speak(StepAsk)
	if !ok {
		return answer
	}
	d.helperEvent(gen, turn, parent, chattransport.Event{Kind: chattransport.EventToolUse, ToolID: call, ToolName: tool, ToolInput: summary})
	if refused {
		d.helperEvent(gen, turn, parent, chattransport.Event{Kind: chattransport.EventToolResult, ToolID: call, Text: ErrInjected.Error(), IsError: true})
		return answer
	}
	d.mu.Lock()
	if !d.live || d.gen != gen {
		d.mu.Unlock()
		return answer
	}
	d.asked++
	id := fmt.Sprintf("ask-%d-%d", gen, d.asked)
	d.asks[id] = answer
	d.mu.Unlock()
	d.emit(chattransport.Observation{Generation: gen, Turn: turn, Call: call, Parent: parent, Questions: questions, Ask: &chattransport.PermissionAsk{
		ID: id, Provider: "fake", ToolName: tool, Input: input, Summary: summary,
	}})
	return answer
}

// Think writes one piece of thinking text.
func (d *Driver) Think(text string) {
	if gen, turn, refused, ok := d.speak(StepOutput); ok && !refused {
		d.event(gen, turn, chattransport.Event{Kind: chattransport.EventThinking, Text: text})
	}
}

// Finish ends the running turn with a result that has no usage.
func (d *Driver) Finish() { d.finish(nil) }

// FinishUsing ends the running turn with a result and what the turn used.
func (d *Driver) FinishUsing(outputTokens, modelMs int64) {
	d.finish(&chattransport.Usage{OutputTokens: &outputTokens, ModelMs: &modelMs})
}

func (d *Driver) finish(used *chattransport.Usage) {
	gen, turn, refused, ok := d.speak(StepResult)
	if !ok || !d.finishTurn(gen, turn) {
		return
	}
	e := chattransport.Event{Kind: chattransport.EventResult, TurnID: string(turn)}
	if refused {
		e.Text, e.IsError, used = ErrInjected.Error(), true, nil
	}
	d.emit(chattransport.Observation{Generation: gen, Turn: turn, Event: &e, Usage: used})
}

// Late makes the present process say text and finish its turn only while the
// next Resume replaces it.
func (d *Driver) Late(text string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.late = text
}

var (
	_ chattransport.SessionDriver = (*Driver)(nil)
	_ chattransport.Configurer    = (*Driver)(nil)
	_ chattransport.Answerer      = (*Driver)(nil)
)
