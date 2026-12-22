package codexrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

const (
	// replyWait bounds the wait for a reply. Codex replies when it has taken a
	// request, not when the work is done, so this is not a limit on a turn.
	replyWait = time.Minute
	// stopGrace is how long Codex may use to end by itself after its input
	// closed; stopWait bounds the whole stop.
	stopGrace = time.Second
	stopWait  = 6 * time.Second

	maxItems      = 256  // tool calls remembered at one time
	summaryLimit  = 160  // characters of a tool call or a good result
	failureLimit  = 2000 // characters of a failed result
	endTextLimit  = 300  // characters of the reason why Codex ended
	answerTimeout = 10 * time.Second
	maxLimits     = 32 // named limits remembered at one time
)

// ErrSignIn means that Codex itself said its sign-in is not accepted.
var ErrSignIn = errors.New("Codex needs a sign-in")

// quietEvents are not read here. Codex is asked not to send them, because long
// command output would otherwise fill the queue of a slow host.
var quietEvents = []string{
	"item/commandExecution/outputDelta", "item/fileChange/outputDelta",
	"item/reasoning/textDelta", "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded",
	"turn/diff/updated",
}

// Options is what a session tells Codex about Marshal.
type Options struct{ Version string }

// Session is the SessionDriver of Codex over `codex app-server`. Each
// generation is one server process with one thread. It never uses `codex exec`,
// so a message cannot be repeated on that way.
type Session struct {
	options Options
	runner  chattransport.Runner
	out     chan chattransport.Observation
	life    context.Context // ends with Close
	end     context.CancelFunc
	wg      sync.WaitGroup // everything that can write to out, and launches

	closeOnce sync.Once
	closeErr  error

	mu        sync.Mutex
	session   chattransport.Session
	started   bool
	launching bool
	closed    bool
	next      uint64      // number of the next generation
	cur       *generation // the last one that got a thread
	last      *generation // the last process, with or without a thread
}

// generation is one server process.
type generation struct {
	s      *Session
	proc   chattransport.Process
	client *Client
	halt   func() // asks the process to end
	halted chan struct{}
	reaped chan struct{}
	exit   string // why it ended, "" for a clean end; read it after reaped

	// Set before the first event is read.
	number uint64
	thread string

	// Session.mu guards these.
	over   bool // it takes no more work
	turn   *turn
	asks   map[string]*pendingAsk
	askSeq int
	limits accountLimits

	items map[string]item // running tool calls; only the reader of events uses it
}

// turn is the owner's running turn.
type turn struct {
	owner chattransport.TurnID
	bound chan struct{} // closed when the request that starts it is settled

	id       string     // Codex's own ID; Session.mu guards it
	stopping bool       // the owner interrupted it; Session.mu guards it
	failure  *TurnError // the last error; only the reader of events uses it
}

// NewSession returns an unstarted Codex driver.
func NewSession(o Options, d chattransport.DriverOptions) *Session {
	if d.Runner == nil {
		d.Runner = chattransport.ExecRunner{}
	}
	if d.Generation == 0 {
		d.Generation = 1
	}
	s := &Session{options: o, runner: d.Runner, next: d.Generation, out: make(chan chattransport.Observation, 512)}
	s.life, s.end = context.WithCancel(context.Background())
	return s
}

func (s *Session) Capabilities() chattransport.Capabilities {
	return chattransport.Capabilities{Steer: true, Interrupt: true, Permissions: true, Resume: true, Limits: true}
}

func (s *Session) Events() <-chan chattransport.Observation { return s.out }

func (s *Session) Start(ctx context.Context, session chattransport.Session) error {
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	case s.started || s.launching:
		s.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrAlreadyStarted)
	}
	s.launching = true
	s.wg.Add(1)
	s.mu.Unlock()
	return s.launch(ctx, session)
}

func (s *Session) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	if strings.TrimSpace(ref.ID) == "" {
		return chattransport.Refuse(errors.New("no session to resume"))
	}
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	case !s.started || s.launching:
		s.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrNotRunning)
	}
	s.launching = true
	s.wg.Add(1)
	s.cur.finishLocked()
	session := s.session
	s.mu.Unlock()
	session.SessionID = ref.ID
	return s.launch(ctx, session)
}

// launch starts one process and opens its thread. The caller has set launching,
// which keeps every other launch and every turn out, and added to wg.
func (s *Session) launch(ctx context.Context, session chattransport.Session) error {
	defer s.wg.Done()
	err := s.tryLaunch(ctx, session)
	if err == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.launching = false
	if s.closed {
		err = chattransport.ErrDriverClosed
	}
	// No turn can have reached a process that has no thread.
	return chattransport.Refuse(err)
}

