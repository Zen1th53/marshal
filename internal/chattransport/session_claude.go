//go:build governed

package chattransport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// claudeStopWait bounds the wait for a stopped process to be reaped.
	claudeStopWait = 5 * time.Second
	// claudeCallWait bounds how long a permission request is held back so that
	// the output before it is seen first. The request arrives over MCP, apart
	// from the output stream. When the wait ends the request is shown; it is
	// never answered.
	claudeCallWait = time.Second
)

// ClaudeSession is the SessionDriver of Claude Code. It uses one Claude
// transport per generation and allows each to launch one process, which takes
// away the transport's own restart on the next message.
type ClaudeSession struct {
	runner Runner
	out    chan Observation
	life   context.Context // ends with Close
	end    context.CancelFunc
	wg     sync.WaitGroup // forwarders

	closeOnce sync.Once
	closeErr  error

	mu        sync.Mutex
	session   Session
	started   bool
	launching bool
	closed    bool
	next      uint64 // number of the next generation
	cur       *claudeGeneration
	totals    claudeTotals // of the last process that ended
}

// claudeGeneration is one process. ClaudeSession.mu guards the fields after the
// blank line.
type claudeGeneration struct {
	number uint64
	claude *Claude
	launch *singleLaunch
	ctx    context.Context // ends with the generation
	cancel context.CancelFunc
	// greeted is closed once the first control request was written. Everything
	// else is written after it.
	greeted  chan struct{}
	poke     chan struct{} // see nudge
	reported Facts         // the last report; only forward uses it

	ended    bool
	running  TurnID
	stopping TurnID               // the owner interrupted this turn
	asks     map[string]claudeAsk // by driver ID
	askSeq   int
	pipe     claudePipeAsks
	calls    map[string]*claudeCall // control requests without an answer
	callSeq  int
	reading  bool // a reading of the context is under way
	facts    claudeFacts
	limits   claudeLimits
	said     string // the last line of the conversation that Claude also saves
}

// claudeAsk is a request that waits for the owner.
type claudeAsk struct {
	native    PermissionAsk // as the transport knows it; its ID is the tool call
	turn      TurnID
	own       bool // the conversation itself asks, and not a helper
	question  bool // it wants answers
	questions []Question
}

// NewClaudeSession returns an unstarted Claude Code driver.
func NewClaudeSession(o DriverOptions) *ClaudeSession {
	if o.Runner == nil {
		o.Runner = ExecRunner{}
	}
	if o.Generation == 0 {
		o.Generation = 1
	}
	d := &ClaudeSession{runner: o.Runner, next: o.Generation, out: make(chan Observation, 512)}
	d.life, d.end = context.WithCancel(context.Background())
	return d
}

// Capabilities can change while a process runs: it becomes known what this
// version does. Adding to a turn is possible from the moment Claude has named a
// message it took up, which it does at the start of a turn.
func (d *ClaudeSession) Capabilities() Capabilities {
	c := Capabilities{Interrupt: true, Permissions: true, Resume: true, Fork: true, Limits: true, Questions: true, Pictures: true}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur != nil {
		c.Questions = d.cur.facts.questions
		c.Fork = !d.cur.claude.version.before(claudeCopies)
	}
	if g := d.cur; g != nil && !g.ended {
		c.Interrupt = !g.facts.off[claudeInterrupt]
		c.Steer = g.claude.takesAdditions()
		c.Compact = slices.ContainsFunc(g.facts.commandList(), func(p ProviderCommand) bool { return p.Name == "compact" })
	}
	return c
}

func (d *ClaudeSession) Events() <-chan Observation { return d.out }

func (d *ClaudeSession) Start(ctx context.Context, s Session) error {
	d.mu.Lock()
	switch {
	case d.closed:
		d.mu.Unlock()
		return Refuse(ErrDriverClosed)
	case d.started || d.launching:
		d.mu.Unlock()
		return Refuse(ErrAlreadyStarted)
	}
	d.launching = true
	d.mu.Unlock()
	return d.launch(ctx, s)
}

