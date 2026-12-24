package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
)

const patience = 10 * time.Second

type object = map[string]any

// scriptedAgent is a Runner whose processes speak the protocol as the test
// tells them. It is written after the public protocol, not recorded.
type scriptedAgent struct {
	mu       sync.Mutex
	caps     object
	version  int
	refuse   map[string]*rpcError // replies by method
	silent   map[string]bool      // methods that get no reply
	replay   []object             // updates before the reply to session/load
	options  []object             // configOptions every new process starts with
	extra    object               // more fields of the reply that opens a session
	info     object               // agentInfo
	meta     object               // _meta of the greeting
	steers   []object             // replies to an addition to the turn, in order
	added    []string             // the additions
	cli      string               // what it prints when asked for its version
	other    string               // the session it opens instead of the asked one
	stuck    bool                 // it accepts choices and keeps its own
	plain    string               // a model that has no levels
	facts    *chattransport.Facts // said while the next Resume replaces the process
	crash    map[sessiontest.Step]bool
	launches []string
	args     [][]string
	received []string
	wire     []message // everything Marshal wrote
	late     string
	proc     *agentProcess
	life     context.Context // of the last process
	stubborn bool            // new processes ignore being told to stop
	block    chan struct{}   // when set, nothing is read before it closes
	nextID   int
	said     int
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func newAgent(caps object) *scriptedAgent {
	return &scriptedAgent{caps: caps, version: 1, refuse: map[string]*rpcError{}, silent: map[string]bool{}, crash: map[sessiontest.Step]bool{}}
}

var (
	canLoad   = object{"loadSession": true}
	canResume = object{"sessionCapabilities": object{"resume": object{}}}
	canBoth   = object{"loadSession": true, "sessionCapabilities": object{"resume": object{}, "fork": object{}}}
	canNone   = object{"sessionCapabilities": object{"resume": nil}}
)

func (a *scriptedAgent) Output(context.Context, string, ...string) ([]byte, error) {
	if a.cli != "" {
		return []byte(a.cli + "\n"), nil
	}
	return nil, errors.New("it prints no version")
}

func (a *scriptedAgent) Start(ctx context.Context, _, _ string, args, _ []string) (chattransport.Process, error) {
	p := &agentProcess{agent: a, lines: make(chan string, 4096), gone: make(chan struct{}), asks: map[string]chan chattransport.Decision{}}
	p.out, p.in = io.Pipe()
	go func() {
		for line := range p.lines {
			_, _ = io.WriteString(p.in, line)
		}
		_ = p.in.Close()
		close(p.gone)
	}()
	a.mu.Lock()
	p.stubborn = a.stubborn
	step := sessiontest.StepStart
	if len(a.launches) > 0 {
		step = sessiontest.StepResume
	}
	a.launches, a.args = append(a.launches, ""), append(a.args, args)
	a.proc, a.life = p, ctx
	a.mu.Unlock()
	if a.crashes(step) {
		p.end()
	}
	return p, nil
}

func (a *scriptedAgent) crashes(step sessiontest.Step) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	hit := a.crash[step]
	delete(a.crash, step)
	return hit
}

func (a *scriptedAgent) current() *agentProcess {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.proc
}

func (a *scriptedAgent) CrashAt(step sessiontest.Step) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.crash[step] = true
}

func (a *scriptedAgent) chunk(text string) object {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.said++
	return object{"sessionUpdate": "agent_message_chunk", "messageId": fmt.Sprintf("m%d", a.said), "content": object{"type": "text", "text": text}}
}

var thought = object{"sessionUpdate": "agent_thought_chunk", "content": object{"type": "text", "text": "hm"}}

// Say writes a message and goes on thinking, which is what ends the message.
func (a *scriptedAgent) Say(text string) {
	p := a.current()
	if a.crashes(sessiontest.StepOutput) {
		p.end()
		return
	}
	p.update(a.chunk(text))
	p.update(thought)
}

func (a *scriptedAgent) Finish() {
	p := a.current()
	if a.crashes(sessiontest.StepResult) {
		p.end()
		return
	}
	p.finish(object{"stopReason": "end_turn"})
}

var onceOptions = []object{
	{"optionId": "always", "name": "Always", "kind": "allow_always"},
	{"optionId": "yes", "name": "Yes", "kind": "allow_once"},
	{"optionId": "never", "name": "Never", "kind": "reject_always"},
	{"optionId": "no", "name": "No", "kind": "reject_once"},
}

func (a *scriptedAgent) Ask(call string) <-chan chattransport.Decision {
	p := a.current()
	if a.crashes(sessiontest.StepAsk) {
		p.end()
		return make(chan chattransport.Decision)
	}
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": call, "title": "Run the checks", "name": "Bash", "kind": "execute", "rawInput": object{"command": "make check"}})
	return p.ask(object{"toolCallId": call}, onceOptions)
}

func (a *scriptedAgent) Late(text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.late = text
}

func (a *scriptedAgent) Launches() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.launches)
}

func (a *scriptedAgent) Received() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.received)
}

// methods lists what Marshal wrote; an answer is "=" and its result.
func (a *scriptedAgent) methods() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, m := range a.wire {
		switch {
		case m.Method != "":
			out = append(out, m.Method)
		case m.Error != nil:
			out = append(out, fmt.Sprintf("!%s %d", m.ID, m.Error.Code))
		default:
			out = append(out, fmt.Sprintf("=%s %s", m.ID, m.Result))
		}
	}
	return out
}

