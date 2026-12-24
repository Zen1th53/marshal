//go:build governed

package codexrpc

import (
	"context"
	"encoding/base64"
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
	"unicode"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/codexconfig"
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

	maxItems      = 256      // tool calls remembered at one time
	summaryLimit  = 160      // characters of a tool call or a good result
	recordLimit   = 16 << 10 // characters of a tool call for the record
	failureLimit  = 2000     // characters of a failed result
	endTextLimit  = 300      // characters of the reason why Codex ended
	answerTimeout = 10 * time.Second
	maxLimits     = 32 // named limits remembered at one time

	// picturesLimit bounds the pictures of one message. Codex sends a message
	// back in one line, and a line over the client's limit ends the session.
	picturesLimit = 20 << 20
)

// pictureTypes are the pictures Codex can read.
var pictureTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// ErrSignIn means that Codex itself said its sign-in is not accepted.
var ErrSignIn = errors.New("Codex needs a sign-in")

// quietEvents are not read here. Codex is asked not to send them, because long
// command output would otherwise fill the queue of a slow host.
var quietEvents = []string{
	"item/commandExecution/outputDelta", "item/fileChange/outputDelta",
	"item/reasoning/textDelta", "item/reasoning/summaryPartAdded",
}

const (
	// turnDiff brings all that a turn has changed in the files so far. One over
	// diffLimit is dropped before it waits for a slow host.
	turnDiff  = "turn/diff/updated"
	diffLimit = 4 << 20
)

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
	dir    string

	// Session.mu guards these.
	over   bool // it takes no more work
	turn   *turn
	late   *turn // one that Codex never answered; it can still begin
	asks   map[string]*pendingAsk
	askSeq int
	limits accountLimits

	known    knowledge
	choosing chan struct{} // holds one token while a choice is made

	// Only the reader of events uses these.
	items    map[string]item // running tool calls
	total    *counts         // tokens of the whole thread, nil when unknown
	thinking struct {
		item string
		part int
	}
}

// turn is the owner's running turn.
type turn struct {
	owner chattransport.TurnID
	bound chan struct{} // closed when the request that starts it is settled

	id       string   // Codex's own ID; Session.mu guards it
	stopping bool     // the owner interrupted it; Session.mu guards it
	dropped  []string // requests that nobody will answer; Session.mu guards it
	unnamed  bool     // Codex names it only when it begins
	pictures []map[string]any
	model    string // the one that answers; Session.mu guards it
	rerouted bool   // Codex went over to model by itself; Session.mu guards it

	// Only the reader of events uses these.
	failure     *TurnError // the last error
	base, total *counts    // tokens of the thread before it and now
	helped      bool       // helpers worked for it, and they count apart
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
	return chattransport.Capabilities{Steer: true, Interrupt: true, Permissions: true, Resume: true, Fork: true, Limits: true, Questions: true, Compact: true, Pictures: true, NoWithoutWords: true}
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
		asks: map[string]*pendingAsk{}, items: map[string]item{}, dir: session.Dir, choosing: make(chan struct{}, 1),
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
type settings struct {
	model, sandbox, approval string
	write                    map[string]any // of the sandbox workspace-write
}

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
	config, write := map[string]string{}, map[string]any{}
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
			if key = strings.TrimSpace(key); key == workspaceWrite || strings.HasPrefix(key, workspaceWrite+".") {
				// Its effect has to be checked, so it has to be understood.
				table, err := codexconfig.Parse(value)
				details, ok := table[workspaceWrite].(map[string]any)
				if err != nil || !ok {
					return nil, settings{}, fmt.Errorf("%w: the launch option %s cannot be read", chattransport.ErrUnqualified, workspaceWrite)
				}
				maps.Copy(write, details)
			}
			config[key] = plainValue(text)
		}
	}
	return out, settings{config["model"], config["sandbox_mode"], config["approval_policy"], write}, nil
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

// workspaceWrite is the configuration table of the sandbox of the same name.
const workspaceWrite = "sandbox_workspace_write"

// sandboxReply is the sandbox that Codex says a thread has.
type sandboxReply struct {
	Type       string   `json:"type"`
	Roots      []string `json:"writableRoots"`
	Network    bool     `json:"networkAccess"`
	NoTmpdir   bool     `json:"excludeTmpdirEnvVar"`
	NoSlashTmp bool     `json:"excludeSlashTmp"`
}