// launch starts one process as the next generation. The caller has set
// launching, which keeps every other launch and every turn out.
func (d *ClaudeSession) launch(ctx context.Context, s Session) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(d.life, cancel)()

	meter := &claudeMeter{resumed: s.SessionID != ""}
	if meter.resumed {
		d.mu.Lock()
		meter.last = d.totals
		d.mu.Unlock()
	} else {
		meter.last = claudeTotals{known: true} // a new session counts from zero
	}
	once := &singleLaunch{Runner: d.runner, meter: meter}
	claude := NewClaude(once)
	claude.native = make(chan claudeOutput, 512)
	err := claude.Start(ctx, s)

	d.mu.Lock()
	defer d.mu.Unlock()
	d.launching = false
	if d.closed {
		_ = claude.Close()
		_ = once.stop(context.Background())
		return Refuse(ErrDriverClosed)
	}
	if err != nil {
		return Refuse(err)
	}
	g := &claudeGeneration{number: d.next, claude: claude, launch: once, asks: map[string]claudeAsk{},
		greeted: make(chan struct{}), poke: make(chan struct{}, 1), calls: map[string]*claudeCall{}, facts: newClaudeFacts(s)}
	g.ctx, g.cancel = context.WithCancel(d.life)
	d.next++
	d.started, d.session, d.cur = true, s, g
	d.wg.Add(1)
	go d.forward(g)
	go d.greet(g)
	return nil
}

func (d *ClaudeSession) Resume(ctx context.Context, ref SessionRef) error {
	if strings.TrimSpace(ref.ID) == "" {
		return Refuse(errors.New("no session to resume"))
	}
	d.mu.Lock()
	switch {
	case d.closed:
		d.mu.Unlock()
		return Refuse(ErrDriverClosed)
	case !d.started || d.launching:
		d.mu.Unlock()
		return Refuse(ErrNotRunning)
	}
	d.launching = true
	old, s := d.cur, d.session
	old.finish()
	d.mu.Unlock()
	// Two processes must never continue one session, so the old one has to be
	// gone first. What it still says is forwarded under its own number.
	if err := old.launch.stop(ctx); err != nil {
		d.mu.Lock()
		d.launching = false
		d.mu.Unlock()
		return Refuse(err)
	}
	// The process is reaped, so everything it wrote is counted.
	d.mu.Lock()
	d.totals = old.launch.meter.totals()
	d.mu.Unlock()
	s.SessionID = ref.ID
	return d.launch(ctx, s)
}

// finish ends the generation for new work. The caller holds ClaudeSession.mu.
func (g *claudeGeneration) finish() {
	g.ended = true
	g.running = ""
	clear(g.asks)
	g.cancel()
}

// usable returns the generation that takes work. The caller holds mu.
func (d *ClaudeSession) usable() (*claudeGeneration, error) {
	if d.closed {
		return nil, Refuse(ErrDriverClosed)
	}
	if d.launching || d.cur == nil || d.cur.ended {
		return nil, Refuse(ErrNotRunning)
	}
	return d.cur, nil
}

func (d *ClaudeSession) Send(ctx context.Context, t Turn, how Delivery) error {
	if t.ID == "" || strings.TrimSpace(t.Text) == "" {
		return Refuse(errors.New("a message needs an ID and text"))
	}
	if err := ctx.Err(); err != nil {
		return Refuse(err)
	}
	if err := checkClaudeAttachments(how.Attachments); err != nil {
		return err
	}
	d.mu.Lock()
	g, err := d.usable()
	switch {
	case err != nil:
	case how.Steer != "" && (g.running != how.Steer || g.stopping == how.Steer):
		err = Refuse(fmt.Errorf("%w: turn %s", ErrNotRunning, how.Steer))
	case how.Steer != "" && !g.claude.takesAdditions():
		err = Unsupported("claude", "steering a running turn")
	case how.Steer == "" && g.running != "":
		err = Refuse(fmt.Errorf("%w: message %s", ErrTurnBusy, g.running))
	case how.Steer == "" && g.stopUnanswered():
		// The stop of the last turn could hit this one.
		err = Refuse(fmt.Errorf("%w: the last turn is still being stopped", ErrTurnBusy))
	case how.Steer == "":
		g.running = TurnID(t.ID)
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}

	// A provider that stops reading blocks the write until its process ends,
	// so the write cannot be tied to ctx. The turn stays the running one.
	sent := make(chan error, 1)
	go func() {
		<-g.greeted
		sent <- g.claude.send(t, how)
	}()
	select {
	case err = <-sent:
	case <-ctx.Done():
		return fmt.Errorf("delivery of message %s is uncertain: %w", t.ID, ctx.Err())
	}
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[claudeWriteError](err); ok {
		return fmt.Errorf("delivery of message %s is uncertain: %w", t.ID, err)
	}
	d.mu.Lock()
	if how.Steer == "" && g.running == TurnID(t.ID) {
		g.running = ""
	}
	d.mu.Unlock()
	return Refuse(err)
}