func (s *Session) tryLaunch(ctx context.Context, session chattransport.Session) error {
	if strings.TrimSpace(session.Binary) == "" {
		return fmt.Errorf("%w: no codex binary", chattransport.ErrUnqualified)
	}
	if !filepath.IsAbs(session.Dir) {
		return errors.New("the session needs an absolute folder")
	}
	args, want, err := serverArgs(session.Args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.life, cancel)()

	// Two processes must never continue one thread, so the one before has to be
	// gone. What it still says is passed on under its own number.
	s.mu.Lock()
	before := s.last
	s.mu.Unlock()
	if before != nil {
		if err := before.stop(ctx); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// The process outlives this call, so it does not get the caller's ctx.
	life, release := context.WithCancel(context.WithoutCancel(ctx))
	proc, err := s.runner.Start(life, session.Binary, session.Dir, args, session.Env)
	if err != nil {
		release()
		return fmt.Errorf("start Codex: %w", err)
	}
	g := &generation{
		s: s, proc: proc, client: New(proc.Stdin(), proc.Stdout(), approvalRequests...),
		halted: make(chan struct{}), reaped: make(chan struct{}),
		asks: map[string]*pendingAsk{}, items: map[string]item{},
	}
	g.halt = sync.OnceFunc(func() { close(g.halted) })
	s.mu.Lock()
	s.last = g
	s.mu.Unlock()
	go g.reap(release)

	model, err := g.open(ctx, session, want)
	if err != nil {
		stopErr := g.stop(context.Background())
		if stopErr == nil && errors.Is(err, ErrLost) && g.exit != "" {
			return fmt.Errorf("Codex ended before it opened a session: %s", g.exit)
		}
		return errors.Join(err, stopErr)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.Join(chattransport.ErrDriverClosed, g.stop(context.Background()))
	}
	g.number = s.next
	s.next++
	s.cur, s.session, s.started, s.launching = g, session, true, false
	s.wg.Add(1)
	s.mu.Unlock()
	go g.run(want.model, model)
	return nil
}

// settings are the launch options whose effect can be checked in the reply.
type settings struct{ model, sandbox, approval string }

// configKeys gives the configuration key of each option that app-server only
// takes as configuration.
var configKeys = map[string]string{
	"-m": "model", "--model": "model",
	"-s": "sandbox_mode", "--sandbox": "sandbox_mode",
	"-a": "approval_policy", "--ask-for-approval": "approval_policy",
}

// serverArgs turns the launch options of the Codex command line into options of
// its app-server, which knows fewer of them. An option that cannot be carried
// over refuses the launch: dropping it could remove a limit.
func serverArgs(args []string) ([]string, settings, error) {
	out := []string{"app-server"}
	config := map[string]string{}
	for i := 0; i < len(args); i++ {
		name, value, given := strings.Cut(args[i], "=")
		key := configKeys[name]
		switch {
		case args[i] == "--strict-config":
			out = append(out, name)
			continue
		case key != "", name == "-c", name == "--config", name == "--enable", name == "--disable":
		default:
			return nil, settings{}, fmt.Errorf("%w: codex app-server has no launch option %s", chattransport.ErrUnqualified, chattransport.OneLine(name, 80))
		}
		if !given {
			if i++; i == len(args) {
				return nil, settings{}, fmt.Errorf("%w: the launch option %s has no value", chattransport.ErrUnqualified, name)
			}
			value = args[i]
		}
		if key != "" {
			quoted, _ := json.Marshal(value) // also a TOML string
			name, value = "-c", key+"="+string(quoted)
		}
		out = append(out, name, value)
		if name == "-c" || name == "--config" {
			key, text, _ := strings.Cut(value, "=")
			config[strings.TrimSpace(key)] = plainValue(text)
		}
	}
	return out, settings{config["model"], config["sandbox_mode"], config["approval_policy"]}, nil
}

// plainValue reads a configuration value that is one word or string. Anything
// else gives "".
func plainValue(text string) string {
	text = strings.TrimSpace(text)
	var s string
	switch {
	case json.Unmarshal([]byte(text), &s) == nil:
		return s
	case len(text) > 1 && text[0] == '\'' && text[len(text)-1] == '\'':
		return text[1 : len(text)-1]
	case strings.ContainsAny(text, "\"'{[ "):
		return ""
	}
	return text
}

// sandboxNames gives the reply's name of each sandbox mode.
var sandboxNames = map[string]string{
	"read-only": "readOnly", "workspace-write": "workspaceWrite", "danger-full-access": "dangerFullAccess",
}

// open greets the server and starts or continues the thread. It returns the
// model.
func (g *generation) open(ctx context.Context, session chattransport.Session, want settings) (string, error) {
	version := g.s.options.Version
	if version == "" {
		version = "unknown"
	}
	if _, err := g.request(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "marshal", "title": "Marshal", "version": version},
		"capabilities": map[string]any{"optOutNotificationMethods": quietEvents},
	}); err != nil {
		return "", named(err)
	}
	if err := g.client.Notify(ctx, "initialized", nil); err != nil {
		return "", err
	}

	// Codex can hand approvals to a model instead of a person, and does so by
	// default for some accounts. Only the owner approves here.
	//
	// The folder of a new thread is that of the process, and the sandbox comes
	// with the launch options. Naming them here as well could make Codex record
	// the project as trusted in the owner's own configuration.
	params := map[string]any{"approvalsReviewer": "user"}
	if want.model != "" {
		params["model"] = want.model // a continued thread keeps its old one otherwise
	}
	method := "thread/start"
	if session.SessionID != "" {
		method = "thread/resume"
		params["threadId"] = session.SessionID
		params["cwd"] = session.Dir
		params["excludeTurns"] = true // the host has the history
	}
	raw, err := g.request(ctx, method, params)
	if err != nil {
		return "", named(err)
	}
	var reply struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		Model    string          `json:"model"`
		Dir      string          `json:"cwd"`
		Reviewer string          `json:"approvalsReviewer"`
		Approval json.RawMessage `json:"approvalPolicy"`
		Sandbox  struct {
			Type string `json:"type"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", fmt.Errorf("%w: the reply to %s is unreadable", chattransport.ErrUnqualified, method)
	}
	var approval string
	_ = json.Unmarshal(reply.Approval, &approval)
	switch {
	case reply.Thread.ID == "":
		return "", fmt.Errorf("%w: the reply to %s names no thread", chattransport.ErrUnqualified, method)
	case session.SessionID != "" && reply.Thread.ID != session.SessionID:
		return "", fmt.Errorf("Codex opened session %s instead of %s", chattransport.OneLine(reply.Thread.ID, 80), session.SessionID)
	case reply.Reviewer != "user":
		return "", fmt.Errorf("%w: Codex does not leave approvals to the owner (reviewer %q)", chattransport.ErrUnqualified, chattransport.OneLine(reply.Reviewer, 80))
	case want.sandbox != "" && (reply.Sandbox.Type == "" || reply.Sandbox.Type != sandboxNames[want.sandbox]):
		return "", fmt.Errorf("%w: Codex uses the sandbox %q instead of %s", chattransport.ErrUnqualified, chattransport.OneLine(reply.Sandbox.Type, 80), want.sandbox)
	case want.approval != "" && approval != want.approval:
		return "", fmt.Errorf("%w: Codex uses the approval policy %q instead of %s", chattransport.ErrUnqualified, chattransport.OneLine(string(reply.Approval), 80), want.approval)
	case !sameFolder(reply.Dir, session.Dir):
		return "", fmt.Errorf("Codex opened the session in another folder: %s", chattransport.OneLine(reply.Dir, 200))
	}
	g.thread = reply.Thread.ID
	return reply.Model, nil
}

func sameFolder(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	realA, errA := filepath.EvalSymlinks(a)
	realB, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && realA == realB
}

// request is Request with a limit, because a server that lives and stays silent
// is not a lost connection.
func (g *generation) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, replyWait)
	defer cancel()
	return g.client.Request(ctx, method, params)
}

// named adds that the owner has to sign in, when Codex said so.
func named(err error) error {
	if SignInFailure(err) {
		return fmt.Errorf("%w: %w", ErrSignIn, err)
	}
	return err
}

// refused reports whether Codex cannot have acted on a request.
func refused(err error) bool {
	var no *Error
	return errors.As(err, &no) || errors.Is(err, ErrNotSent)
}

// verdict says what the error of a request means for the host.
func verdict(what string, err error) error {
	switch {
	case err == nil:
		return nil
	case !refused(err):
		return fmt.Errorf("%s is uncertain: %w", what, err)
	case errors.Is(err, ErrLost):
		return chattransport.Refuse(fmt.Errorf("%w: %w", chattransport.ErrNotRunning, err))
	}
	return chattransport.Refuse(named(err))
}

// stop ends the process and waits until it is reaped.
func (g *generation) stop(ctx context.Context) error {
	g.halt()
	timer := time.NewTimer(stopWait)
	defer timer.Stop()
	select {
	case <-g.reaped:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("the previous Codex process has not ended: %w", ctx.Err())
	case <-timer.C:
		return errors.New("the Codex process has not ended")
	}
}

// reap waits for the end of the connection or for halt, lets Codex finish what
// it is saying, and makes sure that the process is gone.
func (g *generation) reap(release context.CancelFunc) {
	select {
	case <-g.client.Lost():
	case <-g.halted:
		g.client.stop(ErrClosed, false) // closes its input and keeps reading
	}
	var killed atomic.Bool
	kill := func() {
		killed.Store(true)
		_ = g.proc.Kill()
	}
	// The output is read to its end before Wait, which may close it.
	select {
	case <-g.client.ended:
	case <-time.After(stopGrace):
		kill()
		select {
		case <-g.client.ended:
		case <-time.After(stopGrace): // something else holds the output open
		}
	}
	g.client.Close()
	timer := time.AfterFunc(stopGrace, kill)
	err := g.proc.Wait()
	timer.Stop()
	release()

	cause := g.client.Err()
	ours := errors.Is(cause, ErrFrameTooLarge) || errors.Is(cause, ErrBacklog)
	switch {
	case ours, errors.Is(cause, ErrProtocol) && (err == nil || killed.Load()):
		g.exit = cause.Error()
	case err != nil:
		// A crash can cut a line in half, which then looks like a broken one.
		g.exit = err.Error()
	}
	close(g.reaped)
}

// finishLocked ends the generation for new work. The turn it leaves open is
// named by its last event.
func (g *generation) finishLocked() {
	g.over = true
	clear(g.asks)
}

// run passes on what the server says, in its order, until the connection ends.
func (g *generation) run(wanted, model string) {
	s := g.s
	defer s.wg.Done()
	g.event(nil, chattransport.Event{Kind: chattransport.EventSession, SessionID: g.thread, Model: model})
	if wanted != "" && model != wanted {
		g.modelChanged(nil, wanted, model)
	}
	for {
		m, err := g.client.Next(context.Background())
		if err != nil {
			break
		}
		g.handle(m)
	}
	s.mu.Lock()
	g.finishLocked()
	t := g.turn
	s.mu.Unlock()
	if t != nil {
		<-t.bound // its request fails with the connection
		s.mu.Lock()
		t = g.turn // nil when its sender is told that it never left
		s.mu.Unlock()
	}
	select {
	case <-g.reaped:
	case <-s.life.Done():
		return
	}
	text := "Codex exited"
	if t != nil {
		text += " before completing message " + string(t.owner)
	}
	if g.exit != "" {
		text += ": " + chattransport.OneLine(g.exit, endTextLimit)
	}
	g.event(t, chattransport.Event{Kind: chattransport.EventExit, Text: text, IsError: t != nil || g.exit != ""})
}

// usableLocked returns the generation that takes work.
func (s *Session) usableLocked() (*generation, error) {
	if s.closed {
		return nil, chattransport.Refuse(chattransport.ErrDriverClosed)
	}
	if s.launching || s.cur == nil || s.cur.over {
		return nil, chattransport.Refuse(chattransport.ErrNotRunning)
	}
	return s.cur, nil
}

func input(text string) []map[string]any {
	return []map[string]any{{"type": "text", "text": text}}
}

func (s *Session) Send(ctx context.Context, m chattransport.Turn, how chattransport.Delivery) error {
	if m.ID == "" || strings.TrimSpace(m.Text) == "" {
		return chattransport.Refuse(errors.New("a message needs an ID and text"))
	}
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	if how.Steer != "" {
		return s.steer(ctx, m, how.Steer)
	}
	s.mu.Lock()
	g, err := s.usableLocked()
	if err == nil && g.turn != nil {
		err = chattransport.Refuse(fmt.Errorf("%w: message %s", chattransport.ErrTurnBusy, g.turn.owner))
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	t := &turn{owner: chattransport.TurnID(m.ID), bound: make(chan struct{})}
	g.turn = t
	s.wg.Add(1)
	s.mu.Unlock()

	// The reply names the turn, so it is awaited even when the caller leaves.
	sent := make(chan error)
	go func() {
		defer s.wg.Done()
		err := g.begin(t, m)
		select {
		case sent <- err:
		case <-ctx.Done():
			if errors.Is(err, chattransport.ErrRefused) {
				// The caller was told that the outcome is open. This is no
				// result of the turn, so what follows stays with the owner.
				g.event(t, chattransport.Event{Kind: chattransport.EventError, IsError: true, Text: "Codex did not take message " + m.ID + ": " + err.Error()})
			}
		}
	}()
	select {
	case err := <-sent:
		return err
	case <-ctx.Done():
		return verdict("delivery of message "+m.ID, ctx.Err())
	}
}

// begin starts the turn and learns Codex's ID for it.
func (g *generation) begin(t *turn, m chattransport.Turn) error {
	raw, err := g.request(context.Background(), "turn/start", map[string]any{
		"threadId": g.thread, "clientUserMessageId": m.ID, "input": input(m.Text),
	})
	var reply struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err == nil && (json.Unmarshal(raw, &reply) != nil || reply.Turn.ID == "") {
		err = errors.New("the reply names no turn")
	}
	g.s.mu.Lock()
	t.id = reply.Turn.ID
	if err != nil && refused(err) {
		g.turn = nil
	}
	g.s.mu.Unlock()
	close(t.bound)
	return verdict("delivery of message "+m.ID, err)
}

// steady returns the named running turn once Codex's ID for it is known.
func (s *Session) steady(ctx context.Context, owner chattransport.TurnID) (*generation, *turn, error) {
	gone := chattransport.Refuse(fmt.Errorf("%w: turn %s", chattransport.ErrNotRunning, owner))
	s.mu.Lock()
	g, err := s.usableLocked()
	if err != nil {
		s.mu.Unlock()
		return nil, nil, err
	}
	t := g.turn
	s.mu.Unlock()
	if t == nil || t.owner != owner {
		return nil, nil, gone
	}
	select {
	case <-t.bound:
	case <-ctx.Done():
		return nil, nil, chattransport.Refuse(ctx.Err())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if g.over || g.turn != t || t.id == "" {
		return nil, nil, gone
	}
	return g, t, nil
}

// steer adds a message to the running turn. Codex refuses it when another turn
// runs by then.
func (s *Session) steer(ctx context.Context, m chattransport.Turn, owner chattransport.TurnID) error {
	g, t, err := s.steady(ctx, owner)
	if err != nil {
		return err
	}
	s.mu.Lock()
	id, stopping := t.id, t.stopping
	s.mu.Unlock()
	if stopping {
		return chattransport.Refuse(fmt.Errorf("%w: turn %s was interrupted", chattransport.ErrNotRunning, owner))
	}
	raw, err := g.request(ctx, "turn/steer", map[string]any{
		"threadId": g.thread, "expectedTurnId": id, "clientUserMessageId": m.ID, "input": input(m.Text),
	})
	var reply struct {
		TurnID string `json:"turnId"`
	}
	if err == nil && (json.Unmarshal(raw, &reply) != nil || reply.TurnID != id) {
		err = errors.New("Codex confirmed another turn")
	}
	return verdict("delivery of message "+m.ID, err)
}

func (s *Session) Interrupt(ctx context.Context, owner chattransport.TurnID) error {
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	g, t, err := s.steady(ctx, owner)
	if err != nil {
		return err
	}
	s.mu.Lock()
	first := !t.stopping
	t.stopping = true // from here on nothing of this turn can be allowed
	s.mu.Unlock()
	_, err = g.request(ctx, "turn/interrupt", map[string]string{"threadId": g.thread, "turnId": t.id})
	s.mu.Lock()
	var open []*pendingAsk
	if err != nil && refused(err) {
		if first {
			t.stopping = false
		}
	} else {
		open = g.takeAsksLocked(func(a *pendingAsk) bool { return a.turn == t })
	}
	s.mu.Unlock()
	for _, a := range open {
		a.dismiss()
	}
	return verdict("the interrupt of turn "+string(owner), err)
}

func (s *Session) Fork(context.Context, chattransport.SessionRef) (chattransport.SessionRef, error) {
	return chattransport.SessionRef{}, chattransport.Unsupported("codex", "copying a session")
}

// Limits returns what the running process has reported by itself. It asks Codex
// for nothing, so it can be called at any time and does not count as a read of
// the limits. Before the first report they are unknown. The caller knows whose
// Codex home it is and adds the account's label.
func (s *Session) Limits(ctx context.Context) (usage.Quota, error) {
	if err := ctx.Err(); err != nil {
		return usage.Quota{}, chattransport.Refuse(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.usableLocked()
	if err != nil {
		return usage.Quota{}, err
	}
	return g.limits.quota(time.Now()), nil
}

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		g := s.last
		if g != nil {
			g.finishLocked()
		}
		s.mu.Unlock()
		s.end()
		if g != nil {
			s.closeErr = g.stop(context.Background())
		}
		s.wg.Wait()
		close(s.out)
	})
	return s.closeErr
}

func (g *generation) emit(o chattransport.Observation) {
	o.Generation = g.number
	select {
	case g.s.out <- o:
	case <-g.s.life.Done():
	}
}

func (g *generation) event(t *turn, e chattransport.Event) {
	o := chattransport.Observation{Call: e.ToolID, Event: &e}
	if t != nil {
		o.Turn = t.owner
		e.TurnID = string(t.owner)
	}
	g.emit(o)
}

// running returns the owner's turn that m belongs to, or nil. Codex also runs
// turns of its own; they never change the state of the owner's.
func (g *generation) running(m Message) *turn {
	s := g.s
	s.mu.Lock()
	t := g.turn
	s.mu.Unlock()
	if t == nil || m.TurnID == "" {
		return nil
	}
	<-t.bound // events can come before the reply that names the turn
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.id == "" && m.Method == "turn/started" {
		t.id = m.TurnID // that reply never came
	}
	if g.turn != t || t.id != m.TurnID {
		return nil
	}
	return t
}

// handle takes one message of the server. Threads of sub-agents share the
// connection: they are not part of this conversation, but their approval
// requests are, and those need to know what they are about.
func (g *generation) handle(m Message) {
	own := m.ThreadID == "" || m.ThreadID == g.thread
	switch m.Method {
	case "serverRequest/resolved":
		g.resolved(m)
	case "item/started", "item/completed":
		g.item(m, own)
	case "item/fileChange/patchUpdated":
		var in struct {
			ItemID  string   `json:"itemId"`
			Changes []change `json:"changes"`
		}
		if json.Unmarshal(m.Params, &in) == nil {
			i := g.items[m.ThreadID+"\x00"+in.ItemID]
			i.Type, i.Changes = "fileChange", in.Changes
			g.remember(m.ThreadID, in.ItemID, i)
		}
	default:
		if m.Request != nil {
			g.asked(m, own)
		} else if own {
			g.progress(m)
		}
	}
}

func (g *generation) progress(m Message) {
	switch m.Method {
	case "turn/started":
		g.running(m)
	case "item/agentMessage/delta":
		var in struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(m.Params, &in) == nil && in.Delta != "" {
			g.event(g.running(m), chattransport.Event{Kind: chattransport.EventTextDelta, MessageID: m.TurnID + ":" + in.ItemID, Text: in.Delta})
		}
	case "error":
		// It never ends the turn: that is what turn/completed is for.
		var in struct {
			Error TurnError `json:"error"`
			Retry bool      `json:"willRetry"`
		}
		_ = json.Unmarshal(m.Params, &in)
		t := g.running(m)
		if t != nil && !in.Retry {
			t.failure = &in.Error
		}
		text := named(&in.Error).Error()
		if in.Retry {
			text = "Codex tries again: " + chattransport.OneLine(in.Error.Message, endTextLimit)
		}
		g.event(t, chattransport.Event{Kind: chattransport.EventError, IsError: true, Text: text})
	case "model/rerouted":
		var in struct {
			From string `json:"fromModel"`
			To   string `json:"toModel"`
		}
		_ = json.Unmarshal(m.Params, &in)
		g.modelChanged(g.running(m), in.From, in.To)
	case "turn/completed":
		g.completed(m)
	case "account/rateLimits/updated":
		var in struct {
			Limits limitUpdate `json:"rateLimits"`
		}
		if json.Unmarshal(m.Params, &in) == nil {
			g.s.mu.Lock()
			g.limits.merge(in.Limits, time.Now())
			g.s.mu.Unlock()
		}
	case "account/updated":
		var in struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(m.Params, &in)
		if in.Reason != sameAccount {
			g.s.mu.Lock()
			g.limits = accountLimits{foreign: true}
			g.s.mu.Unlock()
		}
	case "thread/closed":
		if m.ThreadID != "" {
			g.halt() // nothing more can come from it
		}
	}
}

// sameAccount is the reason of an "account/updated" event that only says that
// the sign-in is ready. Every other one follows a login, a logout or a switch.
const sameAccount = "workspaceRoutingReady"

// accountLimits is what one process said about the limits of its account.
type accountLimits struct {
	// foreign means that the sign-in changed while the process ran. A report
	// does not name its account, so none is used from then on.
	foreign bool
	windows []limitWindow
	plan    string
	planAt  time.Time
}

// limitWindow is a window and the place it has in Codex's report.
type limitWindow struct {
	place string
	usage.Window
}

// limitUpdate is a report of one limit. It is sparse: a value that is missing
// or null is not known at the moment, and does not clear an earlier one.
type limitUpdate struct {
	ID        string       `json:"limitId"`
	Model     string       `json:"normalModelSlug"`
	Plan      string       `json:"planType"`
	Primary   *limitValues `json:"primary"`
	Secondary *limitValues `json:"secondary"`
}

type limitValues struct {
	Used     *float64 `json:"usedPercent"`
	Minutes  int64    `json:"windowDurationMins"`
	ResetsAt int64    `json:"resetsAt"`
}

func (l *accountLimits) merge(in limitUpdate, now time.Time) {
	if l.foreign {
		return
	}
	if usage.PlanLabel("codex", in.Plan) != "" {
		l.plan, l.planAt = in.Plan, now
	}
	id := in.ID
	switch {
	case id == "codex":
		id = "" // the main limit, as in the other readers
	case id != "" && !plainName(id):
		return
	}
	if !plainName(in.Model) {
		in.Model = ""
	}
	l.mergeWindow(id, in.Model, "primary", in.Primary, now)
	l.mergeWindow(id, in.Model, "secondary", in.Secondary, now)
}

func (l *accountLimits) mergeWindow(id, model, place string, in *limitValues, now time.Time) {
	if in == nil || in.Used == nil || *in.Used < 0 || *in.Used > 100 {
		return
	}
	length := time.Duration(0)
	if in.Minutes > 0 && in.Minutes <= int64(math.MaxInt64/time.Minute) {
		length = time.Duration(in.Minutes) * time.Minute
	}
	// A window is known by its length, because a plan can have the weekly one
	// in either place.
	at := slices.IndexFunc(l.windows, func(w limitWindow) bool {
		if length > 0 && w.Duration > 0 {
			return w.LimitID == id && w.Duration == length
		}
		return w.LimitID == id && w.place == place
	})
	var old limitWindow
	if at >= 0 {
		old = l.windows[at]
	}
	w := limitWindow{place, usage.Window{
		LeftPercent: 100 - *in.Used, Duration: length, ObservedAt: now, From: "codex app-server",
		LimitID: id, LimitModel: model,
	}}
	if length == 0 {
		w.Duration = old.Duration
	}
	if w.LimitModel == "" {
		w.LimitModel = old.LimitModel
	}
	switch {
	case in.ResetsAt > 0:
		w.ResetsAt = time.Unix(in.ResetsAt, 0)
	case old.ResetsAt.After(now):
		w.ResetsAt = old.ResetsAt
	default:
		return // without a reset nobody can tell how long the figure holds
	}
	// A full window that has not begun does not end a period that still runs.
	// The other readers of these limits keep to the same rule.
	if old.LeftPercent < 100 && old.ResetsAt.After(now) && (usage.Quota{}).WindowNotStarted(w.Window, now) {
		return
	}
	w.Label = limitLabel(id, place, w.Duration)
	for i := range l.windows { // the place now belongs to this window
		if i != at && l.windows[i].LimitID == id && l.windows[i].place == place {
			l.windows[i].place = ""
		}
	}
	switch {
	case at >= 0:
		l.windows[at] = w
	case len(l.windows) < 2*maxLimits:
		l.windows = append(l.windows, w)
	}
}

// limitLabel names a window as the other readers do. Codex's free text can
// contain account data, so it is never used for a label.
func limitLabel(id, place string, length time.Duration) string {
	label := place
	if length > 0 {
		label = usage.HumaneWindow(fmt.Sprintf("%dm", length/time.Minute))
	}
	switch id {
	case "":
		return label
	case "codex_bengalfox":
		return "GPT-5.3-Codex-Spark · " + label
	}
	return "Other Codex limit · " + label
}

// plainName reports whether text is a short name without spaces or signs that
// could carry something else.
func plainName(text string) bool {
	return text != "" && len(text) <= 64 && !strings.ContainsFunc(text, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_.", c))
	})
}

func (l *accountLimits) quota(now time.Time) usage.Quota {
	q := usage.Quota{Provider: "codex", ReadAt: now, Reason: usage.ReasonNotReported}
	if l.foreign {
		q.Err = "The Codex sign-in changed after this session began"
		return q
	}
	if q.Plan = usage.PlanLabel("codex", l.plan); q.Plan != "" {
		q.PlanAsOf = l.planAt
	}
	for _, w := range l.windows {
		q.Windows = append(q.Windows, w.At(now))
		if w.ObservedAt.After(q.AsOf) {
			q.AsOf = w.ObservedAt
		}
	}
	if len(q.Windows) > 0 {
		q.Known, q.Reason, q.From = true, "", "codex app-server"
		q.Stale = q.CodexStaleAt(now)
	}
	return q
}

// modelChanged tells the owner that another model answers than the chosen one.
func (g *generation) modelChanged(t *turn, from, to string) {
	g.event(t, chattransport.Event{Kind: chattransport.EventError, Text: fmt.Sprintf("Codex uses the model %s instead of %s",
		chattransport.OneLine(to, 80), chattransport.OneLine(from, 80))})
}

// completed ends the owner's turn. Nothing else gives it a result.
func (g *generation) completed(m Message) {
	t := g.running(m)
	if t == nil {
		return
	}
	var in struct {
		Turn struct {
			Status string     `json:"status"`
			Error  *TurnError `json:"error"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(m.Params, &in)
	e := chattransport.Event{Kind: chattransport.EventResult, SessionID: g.thread, IsError: true}
	switch in.Turn.Status {
	case "completed":
		e.IsError = false
	case "interrupted":
		e.Text = "interrupted"
	case "failed":
		failure := in.Turn.Error
		if failure == nil {
			failure = t.failure
		}
		if failure == nil {
			failure = &TurnError{Message: "no reason given"}
		}
		e.Text = named(failure).Error()
	default:
		e.Text = "the turn ended with an unknown status: " + chattransport.OneLine(in.Turn.Status, 80)
	}
	g.s.mu.Lock()
	g.turn = nil
	g.takeAsksLocked(func(a *pendingAsk) bool { return a.own && a.turn == t })
	g.s.mu.Unlock()
	maps.DeleteFunc(g.items, func(key string, _ item) bool { return strings.HasPrefix(key, g.thread+"\x00") })
	g.event(t, e)
}

