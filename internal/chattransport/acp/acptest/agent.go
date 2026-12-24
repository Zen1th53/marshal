package acptest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Store keeps the sessions between processes, as the vendor's own folder does.
type Store interface {
	Get(key string) ([]byte, bool)
	Put(key string, value []byte)
}

// Memory is a Store for one test.
type Memory struct {
	mu   sync.Mutex
	kept map[string][]byte
}

func (m *Memory) Get(key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.kept[key]
	return value, ok
}

func (m *Memory) Put(key string, value []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.kept == nil {
		m.kept = map[string][]byte{}
	}
	m.kept[key] = value
}

// Entry is one line of the journal: something that Marshal sent, or something
// that the stand-in did.
type Entry struct {
	At   time.Time       `json:"at"`
	Kind string          `json:"kind"`           // start, got, turn, tool, child, end
	Data json.RawMessage `json:"data,omitempty"` // the whole message for "got"
}

// Variables are the settings of the adapters that Marshal passes in the
// environment. No other variable is written down.
var Variables = []string{
	"CLAUDE_CODE_EXECUTABLE", "CLAUDE_CONFIG_DIR", "ENABLE_CLAUDEAI_MCP_SERVERS", "MAX_THINKING_TOKENS",
	"CODEX_PATH", "CODEX_HOME", "CODEX_CONFIG", "INITIAL_AGENT_MODE", "NO_BROWSER",
}

// Agent is one process of an adapter.
type Agent struct {
	Face     string // Claude or Codex
	Version  string // what the greeting names; "" for the version of the face
	Scenario Scenario
	Args     []string
	Env      []string
	Store    Store
	Journal  func(Entry) // may be nil
	// Child starts the program below the adapter and returns how to close its
	// input. nil: there is none.
	Child func(kind string) (closeInput func(), err error)

	// Reply makes the turn of a message, in place of those of the scenario.
	Reply func(context.Context, Message) Turn
	// Knows lets every session be continued, also one that nobody opened here.
	Knows bool
	// Mark makes the names of new sessions differ from those of other processes.
	Mark string
	// Models are offered besides those of the face.
	Models []string
}

// Message is what a turn begins with.
type Message struct {
	Session, Text, Dir string
	Continued          bool // the session is older than this process
	Turn               int  // its number in this process, from 1
	Model, Level, Mode string
	Chosen             bool // Marshal named the model
	Restricted         bool // Claude Code without the settings of the owner
}