// differs says what about the sandbox is not as the launch asked for, or nothing.
// Codex may always write in dir, the folder of the thread, and does not name it.
func (r sandboxReply) differs(want settings, dir string) string {
	if want.sandbox == "" {
		return ""
	}
	if r.Type == "" || r.Type != sandboxNames[want.sandbox] {
		return fmt.Sprintf("Codex uses the sandbox %q instead of %s", chattransport.OneLine(r.Type, 80), want.sandbox)
	}
	if want.sandbox == "read-only" && r.Network {
		return "Codex lets commands use the network, which was not allowed"
	}
	if want.sandbox != "workspace-write" {
		return ""
	}
	for _, option := range []struct {
		key       string
		is        bool
		on, isOff string
	}{
		{"network_access", r.Network, "Codex lets commands use the network, which was not allowed", "Codex keeps commands from the network, which was allowed"},
		{"exclude_tmpdir_env_var", !r.NoTmpdir, "Codex may write in the folder for temporary files, which was not allowed", "Codex may not write in the folder for temporary files, which was allowed"},
		{"exclude_slash_tmp", !r.NoSlashTmp, "Codex may write in /tmp, which was not allowed", "Codex may not write in /tmp, which was allowed"},
	} {
		asked, named := want.write[option.key].(bool)
		if strings.HasPrefix(option.key, "exclude_") {
			asked = !asked
		}
		switch {
		case !named || option.is == asked:
		case option.is:
			return option.on
		default:
			return option.isOff
		}
	}
	roots, named := want.write["writable_roots"].([]any)
	if !named {
		return ""
	}
	asked := make([]string, len(roots))
	for i, root := range roots {
		asked[i], _ = root.(string)
	}
	in := func(list []string, folder string) bool {
		return sameFolder(folder, dir) || slices.ContainsFunc(list, func(f string) bool { return sameFolder(f, folder) })
	}
	for _, folder := range r.Roots {
		if !in(asked, folder) {
			return "Codex may write in " + chattransport.OneLine(folder, 200) + ", which was not allowed"
		}
	}
	for _, folder := range asked {
		if !in(r.Roots, folder) {
			return "Codex may not write in " + chattransport.OneLine(folder, 200) + ", which was allowed"
		}
	}
	return ""
}

// open greets the server and starts or continues the thread. It returns the
// model.
func (g *generation) open(ctx context.Context, session chattransport.Session, want settings) (string, error) {
	version := g.s.options.Version
	if version == "" {
		version = "unknown"
	}
	// Codex calls plan mode, its questions and a change of settings between two
	// messages experimental. A version without them refuses only these.
	greeting, err := g.request(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "marshal", "title": "Marshal", "version": version},
		"capabilities": map[string]any{"experimentalApi": true, "optOutNotificationMethods": quietEvents},
	})
	if err != nil {
		return "", named(err)
	}
	g.known.now.CLIVersion = cliVersion(greeting)
	if err := g.client.Notify(ctx, "initialized", nil); err != nil {
		return "", err
	}

	// Codex can hand approvals to a model instead of a person, and does so by
	// default for some accounts. Only the owner approves here.
	//
	// The folder of a new thread is that of the process, and its sandbox comes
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
		// A continued thread keeps the sandbox and the approvals it was saved
		// with, whatever the launch options say.
		if want.sandbox != "" {
			params["sandbox"] = want.sandbox
		}
		if want.approval != "" {
			params["approvalPolicy"] = want.approval
		}
	}
	raw, err := g.request(ctx, method, params)
	if err != nil {
		return "", named(err)
	}
	var reply struct {
		Thread struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"thread"`
		Model    string          `json:"model"`
		Level    string          `json:"reasoningEffort"`
		Dir      string          `json:"cwd"`
		Reviewer string          `json:"approvalsReviewer"`
		Approval json.RawMessage `json:"approvalPolicy"`
		Sandbox  sandboxReply    `json:"sandbox"`
		Mode     struct {
			Mode string `json:"mode"`
		} `json:"collaborationMode"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", fmt.Errorf("%w: the reply to %s is unreadable", chattransport.ErrUnqualified, method)
	}
	var approval string
	_ = json.Unmarshal(reply.Approval, &approval)
	other := reply.Sandbox.differs(want, session.Dir)
	switch {
	case reply.Thread.ID == "":
		return "", fmt.Errorf("%w: the reply to %s names no thread", chattransport.ErrUnqualified, method)
	case session.SessionID != "" && reply.Thread.ID != session.SessionID:
		return "", fmt.Errorf("Codex opened session %s instead of %s", chattransport.OneLine(reply.Thread.ID, 80), session.SessionID)
	case reply.Reviewer != "user":
		return "", fmt.Errorf("%w: Codex does not leave approvals to the owner (reviewer %q)", chattransport.ErrUnqualified, chattransport.OneLine(reply.Reviewer, 80))
	case other != "":
		return "", fmt.Errorf("%w: %s, so Marshal did not go on with it", chattransport.ErrUnqualified, other)
	case want.approval != "" && approval != want.approval:
		return "", fmt.Errorf("%w: Codex uses the approval policy %q instead of %s", chattransport.ErrUnqualified, chattransport.OneLine(string(reply.Approval), 80), want.approval)
	case !sameFolder(reply.Dir, session.Dir):
		return "", fmt.Errorf("Codex opened the session in another folder: %s", chattransport.OneLine(reply.Dir, 200))
	}
	g.thread = reply.Thread.ID
	f := &g.known.now
	f.Title = chattransport.OneLine(reply.Thread.Name, nameLimit)
	f.Model.Current, f.Level.Current, f.Mode.Current = reply.Model, reply.Level, reply.Mode.Mode
	if session.SessionID == "" {
		g.total = noCounts()
		if want.model == "" && reply.Model != "" {
			f.Model.ChosenBy = chattransport.ChosenByDefault
		}
	}
	return reply.Model, nil
}