// item is one step of a turn. Kinds of steps share names for different things,
// so what does not fit is left empty.
type item struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Status    string          `json:"status"`
	Text      string          `json:"text"`
	Command   string          `json:"command"`
	Output    string          `json:"aggregatedOutput"`
	ExitCode  *int            `json:"exitCode"`
	Changes   []change        `json:"changes"`
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Prompt    string          `json:"prompt"`
	Query     string          `json:"query"`
	Error     struct {
		Message string `json:"message"`
	} `json:"error"`
}

// call names a tool call. Other steps give "".
func (i item) call() (name, input string) {
	switch i.Type {
	case "commandExecution":
		return toolShell, chattransport.OneLine(i.Command, summaryLimit)
	case "fileChange":
		return toolPatch, chattransport.OneLine(describeChanges(i.Changes), summaryLimit)
	case "mcpToolCall":
		return "mcp__" + chattransport.OneLine(i.Server, 80) + "__" + chattransport.OneLine(i.Tool, 80), chattransport.Summarize(i.Arguments, summaryLimit)
	case "dynamicToolCall":
		return "tool " + chattransport.OneLine(i.Tool, 80), chattransport.Summarize(i.Arguments, summaryLimit)
	case "collabAgentToolCall":
		return "agent", chattransport.OneLine(i.Tool+" "+i.Prompt, summaryLimit)
	case "webSearch":
		return "web_search", chattransport.OneLine(i.Query, summaryLimit)
	}
	return "", ""
}