// Run speaks the protocol until the input ends, ctx ends or the scenario ends
// the process. It returns the exit code.
func (o Agent) Run(ctx context.Context, in io.Reader, out, diagnostics io.Writer) int {
	f, ok := faces[o.Face]
	if !ok {
		_, _ = fmt.Fprintf(diagnostics, "no adapter is named %q\n", o.Face)
		return 2
	}
	if o.Version == "" {
		o.Version = f.version
	}
	if o.Store == nil {
		o.Store = &Memory{}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a := &agent{Agent: o, face: f, out: out, diagnostics: diagnostics, ctx: ctx, ended: make(chan int, 1),
		waiting: map[string]chan answer{}, sessions: map[string]*session{}, env: map[string]string{}}
	for _, entry := range o.Env {
		if name, value, ok := strings.Cut(entry, "="); ok && slices.Contains(Variables, name) {
			a.env[name] = value
		}
	}
	for _, name := range o.Models {
		if !has(a.face.models, name) {
			a.face.models = append(slices.Clone(a.face.models), choice{name, name, ""})
		}
	}
	a.account, a.quota = f.account, f.quota
	if who := o.Scenario.Account; who != (Account{}) {
		a.account = who
	}
	if o.Scenario.Quota != nil {
		a.quota = *o.Scenario.Quota
	}
	if o.Face == Codex {
		if a.home = a.env["CODEX_HOME"]; a.home == "" {
			a.home = ".codex" // the one that Codex takes by itself
			for _, entry := range o.Env {
				if home, ok := strings.CutPrefix(entry, "HOME="); ok {
					a.home = filepath.Join(home, ".codex")
				}
			}
		}
		if other, ok := o.Scenario.Homes[filepath.Base(a.home)]; ok {
			a.account = other.Account
			if other.Quota != nil {
				a.quota = *other.Quota
			}
		}
	}
	a.log("start", object{"face": o.Face, "version": o.Version, "args": append([]string{}, o.Args...), "env": a.env})
	if o.Scenario.Child != "" && o.Child != nil {
		closeInput, err := o.Child(o.Scenario.Child)
		if err != nil {
			_, _ = fmt.Fprintln(diagnostics, "the program below the adapter did not start:", err)
			return 1
		}
		defer closeInput()
	}
	if o.Scenario.Noise != "" {
		a.line([]byte(o.Scenario.Noise))
	}

	go a.read(in)
	code := 0
	select {
	case code = <-a.ended:
	case <-ctx.Done():
		code = 143
	}
	a.mu.Lock()
	a.over = true
	a.mu.Unlock()
	a.log("end", object{"code": code})
	return code
}

type agent struct {
	Agent
	face        face
	out         io.Writer
	diagnostics io.Writer
	ctx         context.Context
	ended       chan int // the exit code
	home        string
	env         map[string]string

	mu       sync.Mutex // guards what follows and every write
	over     bool
	account  Account
	quota    Quota
	sessions map[string]*session
	waiting  map[string]chan answer // Marshal's answers to requests
	asked    int
	said     int
	played   int // turns of the scenario
}

type answer struct {
	result json.RawMessage
	failed *Error
}

// session is one conversation. The exported fields are stored.
type session struct {
	ID                 string
	Model, Level, Mode string
	History            []spoken
	tools              toolList           // of this process; not kept with the session
	cancel             context.CancelFunc // ends the running turn; nil when none runs
	cancelled          bool
	added              chan string

	dir                           string
	continued, chosen, restricted bool
}

type spoken struct{ You, Agent string }

func (a *agent) log(kind string, data any) {
	if a.Journal == nil {
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		raw, _ = json.Marshal(err.Error())
	}
	a.Journal(Entry{At: time.Now(), Kind: kind, Data: raw})
}

func (a *agent) end(code int) {
	select {
	case a.ended <- code:
	default:
	}
}

// crash ends the process in the middle of whatever it does.
func (a *agent) crash(line string) {
	a.mu.Lock()
	a.over = true // nothing more is said
	_, _ = fmt.Fprintln(a.diagnostics, line)
	a.mu.Unlock()
	a.end(1)
}

func (a *agent) line(raw []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.over {
		_, _ = a.out.Write(append(raw, '\n'))
	}
}

func (a *agent) write(message object) {
	message["jsonrpc"] = "2.0"
	raw, err := json.Marshal(message)
	if err != nil {
		a.crash("a message cannot be written: " + err.Error())
		return
	}
	a.line(raw)
}

func (a *agent) notify(method string, params any) {
	a.write(object{"method": method, "params": params})
}

func (a *agent) update(s *session, kind string, fields object) {
	u := maps.Clone(fields)
	u["sessionUpdate"] = kind
	a.notify("session/update", object{"sessionId": s.ID, "update": u})
}

// ask sends a request and waits for its answer. ok is false when the turn or
// the process ended first; then the request is taken back.
func (a *agent) ask(ctx context.Context, method string, params any) (got answer, ok bool) {
	a.mu.Lock()
	a.asked++
	id := fmt.Sprintf("ask-%d", a.asked)
	reply := make(chan answer, 1)
	a.waiting[id] = reply
	a.mu.Unlock()
	a.write(object{"id": id, "method": method, "params": params})
	select {
	case got = <-reply:
		return got, true
	case <-ctx.Done():
		a.notify("$/cancel_request", object{"requestId": id})
		return answer{}, false
	}
}

type incoming struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *Error          `json:"error"`
}

func (a *agent) read(in io.Reader) {
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 64<<10), 32<<20)
	for lines.Scan() {
		raw := bytes.TrimSpace(lines.Bytes())
		var m incoming
		if len(raw) == 0 {
			continue
		}
		if json.Unmarshal(raw, &m) != nil {
			a.write(object{"id": nil, "error": Error{Code: -32700, Message: "Parse error"}})
			continue
		}
		a.log("got", json.RawMessage(bytes.Clone(raw)))
		a.receive(m)
	}
	if !a.Scenario.Stubborn {
		a.end(0)
	}
}