// Decide answers a permission request. A question can only be turned down here;
// it is allowed with its answers, see Answer.
func (d *ClaudeSession) Decide(ctx context.Context, ask PermissionAsk, answer Decision) error {
	if err := ctx.Err(); err != nil {
		return Refuse(err)
	}
	return d.settle(ask, func(a claudeAsk) (Decision, error) {
		if a.question && answer.Allow {
			return Decision{}, Refuse(fmt.Errorf("%w: it was allowed without an answer", ErrBadAnswer))
		}
		if answer.Allow {
			answer.Message, answer.Answers = "", nil // words are for a refusal, answers for Answer
		}
		return answer, nil
	})
}

// settle gives a waiting request the decision that decide makes of it.
func (d *ClaudeSession) settle(ask PermissionAsk, decide func(claudeAsk) (Decision, error)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	g, err := d.usable()
	if err != nil {
		return err
	}
	a, ok := g.asks[ask.ID]
	if !ok || g.stopping != "" && a.turn == g.stopping {
		return Refuse(fmt.Errorf("%w: %s", ErrNotPending, ask.ID))
	}
	answer, err := decide(a)
	if err != nil {
		return err
	}
	delete(g.asks, ask.ID)
	if err := g.claude.Decide(context.Background(), a.native, answer); err != nil {
		return Refuse(fmt.Errorf("%w: %w", ErrNotPending, err))
	}
	return nil
}

// ClaudeAsker takes the permission requests of one generation.
type ClaudeAsker struct {
	driver     *ClaudeSession
	generation uint64
}

// Asker returns the receiver for the permission tool of one generation. A
// request of a process that was replaced cannot reach the present one.
func (d *ClaudeSession) Asker(generation uint64) ClaudeAsker {
	return ClaudeAsker{driver: d, generation: generation}
}

// Ask surfaces one tool call and waits for its answer, like Claude.Ask. When
// the process or the driver ends first, the answer is no.
func (a ClaudeAsker) Ask(ctx context.Context, ask PermissionAsk) (Decision, error) {
	a.driver.mu.Lock()
	g, err := a.driver.usable()
	a.driver.mu.Unlock()
	if err != nil {
		return Decision{}, err
	}
	if g.number != a.generation {
		return Decision{}, Refuse(fmt.Errorf("%w: it belongs to an earlier process", ErrNotPending))
	}
	wait, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(g.ctx, cancel)()
	answer, err := g.claude.Ask(wait, ask)
	if err != nil && ctx.Err() == nil && g.ctx.Err() != nil {
		return Decision{Message: "The Marshal process ended before the owner decided."}, nil
	}
	return answer, err
}

func (d *ClaudeSession) Close() error {
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		g := d.cur
		if g != nil {
			g.finish()
		}
		d.end()
		d.mu.Unlock()
		if g != nil {
			_ = g.claude.Close()
			d.closeErr = g.launch.stop(context.Background())
		}
		d.wg.Wait()
		close(d.out)
	})
	return d.closeErr
}

func (d *ClaudeSession) emit(o Observation) {
	o.At = time.Now()
	select {
	case d.out <- o:
	case <-d.life.Done():
	}
}

// heldAsk is a request whose tool call has not appeared in the output yet.
type heldAsk struct {
	ask   PermissionAsk
	until time.Time
}