func (a *scriptedAgent) params(t *testing.T, method string) string {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, m := range a.wire {
		if m.Method == method {
			return string(m.Params)
		}
	}
	t.Fatalf("%s was never sent", method)
	return ""
}

type agentProcess struct {
	agent    *scriptedAgent
	out      *io.PipeReader
	in       *io.PipeWriter
	stubborn bool
	gone     chan struct{}

	mu      sync.Mutex
	lines   chan string
	over    bool
	prompt  json.RawMessage // ID of the running one
	session string
	options []object
	asks    map[string]chan chattransport.Decision
}

func (p *agentProcess) raw(line string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.over {
		p.lines <- line + "\n"
	}
}

func (p *agentProcess) write(v object) {
	v["jsonrpc"] = "2.0"
	line, _ := json.Marshal(v)
	p.raw(string(line))
}

func (p *agentProcess) update(update object) {
	p.write(object{"method": "session/update", "params": object{"sessionId": p.id(), "update": update}})
}

func (p *agentProcess) id() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.session
}

func (p *agentProcess) takePrompt() json.RawMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	id := p.prompt
	p.prompt = nil
	return id
}

func (p *agentProcess) finish(result object) {
	p.write(object{"id": p.takePrompt(), "result": result})
}

func (p *agentProcess) ask(call object, options []object) <-chan chattransport.Decision {
	answer := make(chan chattransport.Decision, 1)
	p.agent.mu.Lock()
	p.agent.nextID++
	id := fmt.Sprintf(`"ask-%d"`, p.agent.nextID) // a string, unlike Marshal's own IDs
	p.agent.mu.Unlock()
	p.mu.Lock()
	p.asks[id] = answer
	p.mu.Unlock()
	p.write(object{"id": json.RawMessage(id), "method": "session/request_permission", "params": object{"sessionId": p.id(), "toolCall": call, "options": options}})
	return answer
}

// end stops the process after what it has already written.
func (p *agentProcess) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.over {
		p.over = true
		close(p.lines)
	}
}

// asked is a process told to stop: it says its last words first.
func (p *agentProcess) asked() {
	if p.stubborn {
		return
	}
	p.agent.mu.Lock()
	late := p.agent.late
	p.agent.late = ""
	facts := p.agent.facts
	p.agent.facts = nil
	p.agent.mu.Unlock()
	if facts != nil {
		p.report(*facts)
	}
	if late != "" {
		p.update(p.agent.chunk(late))
		p.finish(object{"stopReason": "end_turn"})
	}
	p.end()
}

func (p *agentProcess) Stdin() io.WriteCloser { return agentStdin{p} }
func (p *agentProcess) Stdout() io.Reader     { return p.out }
func (p *agentProcess) Kill() error           { p.asked(); return nil }
func (p *agentProcess) Wait() error {
	_ = p.out.Close() // like a real process, whose output nobody reads any more
	<-p.gone
	return errors.New("exit status 1")
}

type agentStdin struct{ p *agentProcess }

func (s agentStdin) Close() error { s.p.asked(); return nil }

func (s agentStdin) Write(b []byte) (int, error) {
	p, a := s.p, s.p.agent
	var m message
	if err := json.Unmarshal(b, &m); err != nil || b[len(b)-1] != '\n' || strings.Count(string(b), "\n") != 1 {
		return 0, fmt.Errorf("not one JSON line: %q", b)
	}
	a.mu.Lock()
	block := a.block
	a.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-p.gone:
		}
	}
	if m.Method == "session/prompt" && a.crashes(sessiontest.StepSend) {
		p.end()
		return 0, io.ErrClosedPipe
	}
	p.mu.Lock()
	over := p.over
	p.mu.Unlock()
	if over {
		return 0, io.ErrClosedPipe
	}
	a.mu.Lock()
	a.wire = append(a.wire, m)
	refusal, silent := a.refuse[m.Method], a.silent[m.Method]
	a.mu.Unlock()
	switch {
	case m.Method != "" && silent:
	case m.Method != "" && refusal != nil:
		p.write(object{"id": m.ID, "error": refusal})
	default:
		p.serve(m)
	}
	return len(b), nil
}