// receive serves one message. Only what cannot take time is done on the spot,
// so that a cancel overtakes a running turn.
func (a *agent) receive(m incoming) {
	if m.Method == "" {
		var id string
		_ = json.Unmarshal(m.ID, &id)
		a.mu.Lock()
		reply := a.waiting[id]
		delete(a.waiting, id)
		a.mu.Unlock()
		if reply != nil {
			reply <- answer{m.Result, m.Error}
		}
		return
	}
	r, special := a.reaction(m.Method)
	reply := func(result any, failed *Error) {
		switch {
		case len(m.ID) == 0: // a notification
		case failed != nil:
			a.write(object{"id": m.ID, "error": failed})
		default:
			a.write(object{"id": m.ID, "result": result})
		}
	}
	serve := func() {
		if special {
			if !a.sleep(a.ctx, r.Wait) {
				return
			}
			switch {
			case r.Crash != "":
				a.crash(r.Crash)
				return
			case r.Silent:
				return
			case r.Error != nil:
				reply(nil, r.Error)
				return
			}
		}
		a.serve(m, reply)
	}
	if special && r.Wait > 0 {
		go serve()
		return
	}
	serve()
}

// reaction says what the scenario does with a request instead of the usual.
func (a *agent) reaction(method string) (Reaction, bool) {
	r, ok := a.Scenario.On[method]
	if !ok || r.Times == 0 {
		return r, ok
	}
	key := "times " + a.Face + " " + a.Version + " " + method
	raw, _ := a.Store.Get(key)
	if len(raw) >= r.Times {
		return Reaction{}, false
	}
	a.Store.Put(key, append(bytes.Clone(raw), '.'))
	return r, true
}