// forward joins the two channels of one generation into the ordered stream. It
// is the only sender for that generation and stops after its exit event.
func (d *ClaudeSession) forward(g *claudeGeneration) {
	defer d.wg.Done()
	defer g.claude.Close()
	seen := map[string]string{} // tool calls of the running turn and their parents
	var held []heldAsk
	release := func(ready func(heldAsk) bool) {
		rest := held[:0]
		for _, h := range held {
			if ready(h) {
				parent, callSeen := seen[h.ask.ID]
				d.surface(g, h.ask, callSeen, parent)
			} else {
				rest = append(rest, h)
			}
		}
		held = rest
	}
	// event forwards one event and reports whether the generation is over.
	event := func(e Event, out claudeOutput) bool {
		o := Observation{Generation: g.number, Turn: TurnID(e.TurnID), Call: e.ToolID, Event: &e}
		if out.native != nil {
			o.Parent = out.native.Parent
		}
		switch e.Kind {
		case EventResult:
			release(func(heldAsk) bool { return true })
			clear(seen)
			if out.native != nil && out.native.Type == "result" {
				o.Usage = g.launch.meter.next()
			}
			d.mu.Lock()
			e.Answered = g.facts.model
			d.mu.Unlock()
		case EventToolUse:
			seen[e.ToolID] = o.Parent
		}
		d.mu.Lock()
		stopped := g.stopping != "" && g.stopping == TurnID(e.TurnID)
		if e.Kind == EventExit && !g.ended {
			g.finish()
		}
		if e.Kind == EventResult {
			if e.IsError && (stopped || out.native != nil && strings.HasPrefix(out.native.Ended, "aborted_")) {
				e.Text = "interrupted" // Claude's own text is a diagnosis for its makers
			}
			if g.running == TurnID(e.TurnID) {
				g.running = TurnID(out.next)
			}
			if stopped {
				g.stopping = ""
			}
		}
		d.mu.Unlock()
		if e.Kind == EventResult && e.TurnID != "" {
			// A helper can work on after the turn, and then it still waits.
			d.withdraw(g, func(a claudeAsk) bool { return a.turn == TurnID(e.TurnID) && (stopped || a.own) })
		}
		d.emit(o)
		switch e.Kind {
		case EventToolUse:
			release(func(h heldAsk) bool { return h.ask.ID == e.ToolID })
		case EventToolResult:
			// The call is over, so nobody waits for its permission any more.
			d.withdraw(g, func(a claudeAsk) bool { return a.native.ID == e.ToolID })
		case EventResult:
			if out.next == "" {
				go d.askContext(g)
			}
		}
		return e.Kind == EventExit
	}
	take := func(out claudeOutput) bool {
		for _, e := range out.events {
			if event(e, out) {
				return true
			}
		}
		if n := out.native; n != nil {
			if (n.Type == "assistant" || n.Type == "user") && n.Parent == "" && n.UUID != "" {
				d.mu.Lock()
				g.said = n.UUID
				d.mu.Unlock()
			}
			d.mu.Lock()
			report := g.facts.reports(n)
			d.mu.Unlock()
			if report != nil {
				d.emit(Observation{Generation: g.number, Event: report})
			}
			d.heed(g, n)
		}
		return false
	}
	for {
		var expired <-chan time.Time
		if len(held) > 0 {
			expired = time.After(time.Until(held[0].until))
		}
		select {
		case <-d.life.Done():
			return
		case out := <-g.claude.native:
			if take(out) {
				return
			}
		case <-g.poke:
			d.report(g, false)
		case ask := <-g.claude.Permissions():
			// Output that is already decoded comes first.
			for more := true; more; {
				select {
				case out := <-g.claude.native:
					if take(out) {
						return
					}
				default:
					more = false
				}
			}
			held = append(held, heldAsk{ask, time.Now().Add(claudeCallWait)})
			release(func(h heldAsk) bool { _, ok := seen[h.ask.ID]; return ok })
		case <-expired:
			now := time.Now()
			release(func(h heldAsk) bool { return !now.Before(h.until) })
		}
	}
}