func (p *agentProcess) serve(m message) {
	a := p.agent
	var in struct {
		SessionID       string
		ConfigID, Value string
		Prompt          []struct{ Text string }
	}
	_ = json.Unmarshal(m.Params, &in)
	open := func(id string) {
		p.mu.Lock()
		p.session, p.options = id, copyOptions(a.options)
		p.mu.Unlock()
	}
	opened := func(reply object) object {
		for name, value := range a.extra {
			reply[name] = value
		}
		return reply
	}
	switch m.Method {
	case "initialize":
		p.write(object{"id": m.ID, "result": object{"protocolVersion": a.version, "agentCapabilities": a.caps, "authMethods": []any{}, "agentInfo": a.info, "_meta": a.meta}})
	case "_session/steering":
		a.mu.Lock()
		reply := object{"outcome": "injected"}
		if len(a.steers) > 0 {
			reply, a.steers = a.steers[0], a.steers[1:]
		}
		a.added = append(a.added, in.Prompt[0].Text)
		a.mu.Unlock()
		p.write(object{"id": m.ID, "result": reply})
	case "session/new":
		open("new-session")
		p.write(object{"id": m.ID, "result": opened(object{"sessionId": "new-session", "configOptions": a.options})})
	case "session/fork":
		p.write(object{"id": m.ID, "result": object{"sessionId": "copy-of-" + in.SessionID}})
	case "session/load", "session/resume":
		a.mu.Lock()
		a.launches[len(a.launches)-1] = in.SessionID
		a.mu.Unlock()
		open(in.SessionID)
		if a.other != "" {
			p.write(object{"id": m.ID, "result": object{"sessionId": a.other}})
			return
		}
		if m.Method == "session/load" {
			for _, u := range a.replay {
				p.update(u)
			}
		}
		if a.options == nil {
			p.write(object{"id": m.ID, "result": nil})
		} else {
			p.write(object{"id": m.ID, "result": opened(object{"configOptions": a.options})})
		}
	case "session/set_config_option":
		p.mu.Lock()
		for _, o := range p.options {
			if o["id"] == in.ConfigID && !a.stuck {
				o["currentValue"] = in.Value
			}
		}
		if in.Value == a.plain {
			p.options = slices.DeleteFunc(p.options, func(o object) bool { return o["category"] == "thought_level" })
		}
		now := copyOptions(p.options)
		p.mu.Unlock()
		p.write(object{"id": m.ID, "result": object{"configOptions": now}})
		p.update(object{"sessionUpdate": "config_option_update", "configOptions": now}) // some agents say it twice
	case "session/prompt":
		p.mu.Lock()
		p.prompt = m.ID
		p.mu.Unlock()
		a.mu.Lock()
		a.received = append(a.received, in.Prompt[0].Text)
		a.mu.Unlock()
		if a.crashes(sessiontest.StepReceived) {
			p.end()
		}
	case "":
		p.mu.Lock()
		answer := p.asks[string(m.ID)]
		delete(p.asks, string(m.ID))
		p.mu.Unlock()
		if answer == nil {
			return
		}
		if a.crashes(sessiontest.StepDecide) {
			p.end()
		}
		var o outcome
		_ = json.Unmarshal(m.Result, &o)
		answer <- chattransport.Decision{Allow: o.Outcome.Kind == "selected" && o.Outcome.Option == "yes"}
	}
}

func launch() chattransport.Session {
	return chattransport.Session{Binary: "agent", Dir: "/project", Args: []string{"--own"}}
}

func driver(a *scriptedAgent, generation uint64) *Session {
	return New(Options{Name: "synthetic", Command: []string{"serve"}, Version: "1.2.3", KnownResume: true},
		chattransport.DriverOptions{Runner: a, Generation: generation})
}

// TestConforms runs the common rules with each way to continue a session. None
// of its cases may be skipped.
func TestConforms(t *testing.T) {
	for name, caps := range map[string]object{"load": canLoad, "resume": canResume, "both": canBoth} {
		t.Run(name, func(t *testing.T) {
			sessiontest.Run(t, func(t *testing.T, generation uint64) sessiontest.Subject {
				t.Cleanup(func() {
					if t.Skipped() {
						t.Error("a rule was not checked")
					}
				})
				a := newAgent(caps)
				return sessiontest.Subject{Driver: driver(a, generation), Session: launch(), Control: a}
			})
		})
	}
}