func (i item) result() (text string, failed bool) {
	failed = i.Status == "failed" || i.Status == "declined" || i.Status == "interrupted"
	if !failed {
		return chattransport.OneLine(i.Output, summaryLimit), false
	}
	text = i.Status
	if i.ExitCode != nil {
		text = fmt.Sprintf("exit code %d", *i.ExitCode)
	}
	for _, more := range []string{i.Error.Message, i.Output} {
		if strings.TrimSpace(more) != "" {
			text += ": " + more
		}
	}
	return chattransport.OneLine(text, failureLimit), true
}

func (g *generation) remember(thread, id string, i item) {
	if len(g.items) >= maxItems {
		clear(g.items)
	}
	g.items[thread+"\x00"+id] = i
}

func (g *generation) item(m Message, own bool) {
	var in struct {
		Item item `json:"item"`
	}
	_ = json.Unmarshal(m.Params, &in)
	i := in.Item
	if i.ID == "" {
		return
	}
	done := m.Method == "item/completed"
	key := m.ThreadID + "\x00" + i.ID
	_, seen := g.items[key]
	name, summary := i.call()
	if name != "" && !done {
		g.remember(m.ThreadID, i.ID, i)
	}
	if done {
		delete(g.items, key)
	}
	if !own {
		return
	}
	t := g.running(m)
	if name == "" {
		if done && (i.Type == "agentMessage" || i.Type == "plan") && strings.TrimSpace(i.Text) != "" {
			g.event(t, chattransport.Event{Kind: chattransport.EventText, MessageID: m.TurnID + ":" + i.ID, Text: i.Text})
		}
		return
	}
	if !seen {
		g.event(t, chattransport.Event{Kind: chattransport.EventToolUse, ToolID: i.ID, ToolName: name, ToolInput: summary})
	}
	if done {
		text, failed := i.result()
		g.event(t, chattransport.Event{Kind: chattransport.EventToolResult, ToolID: i.ID, Text: text, IsError: failed})
	}
}

var _ chattransport.SessionDriver = (*Session)(nil)