// surface gives a request its own ID and puts it on the stream, unless the
// process it came from is already gone or its turn was stopped.
func (d *ClaudeSession) surface(g *claudeGeneration, native PermissionAsk, callSeen bool, parent string) {
	a := claudeAsk{native: native, own: callSeen && parent == "", question: native.ToolName == claudeQuestionTool}
	ask := native
	if a.question {
		a.questions = claudeQuestions(native.Input)
		var texts []string
		for _, q := range a.questions {
			texts = append(texts, q.Text)
		}
		if len(texts) > 0 {
			ask.Summary = OneLine(strings.Join(texts, " "), 160)
		}
	}
	d.mu.Lock()
	if g.ended {
		d.mu.Unlock()
		return
	}
	if g.pipe.gone[native.ID] {
		d.mu.Unlock()
		_ = g.claude.Decide(context.Background(), native, Decision{Message: "The request was taken back."})
		return
	}
	if g.stopping != "" {
		d.mu.Unlock()
		_ = g.claude.Decide(context.Background(), native, Decision{Message: "The owner stopped this turn."})
		return
	}
	g.askSeq++
	ask.ID = fmt.Sprintf("ask-%d-%d", g.number, g.askSeq)
	a.turn = g.running
	g.asks[ask.ID] = a
	o := Observation{Generation: g.number, Turn: a.turn, Ask: &ask, Questions: a.questions, Parent: parent}
	d.mu.Unlock()
	if callSeen {
		o.Call = native.ID
	}
	d.emit(o)
}

// singleLaunch lets one Claude transport start one process and keeps hold of it.
type singleLaunch struct {
	Runner
	meter *claudeMeter // reads along with the transport
	mu    sync.Mutex
	proc  *watchedProcess
}

func (l *singleLaunch) Start(ctx context.Context, binary, dir string, args, env []string) (Process, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.proc != nil {
		return nil, ErrNotRunning
	}
	proc, err := l.Runner.Start(ctx, binary, dir, args, env)
	if err != nil {
		return nil, err
	}
	l.proc = &watchedProcess{Process: proc, reaped: make(chan struct{}),
		stdout: &meteredStdout{Reader: proc.Stdout(), meter: l.meter}}
	return l.proc, nil
}

// stop ends the process and waits until it is reaped.
func (l *singleLaunch) stop(ctx context.Context) error {
	l.mu.Lock()
	proc := l.proc
	l.mu.Unlock()
	if proc == nil {
		return nil
	}
	select {
	case <-proc.reaped:
		return nil
	default:
	}
	_ = proc.Stdin().Close()
	_ = proc.Kill()
	timer := time.NewTimer(claudeStopWait)
	defer timer.Stop()
	select {
	case <-proc.reaped:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("the previous Claude Code process has not ended: %w", ctx.Err())
	case <-timer.C:
		return errors.New("the Claude Code process has not ended")
	}
}

type watchedProcess struct {
	Process
	reaped chan struct{}
	stdout io.Reader
}

func (p *watchedProcess) Stdout() io.Reader { return p.stdout }

// Wait is called once, by the reader of the transport.
func (p *watchedProcess) Wait() error {
	defer close(p.reaped)
	return p.Process.Wait()
}

// claudeTotals are the counts of a result line. They cover every model call of
// the session so far, helpers and secondary models included.
type claudeTotals struct {
	known    bool
	session  string // empty before the first result of a new session
	tokens   int64
	duration int64 // model time in milliseconds
	taken    claudeTaken
}

// claudeTaken is what the models read. The counts are only used together.
type claudeTaken struct {
	known               bool
	input, cached, kept int64
}

// claudeMeter turns the totals of result lines into the usage of single turns,
// which is the difference between two results. The usage field of the line is no
// substitute: it leaves out helpers, whose time the line does count.
type claudeMeter struct {
	mu      sync.Mutex
	last    claudeTotals
	resumed bool     // last comes from an earlier process
	turns   []*Usage // one entry for each result line, until the event takes it
}

func (m *claudeMeter) totals() claudeTotals {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last
}

// next returns the usage for the next result event, or nil when it is unknown.
func (m *claudeMeter) next() *Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.turns) == 0 {
		return nil
	}
	u := m.turns[0]
	m.turns = m.turns[1:]
	return u
}

type claudeModelCounts map[string]struct {
	OutputTokens *int64 `json:"outputTokens"`
	Input        *int64 `json:"inputTokens"`
	CacheRead    *int64 `json:"cacheReadInputTokens"`
	CacheWrite   *int64 `json:"cacheCreationInputTokens"`
}

// output adds up the output tokens of all models. ok is false when one of them
// has no usable count.
func (c claudeModelCounts) output() (sum int64, ok bool) {
	for _, model := range c {
		if model.OutputTokens == nil || *model.OutputTokens < 0 || *model.OutputTokens > math.MaxInt64-sum {
			return 0, false
		}
		sum += *model.OutputTokens
	}
	return sum, len(c) > 0
}