func timeout(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func start(t *testing.T, a *scriptedAgent) *Session {
	t.Helper()
	s := driver(a, 1)
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Start(timeout(t, patience), launch()); err != nil {
		t.Fatal(err)
	}
	return s
}

func send(t *testing.T, s *Session, id string) {
	t.Helper()
	if err := s.Send(timeout(t, patience), chattransport.Turn{ID: id, Text: "text of " + id}, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
}

func next(t *testing.T, s *Session) chattransport.Observation {
	t.Helper()
	select {
	case o, ok := <-s.Events():
		if !ok {
			t.Fatal("the stream closed")
		}
		return o
	case <-time.After(patience):
		t.Fatal("nothing happens")
	}
	return chattransport.Observation{}
}

// line describes an observation in one line.
func line(o chattransport.Observation) string {
	if o.Ask != nil {
		return fmt.Sprintf("%s ask %s %s %s", o.Turn, o.Call, o.Ask.ToolName, o.Ask.Summary)
	}
	e := o.Event
	out := fmt.Sprintf("%s %s", o.Turn, e.Kind)
	for _, part := range []string{e.MessageID, e.ToolID, e.ToolName, e.ToolInput, e.Text} {
		if part != "" {
			out += " " + part
		}
	}
	if e.IsError {
		out += " (error)"
	}
	return out
}

// expect reads exactly these observations.
func expect(t *testing.T, s *Session, want ...string) (last chattransport.Observation) {
	t.Helper()
	for i, w := range want {
		last = next(t, s)
		if got := line(last); got != w {
			t.Fatalf("observation %d:\n got %q\nwant %q", i, got, w)
		}
	}
	return last
}

func refused(t *testing.T, err, reason error) {
	t.Helper()
	if !errors.Is(err, chattransport.ErrRefused) || !errors.Is(err, reason) {
		t.Fatalf("got %v, want a refusal because of %q", err, reason)
	}
}

// eventually waits for something that has no observation.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(patience); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func sameJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := errors.Join(json.Unmarshal([]byte(got), &g), json.Unmarshal([]byte(want), &w)); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(g)
	b, _ := json.Marshal(w)
	if string(a) != string(b) {
		t.Fatalf("\n got %s\nwant %s", a, b)
	}
}

func TestGreetingOffersNothingMarshalDoesNotServe(t *testing.T) {
	a := newAgent(canNone)
	a.options = []object{
		{"id": "mode", "category": "mode", "currentValue": "ask"},
		{"id": "model", "category": "model", "currentValue": "model-1"},
		{"id": "fast", "category": "model_config", "currentValue": true},
	}
	s := start(t, a)
	if o := next(t, s); o.At.IsZero() || o.Event.Kind != chattransport.EventSession || o.Event.SessionID != "new-session" || o.Event.Model != "model-1" {
		t.Fatalf("%+v", o.Event)
	}
	sameJSON(t, a.params(t, "initialize"), `{"protocolVersion":1,"clientInfo":{"name":"marshal","title":"Marshal","version":"1.2.3"},
		"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}`)
	sameJSON(t, a.params(t, "session/new"), `{"cwd":"/project","mcpServers":[]}`)
	if !slices.Equal(a.args[0], []string{"serve", "--own"}) {
		t.Fatalf("started with %q", a.args[0])
	}

	b := newAgent(canNone)
	with := New(Options{MCPServers: []MCPServer{{Name: "marshal", Command: "/bin/marshal", Args: []string{"mcp"}, Env: []EnvVar{{"KEY", "value"}}}, {Name: "bare", Command: "/bin/bare"}}},
		chattransport.DriverOptions{Runner: b})
	defer with.Close()
	if err := with.Start(timeout(t, patience), launch()); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, b.params(t, "session/new"), `{"cwd":"/project","mcpServers":[
		{"name":"marshal","command":"/bin/marshal","args":["mcp"],"env":[{"name":"KEY","value":"value"}]},
		{"name":"bare","command":"/bin/bare","args":[],"env":[]}]}`)
}

func TestWhatIsNotAdvertisedIsRefused(t *testing.T) {
	a := newAgent(canNone)
	s := driver(a, 1)
	defer s.Close()
	ctx := timeout(t, patience)
	saved := launch()
	saved.SessionID = "saved"
	// A new session instead of the saved one would lose the conversation.
	refused(t, s.Start(ctx, saved), chattransport.ErrUnsupported)
	if got := a.methods(); !slices.Equal(got, []string{"initialize"}) {
		t.Fatalf("Marshal sent %q", got)
	}
	select {
	case <-a.current().gone:
	default:
		t.Fatal("the process is still there after the refusal")
	}
	if err := s.Start(ctx, launch()); err != nil {
		t.Fatal(err)
	}
	if got := s.Capabilities(); got != (chattransport.Capabilities{Interrupt: true, Permissions: true, NoWithoutWords: true}) {
		t.Fatalf("%+v", got)
	}
	send(t, s, "t1")
	before := a.methods()
	refused(t, s.Resume(ctx, chattransport.SessionRef{ID: "saved"}), chattransport.ErrUnsupported)
	_, err := s.Fork(ctx, chattransport.SessionRef{ID: "saved"})
	refused(t, err, chattransport.ErrUnsupported)
	_, err = s.Limits(ctx)
	refused(t, err, chattransport.ErrUnsupported)
	refused(t, s.Send(ctx, chattransport.Turn{ID: "t2", Text: "also"}, chattransport.Delivery{Steer: "t1"}), chattransport.ErrUnsupported)
	if after := a.methods(); !slices.Equal(before, after) || len(a.Launches()) != 2 {
		t.Fatalf("a refused action reached the agent: %q, %d processes", after[len(before):], len(a.Launches()))
	}
	a.Finish() // and none of it stopped the turn
	expect(t, s, " session", "t1 result")
}

func copyOptions(options []object) []object {
	var out []object
	for _, o := range options {
		out = append(out, maps.Clone(o))
	}
	return out
}

func TestPrefersResumeAndDropsReplay(t *testing.T) {
	for _, c := range []struct {
		caps   object
		method string
	}{{canLoad, "session/load"}, {canBoth, "session/resume"}} {
		a := newAgent(c.caps)
		a.replay = []object{
			{"sessionUpdate": "user_message_chunk", "content": object{"type": "text", "text": "old question"}},
			a.chunk("old answer"),
			{"sessionUpdate": "tool_call", "toolCallId": "old", "title": "Old", "status": "completed"},
		}
		s := driver(a, 1)
		saved := launch()
		saved.SessionID = "saved"
		if err := s.Start(timeout(t, patience), saved); err != nil {
			t.Fatal(err)
		}
		if got := a.methods(); !slices.Equal(got, []string{"initialize", c.method}) {
			t.Fatalf("Marshal sent %q", got)
		}
		sameJSON(t, a.params(t, c.method), `{"sessionId":"saved","cwd":"/project","mcpServers":[]}`)
		send(t, s, "t1")
		a.Say("new answer")
		a.Finish()
		expect(t, s, " session", "t1 text_delta m2 new answer", "t1 text m2 new answer",
			"t1 thinking_delta text-1-1 hm", "t1 thinking text-1-1 hm", "t1 result")
		_ = s.Close()
	}
}