// cliVersion reads the version from "client/1.2.3 (system)". The one inside a
// thread is that of the Codex that created it.
func cliVersion(greeting json.RawMessage) string {
	var in struct {
		Agent string `json:"userAgent"`
	}
	_ = json.Unmarshal(greeting, &in)
	_, rest, _ := strings.Cut(in.Agent, "/")
	if version, _, _ := strings.Cut(rest, " "); plainName(version) {
		return version
	}
	return ""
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
	g.ask(partModels, partAccount, partModes, partSkills, partServers)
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

// slash splits "/name rest" of the owner. The name is empty for other messages.
func slash(m chattransport.Turn) (name, rest string) {
	text := strings.TrimSpace(m.Text)
	if !m.Owner || !strings.HasPrefix(text, "/") {
		return "", ""
	}
	name = text[1:]
	if i := strings.IndexFunc(name, unicode.IsSpace); i >= 0 {
		name, rest = name[:i], strings.TrimSpace(name[i:])
	}
	return name, rest
}

// command splits a message that runs one of the listed commands. Any other
// text that begins with a slash, such as a path, is an ordinary message.
func (g *generation) command(m chattransport.Turn) (name, rest, skill string) {
	name, rest = slash(m)
	if name == "" || name == commandCompact || name == commandReview {
		return name, rest, ""
	}
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	if skill = g.known.skills[name]; skill == "" {
		return "", "", ""
	}
	return name, rest, skill
}

// input is a message in the words of Codex, which marks a skill with "$".
func (g *generation) input(m chattransport.Turn, pictures []map[string]any) []map[string]any {
	name, rest, skill := g.command(m)
	if skill == "" {
		return append([]map[string]any{{"type": "text", "text": m.Text}}, pictures...)
	}
	return append([]map[string]any{
		{"type": "text", "text": strings.TrimSpace("$" + name + " " + rest)},
		{"type": "skill", "name": name, "path": skill},
	}, pictures...)
}

// picturesLocked turns the attachments of a message into input for Codex, or
// refuses the message. Codex itself would leave out silently what the model that
// reads it cannot take.
func (g *generation) picturesLocked(m chattransport.Turn, attachments []chattransport.Attachment, reader string) ([]map[string]any, error) {
	if len(attachments) == 0 {
		return nil, nil
	}
	if name, _ := slash(m); name == commandCompact || name == commandReview {
		return nil, chattransport.Unsupported("codex", "a picture with /"+name)
	}
	var pictures []map[string]any
	size := 0
	for _, a := range attachments {
		size += len(a.Data)
		switch {
		case !a.Picture():
			return nil, chattransport.Unsupported("codex", "a file in a message")
		case !slices.Contains(pictureTypes, a.MediaType):
			return nil, chattransport.Unsupported("codex", "a picture of the type "+chattransport.OneLine(a.MediaType, 80))
		case len(a.Data) == 0:
			return nil, chattransport.Refuse(errors.New("the picture is empty"))
		case size > picturesLimit:
			return nil, chattransport.Refuse(fmt.Errorf("the pictures of a message are larger than %d MB", picturesLimit>>20))
		}
		pictures = append(pictures, map[string]any{"type": "image", "url": "data:" + a.MediaType + ";base64," + base64.StdEncoding.EncodeToString(a.Data)})
	}
	if model := g.known.find(reader); model != nil && model.blind {
		return nil, chattransport.Unsupported("codex", "a picture for the model "+model.name)
	}
	return pictures, nil
}

// order is the request that starts a turn, and the choices that go with it.
func (g *generation) order(t *turn, m chattransport.Turn) (method string, params map[string]any, held pick) {
	params = map[string]any{"threadId": g.thread}
	switch name, rest, _ := g.command(m); name {
	case commandCompact:
		t.unnamed = true
		return "thread/compact/start", params, held
	case commandReview:
		params["target"] = map[string]string{"type": "uncommittedChanges"}
		if rest != "" {
			params["target"] = map[string]string{"type": "custom", "instructions": rest}
		}
		return "review/start", params, held
	}
	params["clientUserMessageId"], params["input"] = m.ID, g.input(m, t.pictures)
	g.s.mu.Lock()
	held = g.known.held
	held.into(params, g.known.now)
	g.s.mu.Unlock()
	return "turn/start", params, held
}

func (s *Session) Send(ctx context.Context, m chattransport.Turn, how chattransport.Delivery) error {
	if m.ID == "" || strings.TrimSpace(m.Text) == "" {
		return chattransport.Refuse(errors.New("a message needs an ID and text"))
	}
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	if how.Steer != "" {
		return s.steer(ctx, m, how)
	}
	s.mu.Lock()
	g, err := s.usableLocked()
	if err == nil && g.turn != nil {
		err = chattransport.Refuse(fmt.Errorf("%w: message %s", chattransport.ErrTurnBusy, g.turn.owner))
	}
	var pictures []map[string]any
	if err == nil {
		pictures, err = g.picturesLocked(m, how.Attachments, g.known.now.Model.Current)
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	t := &turn{owner: chattransport.TurnID(m.ID), bound: make(chan struct{}), pictures: pictures, model: g.known.now.Model.Current}
	g.turn, g.late = t, nil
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
	method, params, held := g.order(t, m)
	raw, err := g.request(context.Background(), method, params)
	var reply struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err == nil && !t.unnamed && (json.Unmarshal(raw, &reply) != nil || reply.Turn.ID == "") {
		err = errors.New("the reply names no turn")
	}
	g.s.mu.Lock()
	t.id = reply.Turn.ID
	switch {
	case err == nil:
	case refused(err):
		g.turn = nil
	case errors.Is(err, context.DeadlineExceeded) && g.turn == t:
		// Codex is silent. The outcome is open, but the conversation must not
		// stay busy with a turn that may never begin.
		g.turn, g.late = nil, t
		err = fmt.Errorf("Codex did not say within %s whether it began: %w", replyWait, err)
	}
	if err == nil && g.known.held == held {
		g.known.held = pick{} // Codex keeps them for the messages after this one
	}
	g.s.mu.Unlock()
	close(t.bound)
	return verdict("delivery of message "+m.ID, err)
}

// settled returns the named running turn once Codex has answered the request that
// starts it. Its ID can still be missing.
func (s *Session) settled(ctx context.Context, owner chattransport.TurnID) (*generation, *turn, error) {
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
	return g, t, nil
}

// steer adds a message to the running turn. Codex refuses it when another turn
// runs by then.
func (s *Session) steer(ctx context.Context, m chattransport.Turn, how chattransport.Delivery) error {
	owner := how.Steer
	g, t, err := s.settled(ctx, owner)
	if err != nil {
		return err
	}
	if name, _, skill := g.command(m); name != "" && skill == "" {
		return chattransport.Refuse(fmt.Errorf("/%s cannot be added to a running turn", name))
	}
	s.mu.Lock()
	id, stopping := t.id, t.stopping
	gone := g.over || g.turn != t || id == ""
	pictures, err := g.picturesLocked(m, how.Attachments, t.model)
	s.mu.Unlock()
	if gone {
		return chattransport.Refuse(fmt.Errorf("%w: turn %s", chattransport.ErrNotRunning, owner))
	}
	if stopping {
		return chattransport.Refuse(fmt.Errorf("%w: turn %s was interrupted", chattransport.ErrNotRunning, owner))
	}
	if err != nil {
		return err
	}
	raw, err := g.request(ctx, "turn/steer", map[string]any{
		"threadId": g.thread, "expectedTurnId": id, "clientUserMessageId": m.ID, "input": g.input(m, pictures),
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
	g, t, err := s.settled(ctx, owner)
	if err != nil {
		return err
	}
	s.mu.Lock()
	id := t.id
	if g.over || g.turn != t || id == "" && !t.unnamed {
		s.mu.Unlock()
		return chattransport.Refuse(fmt.Errorf("%w: turn %s", chattransport.ErrNotRunning, owner))
	}
	first := !t.stopping
	t.stopping = true // from here on nothing of this turn can be allowed
	s.mu.Unlock()
	if id == "" {
		return nil // it is stopped as soon as it begins, see running
	}
	return g.interrupt(ctx, t, id, first)
}

// interrupt asks Codex to stop a turn that is marked as stopping.
func (g *generation) interrupt(ctx context.Context, t *turn, id string, first bool) error {
	s := g.s
	_, err := g.request(ctx, "turn/interrupt", map[string]string{"threadId": g.thread, "turnId": id})
	s.mu.Lock()
	var open []*pendingAsk
	if err != nil && refused(err) {
		if first {
			t.stopping = false
		}
	} else {
		open = g.takeAsksLocked(func(a *pendingAsk) bool { return a.turn == t })
		for _, a := range open {
			t.dropped = append(t.dropped, a.id)
		}
	}
	s.mu.Unlock()
	for _, a := range open {
		a.dismiss()
	}
	return verdict("the interrupt of turn "+string(t.owner), err)
}

// Fork copies a conversation. The copy stays with no process: whoever wants to
// go on with it resumes it.
func (s *Session) Fork(ctx context.Context, ref chattransport.SessionRef) (chattransport.SessionRef, error) {
	g, err := s.copier(ctx, ref)
	if err != nil {
		return chattransport.SessionRef{}, err
	}
	return g.fork(ctx, ref, "")
}

// copier returns the process that can copy a session now.
func (s *Session) copier(ctx context.Context, ref chattransport.SessionRef) (*generation, error) {
	if strings.TrimSpace(ref.ID) == "" {
		return nil, chattransport.Refuse(errors.New("no session to copy"))
	}
	if err := ctx.Err(); err != nil {
		return nil, chattransport.Refuse(err)
	}
	s.mu.Lock()
	g, err := s.usableLocked()
	if err == nil && ref.ID == g.thread && g.turn != nil {
		err = chattransport.Refuse(fmt.Errorf("%w: message %s", chattransport.ErrTurnBusy, g.turn.owner))
	}
	s.mu.Unlock()
	return g, err
}

// fork copies a session up to and including the turn last, or all of it.
func (g *generation) fork(ctx context.Context, ref chattransport.SessionRef, last string) (chattransport.SessionRef, error) {
	params := map[string]any{"threadId": ref.ID, "cwd": g.dir, "approvalsReviewer": "user", "excludeTurns": true}
	if last != "" {
		params["lastTurnId"] = last
	}
	raw, err := g.request(ctx, "thread/fork", params)
	var reply struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err == nil && (json.Unmarshal(raw, &reply) != nil || reply.Thread.ID == "" || reply.Thread.ID == ref.ID) {
		err = errors.New("the reply names no new session")
	}
	if err != nil {
		return chattransport.SessionRef{}, verdict("the copy of session "+chattransport.OneLine(ref.ID, 80), err)
	}
	// This process would otherwise keep the copy open beside the next one.
	_, _ = g.request(ctx, "thread/unsubscribe", map[string]string{"threadId": reply.Thread.ID})
	return chattransport.SessionRef{ID: reply.Thread.ID}, nil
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
	o.Generation, o.At = g.number, time.Now()
	select {
	case g.s.out <- o:
	case <-g.s.life.Done():
	}
}

func (g *generation) event(t *turn, e chattransport.Event) {
	g.say(t, chattransport.Observation{Call: e.ToolID, Event: &e})
}

// withdrawn says that a request takes no answer any more and got none.
func (g *generation) withdrawn(t *turn, id string) {
	g.say(t, chattransport.Observation{Withdrawn: id, Event: &chattransport.Event{Kind: chattransport.EventAskWithdrawn}})
}

// say puts an event of a turn on the stream.
func (g *generation) say(t *turn, o chattransport.Observation) {
	if t != nil {
		o.Turn = t.owner
		o.Event.TurnID = string(t.owner)
	}
	g.emit(o)
}

// running returns the owner's turn that m belongs to, or nil. Codex also runs
// turns of its own; they never change the state of the owner's.
func (g *generation) running(m Message) *turn {
	s := g.s
	s.mu.Lock()
	t := g.turn
	if t == nil && m.Method == "turn/started" {
		t = g.late
	}
	s.mu.Unlock()
	if t == nil || m.TurnID == "" {
		return nil
	}
	<-t.bound // events can come before the reply that names the turn
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.id == "" && m.Method == "turn/started" {
		t.id = m.TurnID // that reply never came
		if g.turn == nil && g.late == t {
			g.turn, g.late = t, nil
		}
		if g.turn == t && t.stopping && !g.over {
			s.wg.Add(1) // this reader is still counted, so it is in time
			go func() {
				defer s.wg.Done()
				if err := g.interrupt(s.life, t, m.TurnID, true); err != nil && !errors.Is(err, ErrLost) {
					g.event(t, chattransport.Event{Kind: chattransport.EventError, IsError: true, Text: err.Error()})
				}
			}()
		}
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
	if m.run != nil {
		m.run()
		return
	}
	own := m.ThreadID == "" || m.ThreadID == g.thread
	if !own && m.Request == nil {
		g.elsewhere(m)
	}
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
	case "item/reasoning/summaryTextDelta":
		var in struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
			Part   int    `json:"summaryIndex"`
		}
		if json.Unmarshal(m.Params, &in) != nil || in.Delta == "" {
			return
		}
		if g.thinking.item == in.ItemID && g.thinking.part != in.Part {
			in.Delta = "\n\n" + in.Delta
		}
		g.thinking.item, g.thinking.part = in.ItemID, in.Part
		g.event(g.running(m), chattransport.Event{Kind: chattransport.EventThinkingDelta, MessageID: m.TurnID + ":" + in.ItemID, Text: in.Delta})
	case "error":
		// It never ends the turn: that is what turn/completed is for.
		var in struct {
			Error TurnError `json:"error"`
			Retry bool      `json:"willRetry"`
		}
		_ = json.Unmarshal(m.Params, &in)
		t := g.running(m)
		if t == nil && !in.Retry && g.neverBegan(&in.Error) {
			return
		}
		if t != nil && !in.Retry {
			t.failure = &in.Error
		}
		e := chattransport.Event{Kind: chattransport.EventError, IsError: true, Text: named(&in.Error).Error()}
		if in.Retry {
			e.Text, e.Note = "Codex tries again: "+chattransport.OneLine(in.Error.Message, endTextLimit), chattransport.NoteRetry
		}
		g.event(t, e)
	case "warning":
		var in struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(m.Params, &in) == nil && strings.TrimSpace(in.Message) != "" {
			e := chattransport.Event{Kind: chattransport.EventError, Text: "Codex warns: " + chattransport.OneLine(in.Message, endTextLimit)}
			e.Note = chattransport.NoteWarning
			g.event(g.running(m), e)
		}
	case turnDiff:
		var in struct {
			Diff *string `json:"diff"`
		}
		_ = json.Unmarshal(m.Params, &in)
		if t := g.running(m); t != nil {
			e := chattransport.Event{Kind: chattransport.EventDiff}
			if e.OutputCut = true; in.Diff != nil {
				e.EventRecord = chattransport.DiffRecord(*in.Diff)
			}
			g.event(t, e)
		}
	case "model/rerouted":
		var in struct {
			From string `json:"fromModel"`
			To   string `json:"toModel"`
		}
		_ = json.Unmarshal(m.Params, &in)
		t := g.running(m)
		if t != nil {
			g.s.mu.Lock()
			t.model, t.rerouted = in.To, true
			g.s.mu.Unlock()
		}
		g.modelChanged(t, in.From, in.To)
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
			g.signedOver()
		}
		g.fact(m)
	case "thread/closed":
		if m.ThreadID != "" {
			g.halt() // nothing more can come from it
		}
	default:
		g.fact(m)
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
	switch id {
	case "":
	case "codex":
		id = "" // the main limit, as in the other readers
	default:
		id = usage.CodexLimitID(id)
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
	e := chattransport.Event{Kind: chattransport.EventError, Text: fmt.Sprintf("Codex uses the model %s instead of %s",
		chattransport.OneLine(to, 80), chattransport.OneLine(from, 80))}
	e.Note = chattransport.NoteModel
	g.event(t, e)
}

// neverBegan ends a turn that Codex took and then refused to begin. There is no
// other message about that, and without it the session would wait for ever.
func (g *generation) neverBegan(failure *TurnError) bool {
	g.s.mu.Lock()
	t := g.turn
	g.s.mu.Unlock()
	if t == nil {
		return false
	}
	<-t.bound
	g.s.mu.Lock()
	began := g.turn != t || !t.unnamed || t.id != ""
	if !began {
		g.turn = nil
	}
	g.s.mu.Unlock()
	if began {
		return false
	}
	g.event(t, chattransport.Event{Kind: chattransport.EventResult, SessionID: g.thread, IsError: true, Text: named(failure).Error()})
	return true
}

// completed ends the owner's turn. Only neverBegan also gives a result.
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
	var used *chattransport.Usage
	switch in.Turn.Status {
	case "completed":
		e.IsError = false
		used = t.used()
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
	if e.Answered = g.known.now.Model.Current; t.rerouted {
		e.Answered = t.model
	}
	g.turn = nil
	dropped := t.dropped
	for _, a := range g.takeAsksLocked(func(a *pendingAsk) bool { return a.own && a.turn == t }) {
		dropped = append(dropped, a.id)
	}
	g.s.mu.Unlock()
	maps.DeleteFunc(g.items, func(key string, _ item) bool { return strings.HasPrefix(key, g.thread+"\x00") })
	for _, id := range dropped {
		g.withdrawn(t, id)
	}
	g.say(t, chattransport.Observation{Event: &e, Usage: used})
}

// item is one step of a turn. Kinds of steps share names for different things,
// so what does not fit is left empty.
type item struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Status    string          `json:"status"`
	Text      string          `json:"text"`
	Questions []asyncQuestion `json:"questions"` // that the text asks the owner
	Command   string          `json:"command"`
	Output    string          `json:"aggregatedOutput"`
	ExitCode  *int            `json:"exitCode"`
	Changes   []change        `json:"changes"`
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Prompt    string          `json:"prompt"`
	Query     string          `json:"query"`
	Review    string          `json:"review"`
	Summary   []string        `json:"summary"` // of the thinking
	Content   []string        `json:"content"` // the thinking itself, where a model shows it

	Receivers []string `json:"receiverThreadIds"`
	Agents    map[string]struct {
		Status string `json:"status"`
	} `json:"agentsStates"`
	Kind        string `json:"kind"`
	AgentThread string `json:"agentThreadId"`
	AgentPath   string `json:"agentPath"`

	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	Actions []struct {
		Type string `json:"type"`
	} `json:"commandActions"` // what Codex takes a command for
	Result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"result"`
}

// call names a tool call. Other steps give "".
func (i item) call() (name, input string) { return i.callWithin(summaryLimit) }

func (i item) callWithin(limit int) (name, input string) {
	switch i.Type {
	case "commandExecution":
		return toolShell, chattransport.OneLine(i.Command, limit)
	case "fileChange":
		return toolPatch, chattransport.OneLine(describeChanges(i.Changes), limit)
	case "mcpToolCall":
		return "mcp__" + chattransport.OneLine(i.Server, 80) + "__" + chattransport.OneLine(i.Tool, 80), chattransport.Summarize(i.Arguments, limit)
	case "dynamicToolCall":
		return "tool " + chattransport.OneLine(i.Tool, 80), chattransport.Summarize(i.Arguments, limit)
	case "collabAgentToolCall":
		return "agent", chattransport.OneLine(i.Tool+" "+i.Prompt, limit)
	case "webSearch":
		return "web_search", chattransport.OneLine(i.Query, limit)
	case "subAgentActivity":
		if i.Kind == "started" { // the call that made the helper
			return "agent", chattransport.OneLine(i.helperName(), limit)
		}
	case "contextCompaction":
		return commandCompact, ""
	case "enteredReviewMode": // its findings come as an ordinary answer
		return commandReview, chattransport.OneLine(i.Review, limit)
	}
	return "", ""
}

// record is the call without the shortening for a screen. A list of files comes
// without their contents, as in the summary.
func (i item) record() chattransport.EventRecord {
	_, input := i.callWithin(recordLimit)
	record := chattransport.LineRecord(input)
	if i.Type == "contextCompaction" {
		record.Note = chattransport.NoteCompacted
	}
	for _, a := range i.Actions {
		switch a.Type {
		case "read":
			if record.Quiet == "" {
				record.Quiet = chattransport.QuietRead
			}
		case "listFiles", "search":
			record.Quiet = chattransport.QuietSearch
		default:
			record.Quiet = ""
			return record
		}
	}
	return record
}

// printed is what a call gave back, in full.
func (i item) printed() string {
	if i.Type != "mcpToolCall" {
		return i.Output
	}
	var parts []string
	for _, c := range i.Result.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(append(parts, i.Error.Message), "\n")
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

// asyncQuestion is a question that Codex puts into a message. It asks nothing
// over the protocol: the answer is a message of the owner in the same turn.
type asyncQuestion struct {
	Title   string   `json:"title"`
	Options []string `json:"options"`
}

func ownerQuestions(i item) []chattransport.Question {
	out := make([]chattransport.Question, len(i.Questions))
	for n, q := range i.Questions {
		out[n] = chattransport.Question{ID: fmt.Sprintf("%s-%d", i.ID, n+1), Text: q.Title, FreeText: true}
		for _, option := range q.Options {
			out[n].Options = append(out[n].Options, chattransport.QuestionOption{Label: option})
		}
	}
	return out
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
	var t *turn
	h := g.knownHelper(m.ThreadID)
	switch {
	case own:
		t = g.running(m)
		defer g.helped(i)
		if t != nil && (i.Type == "collabAgentToolCall" || i.Type == "subAgentActivity") {
			t.helped = true
		}
	case h == nil:
		return
	default:
		defer g.helped(i) // it can have helpers of its own
	}
	show := func(e chattransport.Event) {
		if own {
			g.event(t, e)
		} else {
			g.step(h, e)
		}
	}
	if name == "" {
		if done && i.Type == "reasoning" {
			text := strings.TrimSpace(strings.Join(i.Summary, "\n\n"))
			if text == "" {
				text = strings.TrimSpace(strings.Join(i.Content, "\n\n"))
			}
			if text != "" {
				show(chattransport.Event{Kind: chattransport.EventThinking, MessageID: m.TurnID + ":" + i.ID, Text: text})
			}
		}
		if text := (chattransport.Event{Kind: chattransport.EventText, MessageID: m.TurnID + ":" + i.ID, Text: i.Text}); done && own && t != nil && i.Type == "agentMessage" && len(i.Questions) > 0 {
			g.say(t, chattransport.Observation{Event: &text, Questions: ownerQuestions(i)})
		} else if done && (i.Type == "agentMessage" || i.Type == "plan") && strings.TrimSpace(i.Text) != "" {
			show(chattransport.Event{Kind: chattransport.EventText, MessageID: m.TurnID + ":" + i.ID, Text: i.Text})
		}
		return
	}
	if !seen {
		show(chattransport.Event{Kind: chattransport.EventToolUse, ToolID: i.ID, ToolName: name, ToolInput: summary, EventRecord: i.record()})
	}
	if done {
		text, failed := i.result()
		show(chattransport.Event{Kind: chattransport.EventToolResult, ToolID: i.ID, Text: text, IsError: failed, EventRecord: chattransport.OutputRecord(i.printed())})
	}
}

var (
	_ chattransport.SessionDriver = (*Session)(nil)
	_ chattransport.Configurer    = (*Session)(nil)
	_ chattransport.Answerer      = (*Session)(nil)
)