func (a *agent) sleep(ctx context.Context, d Duration) bool {
	if d == 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(time.Duration(d))
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func refuse(code int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

type request struct {
	Session string `json:"sessionId"`
	Dir     string `json:"cwd"`
	Option  string `json:"configId"`
	Value   any    `json:"value"`
	Mode    string `json:"modeId"`
	Prompt  []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"prompt"`
	Meta struct {
		Steering struct {
			Idle string `json:"idleBehavior"`
		} `json:"steering"`
		Claude struct {
			Options struct {
				claudeOptions
			} `json:"options"`
		} `json:"claudeCode"`
	} `json:"_meta"`
}

type claudeOptions struct {
	Model string                     `json:"model"`
	Mode  string                     `json:"permissionMode"`
	Extra map[string]json.RawMessage `json:"extraArgs"`
	toolList
}

func (o claudeOptions) restricted() bool { _, ok := o.Extra["restricted"]; return ok }

// toolList says which of its own tools Claude Code has: all of them without a
// list, none with an empty one. The tools of MCP servers are only taken away by
// name.
type toolList struct {
	Only    *[]string `json:"tools"`
	Without []string  `json:"disallowedTools"`
}

func (l toolList) has(t Tool) bool {
	if t.Server != "" {
		server := "mcp__" + t.Server
		return !slices.Contains(l.Without, server) && !slices.Contains(l.Without, server+"__"+t.Name)
	}
	return !slices.Contains(l.Without, t.Name) && (l.Only == nil || slices.Contains(*l.Only, t.Name))
}

func (r request) text() string {
	var parts []string
	for _, block := range r.Prompt {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func (a *agent) serve(m incoming, reply func(any, *Error)) {
	var in request
	if len(m.Params) > 0 {
		if err := json.Unmarshal(m.Params, &in); err != nil {
			reply(nil, refuse(-32602, "Invalid params: %v", err))
			return
		}
	}
	lacks := func(name string) bool {
		if !slices.Contains(a.Scenario.Without, name) {
			return false
		}
		reply(nil, refuse(-32601, "\"Method not found\": %s", m.Method))
		return true
	}
	switch m.Method {
	case "initialize":
		reply(a.greeting(), nil)
		a.tellAccount()
	case "auth/status":
		_, status := a.identity(a.who())
		reply(status, nil)
	case "quota/status":
		if !lacks("quota") {
			a.mu.Lock()
			q := a.quota
			a.mu.Unlock()
			reply(a.pools(q), nil)
		}
	case "session/new":
		a.openNew(in, reply)
	case "session/resume":
		if !lacks("resume") {
			a.openSaved(in, false, reply)
		}
	case "session/load":
		if !lacks("load") {
			a.openSaved(in, true, reply)
		}
	case "session/fork":
		if !lacks("fork") {
			a.fork(in, reply)
		}
	case "session/set_config_option", "session/set_mode":
		a.choose(m.Method, in, reply)
	case "session/prompt":
		a.prompt(in, reply)
	case "_session/steering":
		if !lacks("steering") {
			a.steer(in, reply)
		}
	case "session/cancel":
		a.mu.Lock()
		if s := a.sessions[in.Session]; s != nil && s.cancel != nil && !a.Scenario.DeafToCancel {
			s.cancelled = true
			s.cancel()
		}
		a.mu.Unlock()
	case "session/close":
		reply(object{}, nil)
	default:
		reply(nil, refuse(-32601, "\"Method not found\": %s", m.Method))
	}
}

func (a *agent) who() Account {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.account
}

func (a *agent) tellAccount() {
	older, status := a.identity(a.who())
	a.notify("_auth/status_update", older)
	a.notify("auth/status_update", status)
}

func (a *agent) key(id string) string { return "session " + a.Face + " " + a.home + " " + id }

// save keeps the session for the next process. The caller holds mu.
func (a *agent) save(s *session) {
	raw, err := json.Marshal(s)
	if err == nil {
		a.Store.Put(a.key(s.ID), raw)
	}
}

// newID numbers the sessions over all processes of one Store.
func (a *agent) newID() string {
	raw, _ := a.Store.Get("sessions")
	raw = append(bytes.Clone(raw), '.')
	a.Store.Put("sessions", raw)
	return fmt.Sprintf("%s-session-%s%d", a.Face, a.Mark, len(raw))
}

func (a *agent) signedOut(reply func(any, *Error)) bool {
	if !a.who().SignedOut {
		return false
	}
	reply(nil, refuse(-32000, "Authentication required"))
	return true
}

func (a *agent) openNew(in request, reply func(any, *Error)) {
	if !filepath.IsAbs(in.Dir) {
		reply(nil, refuse(-32602, "Invalid params: cwd must be an absolute path"))
		return
	}
	if a.signedOut(reply) {
		return
	}
	s := &session{ID: a.newID(), Model: a.face.models[0].value, Level: a.face.firstLevel, Mode: a.face.firstMode}
	if a.Scenario.Model != "" {
		s.Model = a.Scenario.Model
	}
	if a.Scenario.Mode.Start != "" {
		s.Mode = a.Scenario.Mode.Start
	}
	asked := in.Meta.Claude.Options.Mode
	if a.Face == Codex {
		asked = a.env["INITIAL_AGENT_MODE"]
	} else if model := in.Meta.Claude.Options.Model; model != "" {
		s.Model, s.chosen = model, true
	}
	if has(a.face.modes, asked) && !a.Scenario.Mode.Stuck {
		s.Mode = asked
	}
	if s.Model == a.face.noLevels {
		s.Level = ""
	}
	s.tools, s.dir, s.restricted = in.Meta.Claude.Options.toolList, in.Dir, in.Meta.Claude.Options.restricted()
	a.keep(s)
	out := a.opened(s)
	out["sessionId"] = s.ID
	reply(out, nil)
	a.tellCommands(s)
}

func (a *agent) keep(s *session) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s.added = make(chan string, 16)
	a.sessions[s.ID] = s
	a.save(s)
}

func (a *agent) saved(id string) *session {
	raw, ok := a.Store.Get(a.key(id))
	s := &session{}
	if !ok || json.Unmarshal(raw, s) != nil {
		return nil
	}
	return s
}

func (a *agent) openSaved(in request, repeat bool, reply func(any, *Error)) {
	if a.signedOut(reply) {
		return
	}
	s := a.saved(in.Session)
	if s == nil && a.Knows {
		s = &session{ID: in.Session, Model: a.face.models[0].value, Level: a.face.firstLevel, Mode: a.face.firstMode}
		if model := in.Meta.Claude.Options.Model; model != "" {
			s.Model, s.chosen = model, true
		}
	}
	if s == nil {
		reply(nil, &Error{Code: -32002, Message: "Session not found: " + in.Session, Data: object{"sessionId": in.Session}})
		return
	}
	if a.Face == Codex && has(a.face.modes, a.env["INITIAL_AGENT_MODE"]) {
		s.Mode = a.env["INITIAL_AGENT_MODE"]
	}
	if mode := a.Scenario.Mode.OnResume; mode != "" {
		s.Mode = mode
	}
	s.tools, s.dir, s.restricted, s.continued = in.Meta.Claude.Options.toolList, in.Dir, in.Meta.Claude.Options.restricted(), true
	a.keep(s)
	if repeat {
		for _, turn := range s.History {
			a.update(s, "user_message_chunk", object{"content": object{"type": "text", "text": turn.You}})
			a.update(s, "agent_message_chunk", object{"messageId": a.messageID(), "content": object{"type": "text", "text": turn.Agent}})
		}
	}
	reply(a.opened(s), nil)
	a.tellCommands(s)
}

func (a *agent) fork(in request, reply func(any, *Error)) {
	s := a.saved(in.Session)
	if s == nil {
		reply(nil, &Error{Code: -32002, Message: "Session not found: " + in.Session, Data: object{"sessionId": in.Session}})
		return
	}
	s.ID = a.newID()
	s.tools = in.Meta.Claude.Options.toolList
	a.keep(s)
	out := a.opened(s)
	out["sessionId"] = s.ID
	reply(out, nil)
}

func (a *agent) tellCommands(s *session) {
	a.update(s, "available_commands_update", object{"availableCommands": named(a.face.commands, "name")})
}

// find returns an open session or refuses.
func (a *agent) find(id string, reply func(any, *Error)) *session {
	a.mu.Lock()
	s := a.sessions[id]
	a.mu.Unlock()
	if s == nil {
		reply(nil, refuse(-32002, "Session not found: %s", id))
	}
	return s
}

func (a *agent) choose(method string, in request, reply func(any, *Error)) {
	s := a.find(in.Session, reply)
	if s == nil {
		return
	}
	id, value := in.Option, in.Mode
	if method == "session/set_mode" {
		id = "mode"
	} else {
		value, _ = in.Value.(string)
	}
	a.mu.Lock()
	ok := false
	switch id {
	case "model":
		if ok = has(a.face.models, value); ok {
			s.Model, s.chosen = value, true
			switch {
			case value == a.face.noLevels:
				s.Level = ""
			case s.Level == "":
				s.Level = a.face.firstLevel
			}
		}
	case a.face.level:
		if ok = s.Level != "" && has(a.face.levels, value); ok {
			s.Level = value
		}
	case "mode":
		if ok = has(a.face.modes, value); ok && !a.Scenario.Mode.Stuck {
			s.Mode = value
		}
	}
	a.save(s)
	out := object{"configOptions": a.options(s)}
	a.mu.Unlock()
	switch {
	case !ok:
		reply(nil, refuse(-32602, "Invalid params: invalid value for config option %s: %s", id, value))
	case method == "session/set_mode":
		reply(object{}, nil)
	default:
		reply(out, nil)
	}
}

func (a *agent) steer(in request, reply func(any, *Error)) {
	s := a.find(in.Session, reply)
	if s == nil {
		return
	}
	if len(in.Prompt) == 0 || in.Meta.Steering.Idle != "" && in.Meta.Steering.Idle != "promptRequired" {
		reply(nil, refuse(-32602, "Invalid params: unsupported steering request"))
		return
	}
	a.mu.Lock()
	running := s.cancel != nil && a.Scenario.Steer != "late"
	if running {
		select {
		case s.added <- in.text():
		default: // nobody reads that many
		}
	}
	a.mu.Unlock()
	switch {
	case running:
		reply(object{"outcome": "injected"}, nil)
	case in.Meta.Steering.Idle == "promptRequired":
		reply(object{"outcome": "promptRequired", "reason": "noRunningTurn"}, nil)
	default:
		// Without the opt-in the adapters start a turn that nobody waits for.
		reply(object{"outcome": "startedNewTurn"}, nil)
		go a.say(a.ctx, s, "", "This turn has no message of its own: "+in.text())
	}
}

func (a *agent) messageID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.said++
	return fmt.Sprintf("message-%d", a.said)
}

// prompt starts a turn and answers when it ends.
func (a *agent) prompt(in request, reply func(any, *Error)) {
	s := a.find(in.Session, reply)
	if s == nil || a.signedOut(reply) {
		return
	}
	a.mu.Lock()
	if s.cancel != nil {
		a.mu.Unlock()
		reply(nil, refuse(-32600, "a turn is running"))
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	s.cancel, s.cancelled = cancel, false
	turn := Turn{Steps: []Step{{Say: "Stand-in answer to: {prompt}"}}}
	if a.played < len(a.Scenario.Turns) {
		turn = a.Scenario.Turns[a.played]
	}
	a.played++
	about := Message{Session: s.ID, Text: in.text(), Dir: s.dir, Continued: s.continued, Turn: a.played, Model: s.Model, Level: s.Level, Mode: s.Mode, Chosen: s.chosen, Restricted: s.restricted}
	a.log("turn", object{"session": s.ID, "number": a.played, "model": s.Model, "level": s.Level, "mode": s.Mode, "home": a.home, "prompt": in.text()})
	a.mu.Unlock()
	go func() {
		defer cancel()
		p := &play{a: a, s: s, prompt: in.text()}
		if a.Reply != nil {
			turn = a.Reply(ctx, about)
		}
		stop, failed := p.steps(ctx, "", turn.Steps)
		if a.ctx.Err() != nil || a.isOver() {
			return
		}
		usage := a.face.usage
		if turn.Usage != nil {
			usage = *turn.Usage
		}
		if !usage.None && usage.Window > 0 {
			u := object{"used": usage.Context, "size": usage.Window}
			if a.Face == Claude {
				u["cost"] = object{"amount": 0.01 * float64(a.turns()), "currency": "USD"}
			}
			a.update(s, "usage_update", u)
		}
		a.mu.Lock()
		if s.cancelled {
			stop, failed = "cancelled", nil
		}
		s.cancel = nil
		for len(s.added) > 0 {
			<-s.added // it belonged to this turn
		}
		s.History = append(s.History, spoken{in.text(), p.text.String()})
		a.save(s)
		a.mu.Unlock()
		if failed != nil {
			reply(nil, failed)
			return
		}
		out := object{"stopReason": stop}
		if !usage.None {
			out["usage"] = a.counted(usage)
		}
		reply(out, nil)
		_, _ = p.steps(context.WithoutCancel(ctx), "", turn.After)
	}()
}

func (a *agent) isOver() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.over
}

func (a *agent) turns() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.played
}

// play is one turn on its way.
type play struct {
	a             *agent
	s             *session
	prompt, added string
	calls         int
	text          strings.Builder
}

func (p *play) fill(text string) string {
	p.a.mu.Lock()
	defer p.a.mu.Unlock()
	return strings.NewReplacer("{prompt}", p.prompt, "{model}", p.s.Model, "{level}", p.s.Level, "{mode}", p.s.Mode,
		"{home}", filepath.Base(p.a.home), "{added}", p.added).Replace(text)
}

// steps plays the steps. An empty reason means that the next ones follow; the
// caller of the whole turn gets "end_turn" instead. parent is the call that
// made the sub-agent whose steps these are.
func (p *play) steps(ctx context.Context, parent string, list []Step) (stop string, failed *Error) {
	for _, step := range list {
		if ctx.Err() != nil {
			return "cancelled", nil
		}
		if stop, failed = p.step(ctx, parent, step); stop != "" || failed != nil || p.a.isOver() {
			return stop, failed
		}
	}
	if parent != "" {
		return "", nil
	}
	return "end_turn", nil
}

func (p *play) step(ctx context.Context, parent string, step Step) (stop string, failed *Error) {
	a := p.a
	// The Codex adapter shows a sub-agent as one call and nothing inside it. Its
	// requests still come.
	hidden := parent != "" && a.Face == Codex
	switch {
	case step.Say != "":
		if text := p.fill(step.Say); !hidden {
			a.say(ctx, p.s, parent, text)
			if parent == "" {
				p.text.WriteString(text)
			}
		}
	case step.Think != "":
		if !hidden {
			p.update(parent, "agent_thought_chunk", object{"messageId": a.messageID(), "content": object{"type": "text", "text": p.fill(step.Think)}})
		}
	case step.Tool != nil:
		return p.tool(ctx, parent, hidden, *step.Tool)
	case step.Question != nil:
		return p.question(ctx, *step.Question)
	case step.Helper != nil:
		return p.helper(ctx, parent, *step.Helper)
	case step.Plan != nil:
		entries := []object{}
		for _, t := range step.Plan {
			entries = append(entries, object{"content": t.Text, "status": t.State, "priority": "medium"})
		}
		p.update(parent, "plan", object{"entries": entries})
	case step.Title != "":
		p.update(parent, "session_info_update", object{"title": step.Title})
	case step.Mode != "":
		a.mu.Lock()
		p.s.Mode = step.Mode
		a.save(p.s)
		options := a.options(p.s)
		a.mu.Unlock()
		p.update(parent, "current_mode_update", object{"currentModeId": step.Mode})
		p.update(parent, "config_option_update", object{"configOptions": options})
	case step.Quota != nil:
		a.mu.Lock()
		a.quota = *step.Quota
		a.mu.Unlock()
		a.notify("quota/status_update", a.pools(*step.Quota))
	case step.Account != nil:
		a.mu.Lock()
		a.account = *step.Account
		a.mu.Unlock()
		a.tellAccount()
	case step.Wait > 0:
		a.sleep(ctx, step.Wait)
	case step.Hold:
		select {
		case p.added = <-p.s.added:
		case <-ctx.Done():
		}
	case step.Limit != nil:
		w := &Window{Used: 100, ResetsIn: step.Limit.ResetsIn}
		a.mu.Lock()
		if step.Limit.Week {
			a.quota.Week = w
		} else {
			a.quota.FiveHour = w
		}
		q := a.quota
		a.mu.Unlock()
		if !slices.Contains(a.Scenario.Without, "quota") {
			a.notify("quota/status_update", a.pools(q))
		}
		return "", a.usedUp(*step.Limit)
	case step.Error != nil:
		return "", step.Error
	case step.Stop != "":
		return step.Stop, nil
	case step.Crash != "":
		a.crash(step.Crash)
	case step.Send != nil:
		message := fillSession(step.Send, p.s.ID).(object)
		if _, isRequest := message["id"]; isRequest {
			method, _ := message["method"].(string)
			got, ok := a.ask(ctx, method, message["params"])
			a.log("answer", object{"method": method, "answered": ok, "result": got.result, "error": got.failed})
			return "", nil
		}
		a.write(message)
	}
	return "", nil
}

// fillSession copies a message with the ID of the session in its places.
func fillSession(value any, id string) any {
	switch v := value.(type) {
	case string:
		if v == "{session}" {
			return id
		}
	case object:
		out := object{}
		for key, item := range v {
			out[key] = fillSession(item, id)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = fillSession(item, id)
		}
		return out
	}
	return value
}

// say streams a text word by word.
func (a *agent) say(ctx context.Context, s *session, parent, text string) {
	id := a.messageID()
	for _, piece := range strings.SplitAfter(text, " ") {
		if piece == "" || !a.sleep(ctx, a.Scenario.Pace) {
			continue
		}
		a.update(s, "agent_message_chunk", ofHelper(parent, object{"messageId": id, "content": object{"type": "text", "text": piece}}))
	}
}

// ofHelper marks an update as the work of a sub-agent.
func ofHelper(parent string, fields object) object {
	if parent == "" {
		return fields
	}
	fields = maps.Clone(fields)
	mark := object{"parentToolUseId": parent}
	if meta, ok := fields["_meta"].(object); ok {
		if own, ok := meta["claudeCode"].(object); ok {
			maps.Copy(mark, own)
		}
	}
	fields["_meta"] = object{"claudeCode": mark}
	return fields
}

func (p *play) update(parent, kind string, fields object) {
	p.a.update(p.s, kind, ofHelper(parent, fields))
}

func (p *play) callID() string {
	p.calls++
	return fmt.Sprintf("call-%d-%d", p.a.turns(), p.calls)
}

func (p *play) tool(ctx context.Context, parent string, hidden bool, t Tool) (stop string, failed *Error) {
	a, id := p.a, p.callID()
	call := a.toolCall(id, t)
	switch {
	case hidden:
	case a.Face == Claude:
		p.update(parent, "tool_call", begun(call))
		p.update(parent, "tool_call_update", refined(call))
	default:
		p.update(parent, "tool_call", call)
	}
	result := func(status, text string) {
		if !hidden {
			p.update(parent, "tool_call_update", a.result(id, status, text, call))
		}
	}
	if a.Face == Claude && !p.s.tools.has(t) {
		a.log("tool", object{"name": t.Name, "server": t.Server, "answer": "no such tool", "ran": false})
		result("failed", "Error: No such tool available: "+t.Name)
		return "", nil
	}
	allowed := "not asked"
	if t.Ask {
		request := object{"sessionId": p.s.ID, "toolCall": ofHelper(parent, a.request(id, call)), "options": a.permissions(t)}
		if t.Crash != "" {
			a.write(object{"id": "ask-last", "method": "session/request_permission", "params": request})
			a.crash(t.Crash)
			return "", nil
		}
		got, ok := a.ask(ctx, "session/request_permission", request)
		allowed = "nothing"
		var chosen struct {
			Outcome struct {
				Kind   string `json:"outcome"`
				Option string `json:"optionId"`
			} `json:"outcome"`
		}
		if ok && got.failed == nil && json.Unmarshal(got.result, &chosen) == nil && chosen.Outcome.Kind == "selected" {
			allowed = chosen.Outcome.Option
		}
	}
	// Whatever is not a clear yes is a no.
	runs := !t.Ask || strings.HasPrefix(allowed, "allow")
	a.log("tool", object{"name": t.Name, "server": t.Server, "answer": allowed, "ran": runs})
	switch {
	case ctx.Err() != nil:
		result("failed", "The turn was stopped.")
		return "cancelled", nil
	case !runs && a.Face == Codex:
		// This no ends the turn. A refused change of files has no end of its own.
		if call["kind"] != "edit" {
			result("failed", "")
		}
		return "cancelled", nil
	case !runs:
		result("failed", "The user does not want this.")
		return "", nil
	case t.Fails:
		result("failed", t.Output)
	default:
		result("completed", t.Output)
	}
	return "", nil
}

func (p *play) question(ctx context.Context, q Question) (stop string, failed *Error) {
	params := p.a.form(p.callID(), q)
	params["sessionId"] = p.s.ID
	got, ok := p.a.ask(ctx, "elicitation/create", params)
	if !ok {
		return "cancelled", nil
	}
	text := string(got.result)
	if got.failed != nil {
		text = got.failed.Message
	}
	p.a.log("answer", object{"method": "elicitation/create", "result": got.result, "error": got.failed})
	p.a.say(ctx, p.s, "", "The answer is "+text)
	return "", nil
}

func (p *play) helper(ctx context.Context, parent string, h Helper) (stop string, failed *Error) {
	t := Tool{Name: "Agent", Input: object{"description": h.Title, "prompt": h.Title, "subagent_type": "general-purpose"}}
	id := p.callID()
	call := p.a.toolCall(id, t)
	if p.a.Face == Codex {
		call = object{"toolCallId": id, "kind": "other", "title": "spawnAgent", "status": "in_progress", "rawInput": object{"prompt": h.Title}}
	}
	p.update(parent, "tool_call", call)
	if p.a.Face == Claude && !p.s.tools.has(t) {
		p.a.log("tool", object{"name": t.Name, "server": "", "answer": "no such tool", "ran": false})
		p.update(parent, "tool_call_update", object{"toolCallId": id, "status": "failed"})
		return "", nil
	}
	stop, failed = p.steps(ctx, id, h.Steps)
	status := "completed"
	if stop != "" || failed != nil {
		status = "failed"
	}
	p.update(parent, "tool_call_update", object{"toolCallId": id, "status": status})
	return stop, failed
}