// taken adds up what the models read, likewise.
func (c claudeModelCounts) taken() (sum claudeTaken) {
	for _, model := range c {
		for _, n := range []struct{ to, count *int64 }{{&sum.input, model.Input}, {&sum.cached, model.CacheRead}, {&sum.kept, model.CacheWrite}} {
			if n.count == nil || *n.count < 0 || *n.count > math.MaxInt64-*n.to {
				return claudeTaken{}
			}
			*n.to += *n.count
		}
	}
	sum.known = len(c) > 0
	return sum
}

// line counts one line of output. It has to agree with the parser of the
// transport about which lines are results.
func (m *claudeMeter) line(line []byte) {
	var l claudeLine
	if !bytes.Contains(line, []byte(`"result"`)) || json.Unmarshal(line, &l) != nil || l.Type != "result" {
		return
	}
	var counts struct {
		Duration *int64            `json:"duration_api_ms"`
		Total    claudeModelCounts `json:"modelUsage"`
		Since    claudeModelCounts `json:"model_usage_since_last_result"`
	}
	now := claudeTotals{session: l.SessionID}
	if json.Unmarshal(line, &counts) == nil && counts.Duration != nil && *counts.Duration >= 0 && l.SessionID != "" {
		now.duration = *counts.Duration
		now.tokens, now.known = counts.Total.output()
		now.taken = counts.Total.taken()
	}

	failed := l.IsError || l.Subtype != "" && l.Subtype != "success"

	m.mu.Lock()
	defer m.mu.Unlock()
	last, resumed := m.last, m.resumed
	if now.known && last.known && last.session == now.session && now.duration < last.duration && now.tokens >= last.tokens {
		if now.tokens == last.tokens && !failed {
			// A command that Claude answers without a model, such as /context,
			// reports no model time instead of the total. Nothing was used, so
			// the next turn still counts from the result before.
			m.turns = append(m.turns, nil)
			return
		}
		now.known = false // the time is no total, and what it hides is unknown
	}
	if now.duration == 0 && now.tokens > 0 {
		now.known = false // likewise, without a result to compare it with
	}
	m.last, m.resumed = now, false
	tokens, duration := now.tokens-last.tokens, now.duration-last.duration
	measured := now.known && last.known && (last.session == "" || last.session == now.session) && tokens >= 0 && duration >= 0
	if resumed {
		// Some versions go on counting after a restart and some begin again.
		// Only the count since the last result can tell.
		since, ok := counts.Since.output()
		measured = measured && ok && since == tokens
	}
	// A turn that failed can have model time without its tokens.
	if failed {
		measured = false
	}
	var u *Usage
	if measured {
		u = &Usage{OutputTokens: &tokens, ModelMs: &duration}
		a, b := last.taken, now.taken
		// A new session has no result yet: it starts at nothing.
		if input, cached, kept := b.input-a.input, b.cached-a.cached, b.kept-a.kept; b.known && (a.known || last.session == "") && input >= 0 && cached >= 0 && kept >= 0 {
			u.InputTokens, u.CacheReadTokens, u.CacheWriteTokens = &input, &cached, &kept
		}
	}
	m.turns = append(m.turns, u)
}

// claudeLineBytes is the longest line the transport reads.
const claudeLineBytes = 16 << 20

// meteredStdout shows the meter every line before the transport gets its end.
type meteredStdout struct {
	io.Reader
	meter *claudeMeter
	begun []byte // a line whose end has not come yet
}

func (r *meteredStdout) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	rest := b[:n]
	for {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		if len(r.begun) == 0 {
			r.meter.line(rest[:i])
		} else {
			r.meter.line(append(r.begun, rest[:i]...))
			r.begun = r.begun[:0]
		}
		rest = rest[i+1:]
	}
	// The transport gives up on a longer line, so its end is of no use.
	if len(r.begun)+len(rest) <= claudeLineBytes {
		r.begun = append(r.begun, rest...)
	}
	if err != nil && len(r.begun) > 0 {
		r.meter.line(r.begun)
		r.begun = nil
	}
	return n, err
}

var _ SessionDriver = (*ClaudeSession)(nil)