func TestTextKeepsItsPiecesAndOrder(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	p := a.current()
	piece := func(id any, text string) {
		p.update(object{"sessionUpdate": "agent_message_chunk", "messageId": id, "content": object{"type": "text", "text": text}})
	}
	piece("a", "One ")
	p.update(object{"sessionUpdate": "user_note_update"}) // not part of the text
	piece("a", "message.")
	piece("b", "Another.")
	piece(nil, "No ")
	piece(nil, "ID.")
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": "c1", "title": "Read notes", "kind": "read", "status": "pending"})
	p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": "c1", "status": "in_progress"})
	piece(nil, "Next.")
	done := object{"sessionUpdate": "tool_call_update", "toolCallId": "c1", "status": "completed", "content": []object{{"type": "content", "content": object{"type": "text", "text": "two\nlines"}}}}
	p.update(done)
	p.update(done)
	p.write(object{"method": "session/update", "params": object{"sessionId": "another", "update": object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": "not ours"}}}})
	p.finish(object{"stopReason": "end_turn"})
	expect(t, s, " session",
		"t1 text_delta a One ", "t1 text_delta a message.", "t1 text a One message.",
		"t1 text_delta b Another.", "t1 text b Another.",
		"t1 text_delta text-1-1 No ", "t1 text_delta text-1-1 ID.", "t1 text text-1-1 No ID.",
		"t1 tool_use c1 read Read notes",
		"t1 text_delta text-1-2 Next.", "t1 tool_result c1 two lines", "t1 text text-1-2 Next.",
		"t1 result")
}

func TestTextBeforeACrashIsKept(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	a.current().update(a.chunk("half an ans"))
	a.current().end()
	expect(t, s, " session", "t1 text_delta m1 half an ans", "t1 text m1 half an ans",
		"t1 exit synthetic exited before completing message t1: exit status 1 (error)")
}

func TestHowATurnEnds(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	expect(t, s, " session")
	for i, c := range []struct{ reply, want string }{
		{`"result":{"stopReason":"end_turn"}`, ""},
		{`"result":{"stopReason":"max_tokens"}`, " the answer reached the model's length limit (error)"},
		{`"result":{"stopReason":"max_turn_requests"}`, " the turn reached the provider's limit of model requests (error)"},
		{`"result":{"stopReason":"refusal"}`, " the model refused to continue (error)"},
		{`"result":{"stopReason":"cancelled"}`, " interrupted (error)"},
		{`"result":{"stopReason":"later"}`, " the turn stopped without a known reason: later (error)"},
		{`"result":null`, " the turn stopped without a known reason:  (error)"},
		{`"result":7`, " the agent ended the turn with an unreadable reply (error)"},
		{`"other":1`, " the agent sent a reply without a result (error)"},
		{`"error":{"code":-32603,"message":"over\nloaded"}`, " over loaded (-32603) (error)"},
		{`"error":{"code":-32603,"message":"Internal error","data":{"details":"the settings\nwere not confirmed"}}`, " Internal error (-32603): the settings were not confirmed (error)"},
		{`"error":{"code":-32000,"message":"log in"}`, " the provider needs a sign-in: log in (-32000) (error)"},
	} {
		id := fmt.Sprintf("t%d", i)
		send(t, s, id)
		a.current().raw(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,%s}`, a.current().takePrompt(), c.reply))
		if strings.Contains(c.want, "sign-in") {
			if o := expect(t, s, id+" facts"); o.Facts.SignIn != chattransport.SignedOut {
				t.Fatalf("%+v", o.Facts)
			}
		}
		expect(t, s, id+" result"+c.want)
	}
	// The next good answer does not prove which account gave it.
	send(t, s, "later")
	a.Finish()
	if o := expect(t, s, "later facts"); o.Facts.SignIn != chattransport.SignInUnknown {
		t.Fatalf("%+v", o.Facts)
	}
	expect(t, s, "later result")
}

func askOf(t *testing.T, s *Session, want ...string) chattransport.PermissionAsk {
	t.Helper()
	o := expect(t, s, want...)
	if o.Ask == nil {
		t.Fatal("no permission request")
	}
	return *o.Ask
}

func lastSent(t *testing.T, a *scriptedAgent, want string) {
	t.Helper()
	eventually(t, "Marshal never sent "+want, func() bool { m := a.methods(); return m[len(m)-1] == want })
}

func TestPermissionIsForThisOneTimeOnly(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	p := a.current()
	ctx := timeout(t, patience)
	yes, no := chattransport.Decision{Allow: true}, chattransport.Decision{Message: "not now"}

	a.Ask("c1")
	ask := askOf(t, s, " session", "t1 tool_use c1 Bash make check", "t1 ask c1 Bash make check")
	if string(ask.Input) != `{"command":"make check"}` || ask.Provider != "synthetic" {
		t.Fatalf("%s %+v", ask.Input, ask)
	}
	if err := s.Decide(ctx, ask, yes); err != nil {
		t.Fatal(err)
	}
	lastSent(t, a, `="ask-1" {"outcome":{"outcome":"selected","optionId":"yes"}}`)

	a.Ask("c1")
	if err := s.Decide(ctx, askOf(t, s, "t1 ask c1 Bash make check"), no); err != nil {
		t.Fatal(err)
	}
	lastSent(t, a, `="ask-2" {"outcome":{"outcome":"selected","optionId":"no"}}`)

	// Only lasting options: the owner's yes for one time cannot be given, and
	// a no does not become a rule either.
	p.ask(object{"toolCallId": "c2", "title": "Edit"}, []object{onceOptions[0], onceOptions[2]})
	ask = askOf(t, s, "t1 tool_use c2 tool Edit", "t1 ask c2 tool Edit")
	sameJSON(t, string(ask.Input), `{"toolCallId":"c2","title":"Edit"}`)
	refused(t, s.Decide(ctx, ask, yes), errChoice)
	lastSent(t, a, `="ask-2" {"outcome":{"outcome":"selected","optionId":"no"}}`)
	if err := s.Decide(ctx, ask, no); err != nil {
		t.Fatal(err)
	}
	lastSent(t, a, `="ask-3" {"outcome":{"outcome":"cancelled"}}`)
}

func TestPermissionShowsTheLatestInput(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	p := a.current()
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": "c1", "title": "List files", "kind": "execute", "rawInput": object{}})
	p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": "c1", "rawInput": object{"command": "ls"}})
	p.ask(object{"toolCallId": "c1", "rawInput": object{"command": "rm -r build"}}, onceOptions)
	ask := askOf(t, s, " session", "t1 tool_use c1 execute List files", "t1 ask c1 execute rm -r build")
	if string(ask.Input) != `{"command":"rm -r build"}` {
		t.Fatalf("%s", ask.Input)
	}
}

func TestAgentTakesItsRequestBack(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	a.Ask("c1")
	ask := askOf(t, s, " session", "t1 tool_use c1 Bash make check", "t1 ask c1 Bash make check")
	a.TakeBack()
	if o := expect(t, s, "t1 ask_withdrawn"); o.Withdrawn != ask.ID {
		t.Fatalf("withdrew %q, not %q", o.Withdrawn, ask.ID)
	}
	lastSent(t, a, `="ask-1" {"outcome":{"outcome":"cancelled"}}`)
	refused(t, s.Decide(timeout(t, patience), ask, chattransport.Decision{Allow: true}), chattransport.ErrNotPending)
}

func TestInterruptThenPrompt(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	ctx := timeout(t, patience)
	refused(t, s.Interrupt(ctx, "t1"), chattransport.ErrNotRunning)
	send(t, s, "t1")
	refused(t, s.Interrupt(ctx, "t0"), chattransport.ErrNotRunning)
	a.Ask("c1")
	ask := askOf(t, s, " session", "t1 tool_use c1 Bash make check", "t1 ask c1 Bash make check")
	if err := s.Interrupt(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	lastSent(t, a, `="ask-1" {"outcome":{"outcome":"cancelled"}}`)
	refused(t, s.Decide(ctx, ask, chattransport.Decision{Allow: true}), chattransport.ErrNotPending)
	// A request that crossed the interrupt is not shown to the owner.
	a.Ask("c2")
	lastSent(t, a, `="ask-2" {"outcome":{"outcome":"cancelled"}}`)
	refused(t, s.Send(ctx, chattransport.Turn{ID: "t2", Text: "more"}, chattransport.Delivery{}), chattransport.ErrTurnBusy)
	a.current().finish(object{"stopReason": "cancelled"})
	expect(t, s, "t1 tool_use c2 Bash make check", "t1 result interrupted (error)")

	// The next turn is an ordinary one.
	send(t, s, "t3")
	a.Ask("c3")
	if err := s.Decide(ctx, askOf(t, s, "t3 tool_use c3 Bash make check", "t3 ask c3 Bash make check"), chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	a.Finish()
	expect(t, s, "t3 result")
	want := []string{"initialize", "session/new", "session/prompt", "session/cancel",
		`="ask-1" {"outcome":{"outcome":"cancelled"}}`, `="ask-2" {"outcome":{"outcome":"cancelled"}}`,
		"session/prompt", `="ask-3" {"outcome":{"outcome":"selected","optionId":"yes"}}`}
	if got := a.methods(); !slices.Equal(got, want) {
		t.Fatalf("Marshal sent\n%q, want\n%q", got, want)
	}
}

// TestNoYesAfterTheInterrupt answers while the interrupt is being written.
func TestNoYesAfterTheInterrupt(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	ctx := timeout(t, patience)
	send(t, s, "t1")
	a.Ask("c1")
	ask := askOf(t, s, " session", "t1 tool_use c1 Bash make check", "t1 ask c1 Bash make check")
	block := make(chan struct{})
	a.mu.Lock()
	a.block = block
	a.mu.Unlock()
	stopped, decided := make(chan error, 1), make(chan error, 1)
	go func() { stopped <- s.Interrupt(ctx, "t1") }()
	eventually(t, "the interrupt was not written", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.cur.stopping == "t1"
	})
	go func() { decided <- s.Decide(ctx, ask, chattransport.Decision{Allow: true}) }()
	eventually(t, "the answer was not taken", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.cur.asks) == 0
	})
	close(block)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	refused(t, <-decided, errNotSent)
	lastSent(t, a, `="ask-1" {"outcome":{"outcome":"cancelled"}}`)
	if got := a.methods(); len(got) != 5 || got[3] != "session/cancel" {
		t.Fatalf("Marshal sent %q", got)
	}
}

// TestLaunchesDoNotOverlap resumes as soon as the session is on the stream,
// which can be before Start returns.
func TestLaunchesDoNotOverlap(t *testing.T) {
	a := newAgent(canLoad)
	s := start(t, a)
	expect(t, s, " session")
	a.mu.Lock()
	a.silent["session/load"] = true
	a.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	resumed := make(chan error, 1)
	go func() { resumed <- s.Resume(ctx, chattransport.SessionRef{ID: "saved"}) }()
	eventually(t, "nothing was resumed", func() bool { return slices.Contains(a.methods(), "session/load") })
	// The end of the first launch must not open the door for another one.
	s.launched(nil)
	refused(t, s.Resume(ctx, chattransport.SessionRef{ID: "other"}), chattransport.ErrNotRunning)
	cancel()
	refused(t, <-resumed, context.Canceled)
}

func TestFailedOpeningLeavesNothingBehind(t *testing.T) {
	for _, c := range []struct {
		name   string
		break_ func(*scriptedAgent)
		reason error
	}{
		{"other protocol version", func(a *scriptedAgent) { a.version = 2 }, chattransport.ErrUnqualified},
		{"sign-in needed", func(a *scriptedAgent) { a.refuse["session/new"] = &rpcError{Code: codeSignIn, Message: "log in"} }, ErrSignIn},
		{"greeting refused", func(a *scriptedAgent) { a.refuse["initialize"] = &rpcError{Code: -1, Message: "no"} }, chattransport.ErrRefused},
		{"no reply", func(a *scriptedAgent) { a.silent["session/new"] = true }, context.DeadlineExceeded},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := newAgent(canNone)
			c.break_(a)
			s := driver(a, 1)
			defer s.Close()
			wait := patience
			if len(a.silent) > 0 {
				wait = 200 * time.Millisecond
			}
			refused(t, s.Start(timeout(t, wait), launch()), c.reason)
			select {
			case <-a.current().gone:
			default:
				t.Fatal("the process is still there")
			}
			refused(t, s.Send(timeout(t, patience), chattransport.Turn{ID: "t1", Text: "x"}, chattransport.Delivery{}), chattransport.ErrNotRunning)
			a.mu.Lock()
			a.version, a.refuse, a.silent = 1, nil, nil
			a.mu.Unlock()
			if err := s.Start(timeout(t, patience), launch()); err != nil {
				t.Fatal(err)
			}
			if o := expect(t, s, " session"); o.Generation != 1 {
				t.Fatalf("generation %d", o.Generation)
			}
		})
	}
	s := driver(newAgent(canNone), 1)
	refused(t, s.Start(context.Background(), chattransport.Session{Dir: "/project"}), chattransport.ErrUnqualified)
	refused(t, s.Start(context.Background(), chattransport.Session{Binary: "agent", Dir: "project"}), chattransport.ErrRefused)
	if got := s.runner.(*scriptedAgent).Launches(); len(got) != 0 {
		t.Fatalf("%d processes started", len(got))
	}
}

func TestCloseEndsAWaitingStart(t *testing.T) {
	a := newAgent(canNone)
	a.silent["initialize"] = true
	s := driver(a, 1)
	failed := make(chan error, 1)
	go func() { failed <- s.Start(context.Background(), launch()) }()
	eventually(t, "nothing was started", func() bool { return len(a.methods()) == 1 })
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-failed:
		refused(t, err, chattransport.ErrDriverClosed)
	case <-time.After(patience):
		t.Fatal("Start still waits")
	}
}

func TestProcessOutlivesTheContextOfStart(t *testing.T) {
	a := newAgent(canNone)
	s := driver(a, 1)
	ctx, cancel := context.WithCancel(context.Background())
	if err := s.Start(ctx, launch()); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := a.life.Err(); err != nil {
		t.Fatal("the process was tied to the context of Start")
	}
	send(t, s, "t1")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if a.life.Err() == nil {
		t.Fatal("the context of the process was not released")
	}
}

func TestBlockedAgentLeavesTheDeliveryUncertain(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	block := make(chan struct{})
	a.mu.Lock()
	a.block = block
	a.mu.Unlock()
	err := s.Send(timeout(t, 50*time.Millisecond), chattransport.Turn{ID: "t1", Text: "hello"}, chattransport.Delivery{})
	if err == nil || errors.Is(err, chattransport.ErrRefused) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want an uncertain delivery", err)
	}
	// The interrupt never gets to the agent, so it is a plain refusal.
	refused(t, s.Interrupt(timeout(t, 50*time.Millisecond), "t1"), context.DeadlineExceeded)
	refused(t, s.Send(timeout(t, patience), chattransport.Turn{ID: "t2", Text: "again"}, chattransport.Delivery{}), chattransport.ErrTurnBusy)
	close(block)
	eventually(t, "the message was lost", func() bool { return len(a.Received()) == 1 })
	a.Finish()
	expect(t, s, " session", "t1 result")
	if slices.Contains(a.methods(), "session/cancel") {
		t.Fatal("the refused interrupt was sent")
	}
}

// TestRefusedMessageLeavesTheSessionFree holds the pipe with another write, so
// the message is given up before any of it is written.
func TestRefusedMessageLeavesTheSessionFree(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	block := make(chan struct{})
	a.mu.Lock()
	a.block = block
	a.mu.Unlock()
	g := s.cur
	a.current().write(object{"id": 1, "method": "fs/read_text_file"})
	eventually(t, "the answer was not written", func() bool { return len(g.client.slot) == 1 })
	refused(t, s.Send(timeout(t, 50*time.Millisecond), chattransport.Turn{ID: "t1", Text: "given up"}, chattransport.Delivery{}), context.DeadlineExceeded)
	close(block)
	send(t, s, "t2")
	a.Finish()
	expect(t, s, " session", "t2 result")
	if got := a.Received(); !slices.Equal(got, []string{"text of t2"}) {
		t.Fatalf("the agent received %q", got)
	}
}

func TestResumeWaitsForTheOldProcess(t *testing.T) {
	a := newAgent(canLoad)
	a.stubborn = true
	s := start(t, a)
	old := a.current()
	refused(t, s.Resume(timeout(t, 50*time.Millisecond), chattransport.SessionRef{ID: "saved"}), context.DeadlineExceeded)
	if got := a.Launches(); len(got) != 1 {
		t.Fatalf("%d processes run at the same time", len(got))
	}
	refused(t, s.Send(timeout(t, patience), chattransport.Turn{ID: "t1", Text: "x"}, chattransport.Delivery{}), chattransport.ErrNotRunning)
	a.mu.Lock()
	a.stubborn = false
	a.mu.Unlock()
	old.end()
	if err := s.Resume(timeout(t, patience), chattransport.SessionRef{ID: "saved"}); err != nil {
		t.Fatal(err)
	}
	if got := a.Launches(); !slices.Equal(got, []string{"", "saved"}) {
		t.Fatalf("processes %q", got)
	}
}

// synthetic agent process, for the test below.
func TestMain(m *testing.M) {
	if os.Getenv("SYNTHETIC_ACP_AGENT") == "1" {
		pipeAgent()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func pipeAgent() {
	in := bufio.NewScanner(os.Stdin)
	say := func(format string, args ...any) { fmt.Printf(format+"\n", args...) }
	say("synthetic agent, ready") // not a message
	for in.Scan() {
		var m message
		if json.Unmarshal(in.Bytes(), &m) != nil {
			os.Exit(3)
		}
		switch m.Method {
		case "initialize":
			say(`{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{}}}`, m.ID)
		case "session/new":
			say(`{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"s"}}`, m.ID)
		case "session/prompt":
			if strings.Contains(string(m.Params), "text of hang") {
				_ = os.Stdout.Close() // it stays, but can say nothing more
				time.Sleep(time.Minute)
			}
			say(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":"hi"}}}}`)
			say(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`, m.ID)
		}
	}
}

type pipeRunner struct{ cmds []*exec.Cmd }

type pipeProcess struct {
	*exec.Cmd
	in  io.WriteCloser
	out io.Reader
}

func (p pipeProcess) Stdin() io.WriteCloser { return p.in }
func (p pipeProcess) Stdout() io.Reader     { return p.out }
func (p pipeProcess) Kill() error           { return p.Process.Kill() }

func (r *pipeRunner) Output(context.Context, string, ...string) ([]byte, error) { return nil, nil }
func (r *pipeRunner) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir, cmd.Env = dir, env
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	r.cmds = append(r.cmds, cmd)
	return pipeProcess{cmd, in, out}, cmd.Start()
}

// TestRealPipes holds a conversation with a separate process.
func TestRealPipes(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := &pipeRunner{}
	session := chattransport.Session{Binary: binary, Dir: t.TempDir(), Env: append(os.Environ(), "SYNTHETIC_ACP_AGENT=1", "GORACE=atexit_sleep_ms=0")}
	open := func() *Session {
		s := New(Options{Name: "synthetic"}, chattransport.DriverOptions{Runner: r})
		if err := s.Start(timeout(t, patience), session); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	send(t, s, "t1")
	expect(t, s, " session", "t1 text_delta m hi", "t1 text m hi", "t1 result")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if state := r.cmds[0].ProcessState; state == nil || !state.Success() {
		t.Fatalf("the agent did not end by itself when its input closed: %v", state)
	}
	// An agent that closes its output but stays is stopped, not waited for.
	s = open()
	defer s.Close()
	send(t, s, "hang")
	expect(t, s, " session", "hang exit synthetic exited before completing message hang: signal: killed (error)")
}

func TestRequestsEndWithTheirTurn(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	a.Ask("c1")
	ask := askOf(t, s, " session", "t1 tool_use c1 Bash make check", "t1 ask c1 Bash make check")
	a.Finish()
	if o := expect(t, s, "t1 ask_withdrawn"); o.Withdrawn != ask.ID {
		t.Fatalf("withdrew %q, not %q", o.Withdrawn, ask.ID)
	}
	expect(t, s, "t1 result")
	refused(t, s.Decide(timeout(t, patience), ask, chattransport.Decision{Allow: true}), chattransport.ErrNotPending)
}
