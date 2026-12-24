//go:build governed

package codexrpc_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/codexrpc"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/usage"
)

// patience is only reached by a test that fails.
const patience = 10 * time.Second

type object = map[string]any

const (
	askCommand     = "item/commandExecution/requestApproval"
	askFiles       = "item/fileChange/requestApproval"
	askPermissions = "item/permissions/requestApproval"
	askServer      = "mcpServer/elicitation/request"
	askQuestions   = "item/tool/requestUserInput"
)

// syntheticCodex is a Runner whose processes speak the app-server protocol as
// the test tells them. Its messages were written by hand after the schema that
// Codex prints; they are not a recording.
type syntheticCodex struct {
	mu       sync.Mutex
	opened   object                 // changes to the reply that opens a thread
	refuse   map[string]object      // error replies by method
	silent   map[string]bool        // methods that get no reply
	hold     map[string]chan object // methods whose reply the test gives
	crash    map[sessiontest.Step]bool
	launches []string
	args     [][]string
	received []string
	wire     []message // everything Marshal wrote
	late     string
	proc     *codexProcess
	life     context.Context // of the last process
	stubborn bool            // new processes ignore being told to stop
	deaf     bool            // new processes ignore that their input closed
	block    chan struct{}   // when set, a turn/steer is not read before it closes
	blocked  chan struct{}   // tells that one is held back
	exit     error
	nextID   int
	said     int
	agent    string                                // its name and version
	preset   map[string]func(params object) object // answers of new processes
	play     func(*codexProcess, message) bool     // takes a message instead of the rest
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func newCodex() *syntheticCodex {
	return &syntheticCodex{
		opened: object{}, refuse: map[string]object{}, silent: map[string]bool{},
		hold: map[string]chan object{}, crash: map[sessiontest.Step]bool{}, exit: errors.New("exit status 1"),
		blocked: make(chan struct{}, 1), agent: "synthetic",
	}
}

func (c *syntheticCodex) Output(context.Context, string, ...string) ([]byte, error) {
	return nil, errors.New("nobody asked for a version")
}

func (c *syntheticCodex) Start(ctx context.Context, _, dir string, args, _ []string) (chattransport.Process, error) {
	p := &codexProcess{codex: c, dir: dir, lines: make(chan string, 4096), gone: make(chan struct{}), asks: map[string]chan json.RawMessage{},
		answers: map[string]func(object) object{}, waiting: map[string][]message{}}
	p.out, p.in = io.Pipe()
	go func() {
		for line := range p.lines {
			_, _ = io.WriteString(p.in, line)
		}
		_ = p.in.Close()
		close(p.gone)
	}()
	c.mu.Lock()
	p.stubborn, p.deaf = c.stubborn, c.deaf
	step := sessiontest.StepStart
	if len(c.launches) > 0 {
		step = sessiontest.StepResume
	}
	c.launches, c.args = append(c.launches, ""), append(c.args, args)
	c.proc, c.life = p, ctx
	maps.Copy(p.answers, c.preset)
	c.mu.Unlock()
	if c.crashes(step) {
		p.end()
	}
	return p, nil
}

func (c *syntheticCodex) crashes(step sessiontest.Step) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	hit := c.crash[step]
	delete(c.crash, step)
	return hit
}

func (c *syntheticCodex) current() *codexProcess {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.proc
}

func (c *syntheticCodex) CrashAt(step sessiontest.Step) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.crash[step] = true
}

func (c *syntheticCodex) Say(text string) {
	p := c.current()
	if c.crashes(sessiontest.StepOutput) {
		p.end()
		return
	}
	p.say(text)
}

func (c *syntheticCodex) Finish() {
	p := c.current()
	if c.crashes(sessiontest.StepResult) {
		p.end()
		return
	}
	p.complete("completed", nil)
}

func (c *syntheticCodex) Ask(call string) <-chan chattransport.Decision {
	p := c.current()
	answer := make(chan chattransport.Decision, 1)
	if c.crashes(sessiontest.StepAsk) {
		p.end()
		return answer
	}
	p.event("item/started", object{"item": object{"type": "commandExecution", "id": call, "command": "make check", "status": "inProgress"}})
	reply := p.ask(askCommand, object{"itemId": call, "command": "make check", "cwd": "/project"})
	go func() {
		select {
		case raw := <-reply:
			answer <- chattransport.Decision{Allow: string(raw) == `{"decision":"accept"}`}
		case <-p.gone:
		}
	}()
	return answer
}

func (c *syntheticCodex) Late(text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.late = text
}

func (c *syntheticCodex) Launches() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.launches)
}

func (c *syntheticCodex) Received() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.received)
}

// sent lists the parameters of every message Marshal wrote with this method.
func (c *syntheticCodex) sent(method string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, m := range c.wire {
		if m.Method == method {
			out = append(out, string(m.Params))
		}
	}
	return out
}

type codexProcess struct {
	codex    *syntheticCodex
	dir      string
	out      *io.PipeReader
	in       *io.PipeWriter
	stubborn bool
	deaf     bool
	gone     chan struct{}

	mu     sync.Mutex
	lines  chan string
	over   bool
	thread string
	turn   string
	turns  int
	asks   map[string]chan json.RawMessage

	// What this process says about Codex itself. A question waits until the
	// test gives its answer: a result, or an error as object{"error": ...}.
	answers map[string]func(params object) object
	waiting map[string][]message
	output  int64 // tokens of the thread

	settings map[string]string
	last     func() // its last words, when it is told to stop
}

// tells answers a question about Codex, also one that waits already.
func (p *codexProcess) tells(method string, answer func(params object) object) {
	p.mu.Lock()
	p.answers[method] = answer
	waiting := p.waiting[method]
	delete(p.waiting, method)
	p.mu.Unlock()
	for _, m := range waiting {
		p.about(m)
	}
}

// about answers a question about Codex, or lets it wait.
func (p *codexProcess) about(m message) {
	p.mu.Lock()
	answer := p.answers[m.Method]
	if answer == nil {
		p.waiting[m.Method] = append(p.waiting[m.Method], m)
	}
	p.mu.Unlock()
	if answer == nil {
		return
	}
	params := object{}
	_ = json.Unmarshal(m.Params, &params)
	reply := answer(params)
	if reply["error"] != nil {
		p.write(object{"id": m.ID, "error": reply["error"]})
		return
	}
	p.write(object{"id": m.ID, "result": reply})
}

func (p *codexProcess) raw(line string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.over {
		p.lines <- line
	}
}

func (p *codexProcess) write(v object) {
	line, _ := json.Marshal(v)
	p.raw(string(line) + "\n")
}

// scoped adds the present thread and turn where the test names none.
func (p *codexProcess) scoped(params object) object {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := object{"threadId": p.thread, "turnId": p.turn}
	for k, v := range params {
		out[k] = v
	}
	return out
}

func (p *codexProcess) event(method string, params object) {
	p.write(object{"method": method, "params": p.scoped(params)})
}

func (p *codexProcess) say(text string) {
	c := p.codex
	c.mu.Lock()
	c.said++
	id := fmt.Sprintf("message-%d", c.said)
	c.mu.Unlock()
	p.event("item/started", object{"item": object{"type": "agentMessage", "id": id, "text": ""}})
	p.event("item/agentMessage/delta", object{"itemId": id, "delta": text})
	p.event("item/completed", object{"item": object{"type": "agentMessage", "id": id, "text": text}})
}

func (p *codexProcess) complete(status string, failure object) {
	id := p.scoped(nil)["turnId"]
	p.write(object{"method": "turn/completed", "params": object{
		"threadId": p.scoped(nil)["threadId"], "turn": object{"id": id, "items": []any{}, "status": status, "error": failure}}})
}

// ask sends a request. The channel gives the result, or the error, it gets.
func (p *codexProcess) ask(method string, params object) <-chan json.RawMessage {
	c := p.codex
	c.mu.Lock()
	c.nextID++
	id := fmt.Sprintf(`"ask-%d"`, c.nextID) // a string, unlike Marshal's own IDs
	c.mu.Unlock()
	answer := make(chan json.RawMessage, 1)
	p.mu.Lock()
	p.asks[id] = answer
	p.mu.Unlock()
	p.write(object{"id": json.RawMessage(id), "method": method, "params": p.scoped(params)})
	return answer
}

// end stops the process after what it has already written.
func (p *codexProcess) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.over {
		p.over = true
		close(p.lines)
	}
}

// told is a process told to stop: it says its last words first.
func (p *codexProcess) told() {
	if p.stubborn {
		return
	}
	p.codex.mu.Lock()
	late := p.codex.late
	p.codex.late = ""
	p.codex.mu.Unlock()
	if late != "" {
		p.say(late)
		p.complete("completed", nil)
	}
	p.mu.Lock()
	last := p.last
	p.last = nil
	p.mu.Unlock()
	if last != nil {
		last()
	}
	p.end()
}

func (p *codexProcess) Stdin() io.WriteCloser { return codexStdin{p} }
func (p *codexProcess) Stdout() io.Reader     { return p.out }
func (p *codexProcess) Kill() error           { p.told(); return nil }
func (p *codexProcess) Wait() error {
	_ = p.out.Close() // like a real process, whose output nobody reads any more
	<-p.gone
	return p.codex.exit
}

type codexStdin struct{ p *codexProcess }

func (s codexStdin) Close() error {
	if !s.p.deaf {
		s.p.told()
	}
	return nil
}

func (s codexStdin) Write(b []byte) (int, error) {
	p, c := s.p, s.p.codex
	var m message
	if err := json.Unmarshal(b, &m); err != nil || strings.Count(string(b), "\n") != 1 {
		return 0, fmt.Errorf("not one JSON line: %q", b)
	}
	p.mu.Lock()
	over := p.over
	p.mu.Unlock()
	if over {
		return 0, io.ErrClosedPipe
	}
	if m.Method == "turn/start" && c.crashes(sessiontest.StepSend) {
		p.end() // it left Marshal, and nobody took it
		return len(b), nil
	}
	c.mu.Lock()
	block := c.block
	c.mu.Unlock()
	if block != nil && m.Method == "turn/steer" {
		c.blocked <- struct{}{}
		<-block
	}
	c.mu.Lock()
	c.wire = append(c.wire, m)
	refusal, silent, hold := c.refuse[m.Method], c.silent[m.Method], c.hold[m.Method]
	play := c.play
	c.mu.Unlock()
	if play != nil {
		if !play(p, m) && m.ID != nil && m.Method != "" {
			p.write(object{"id": m.ID, "error": object{"code": -32601, "message": "not recorded"}})
		}
		return len(b), nil
	}
	switch {
	case m.Method == "":
		p.answered(m)
	case silent:
	case refusal != nil:
		p.write(object{"id": m.ID, "error": refusal})
	case hold != nil:
		go func() {
			reply := <-hold
			reply["id"] = m.ID
			p.write(reply)
		}()
	default:
		p.serve(m)
	}
	return len(b), nil
}

func (p *codexProcess) answered(m message) {
	p.mu.Lock()
	answer := p.asks[string(m.ID)]
	delete(p.asks, string(m.ID))
	p.mu.Unlock()
	if answer == nil {
		return
	}
	if p.codex.crashes(sessiontest.StepDecide) {
		p.end()
	}
	if m.Error != nil {
		answer <- m.Error
		return
	}
	answer <- m.Result
}

func (p *codexProcess) serve(m message) {
	c := p.codex
	var in struct {
		ThreadID string
		Expected string `json:"expectedTurnId"`
		Input    []struct{ Text string }
	}
	_ = json.Unmarshal(m.Params, &in)
	switch m.Method {
	case "initialize":
		p.write(object{"id": m.ID, "result": object{"userAgent": c.agent}})
	case "thread/start", "thread/resume":
		id := "new-thread"
		if in.ThreadID != "" {
			id = in.ThreadID
		}
		c.mu.Lock()
		c.launches[len(c.launches)-1] = in.ThreadID
		reply := object{
			"thread": object{"id": id, "sessionId": "not-the-thread"}, "model": "synthetic-model", "cwd": p.dir,
			"approvalsReviewer": "user", "approvalPolicy": "on-request", "sandbox": object{"type": "workspaceWrite"},
		}
		for k, v := range c.opened {
			reply[k] = v
		}
		c.mu.Unlock()
		p.mu.Lock()
		p.thread = id
		p.mu.Unlock()
		p.write(object{"id": m.ID, "result": reply})
	case "turn/start":
		c.mu.Lock()
		c.received = append(c.received, in.Input[0].Text)
		c.mu.Unlock()
		if c.crashes(sessiontest.StepReceived) {
			p.end()
			return
		}
		id := p.open()
		// Codex sends the event and the reply apart from each other.
		p.write(object{"method": "turn/started", "params": object{"threadId": in.ThreadID, "turn": object{"id": id}}})
		p.write(object{"id": m.ID, "result": object{"turn": object{"id": id, "status": "inProgress"}}})
	case "turn/steer":
		if now := p.scoped(nil)["turnId"]; now != in.Expected {
			p.write(object{"id": m.ID, "error": object{"code": -32600, "message": "expected another turn"}})
			return
		}
		c.mu.Lock()
		c.received = append(c.received, in.Input[0].Text)
		c.mu.Unlock()
		p.write(object{"id": m.ID, "result": object{"turnId": in.Expected}})
	case "turn/interrupt":
		p.write(object{"id": m.ID, "result": object{}})
		p.complete("interrupted", nil)
	case "initialized":
	case "thread/fork":
		p.write(object{"id": m.ID, "result": object{"thread": object{"id": "copy-of-" + in.ThreadID}}})
	case "thread/unsubscribe":
		p.write(object{"id": m.ID, "result": object{"status": "unsubscribed"}})
	case "thread/compact/start":
		if c.preset[m.Method] != nil {
			p.about(m)
			return
		}
		p.write(object{"id": m.ID, "result": object{}})
		p.write(object{"method": "turn/started", "params": object{"threadId": in.ThreadID, "turn": object{"id": p.open()}}})
	case "review/start":
		id := p.open()
		p.write(object{"id": m.ID, "result": object{"turn": object{"id": id}, "reviewThreadId": in.ThreadID}})
		p.write(object{"method": "turn/started", "params": object{"threadId": in.ThreadID, "turn": object{"id": id}}})
	default:
		p.about(m)
	}
}

// open begins the next turn.
func (p *codexProcess) open() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.turns++
	p.turn = fmt.Sprintf("codex-turn-%d", p.turns)
	return p.turn
}

func session() chattransport.Session { return chattransport.Session{Binary: "codex", Dir: "/project"} }

func driver(c *syntheticCodex, generation uint64) *codexrpc.Session {
	return codexrpc.NewSession(codexrpc.Options{Version: "1.2.3"}, chattransport.DriverOptions{Runner: c, Generation: generation})
}

// The common rules. The driver has every action the suite can skip for, so a
// skipped rule is a failure.
func TestSessionConforms(t *testing.T) {
	sessiontest.Run(t, func(t *testing.T, generation uint64) sessiontest.Subject {
		t.Cleanup(func() {
			if t.Skipped() {
				t.Error("a common rule was skipped")
			}
		})
		c := newCodex()
		c.opened["model"], c.opened["reasoningEffort"] = "model-a", "low" // as in the suite's facts
		return sessiontest.Subject{Driver: driver(c, generation), Session: session(), Control: c}
	})
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	t.Cleanup(cancel)
	return ctx
}

func start(t *testing.T, c *syntheticCodex) *codexrpc.Session {
	t.Helper()
	d := driver(c, 1)
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Start(testContext(t), session()); err != nil {
		t.Fatal(err)
	}
	return d
}

func send(t *testing.T, d *codexrpc.Session, id string) {
	t.Helper()
	if err := d.Send(testContext(t), text(id), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
}

func text(id string) chattransport.Turn { return chattransport.Turn{ID: id, Text: "text of " + id} }

// startTurn gives a session whose first turn runs and whose opening events are
// read.
func startTurn(t *testing.T, c *syntheticCodex) *codexrpc.Session {
	t.Helper()
	d := start(t, c)
	send(t, d, "one")
	if o := observe(t, d); o.Event == nil || o.Event.Kind != chattransport.EventSession {
		t.Fatalf("the first observation is %s", show(o))
	}
	return d
}

func observe(t *testing.T, d *codexrpc.Session) chattransport.Observation {
	t.Helper()
	select {
	case o, ok := <-d.Events():
		if !ok {
			t.Fatal("the stream closed")
		}
		return o
	case <-time.After(patience):
		t.Fatal("no observation")
	}
	return chattransport.Observation{}
}

func show(o chattransport.Observation) string {
	if o.Ask != nil {
		return fmt.Sprintf("%s ask %s [%s] %s", o.Turn, o.Call, o.Ask.ToolName, o.Ask.Summary)
	}
	e := o.Event
	if string(o.Turn) != e.TurnID || o.Call != e.ToolID {
		return fmt.Sprintf("event and observation disagree: %+v %+v", o, e)
	}
	s := string(o.Turn) + " " + string(e.Kind)
	for _, part := range []string{e.SessionID, e.Model, e.MessageID, e.ToolID, e.ToolName, e.ToolInput, e.Text} {
		if part != "" {
			s += " | " + part
		}
	}
	if e.IsError {
		s += " | error"
	}
	return s
}

// expect reads past the facts, which come whenever Codex has answered.
func expect(t *testing.T, d *codexrpc.Session, want ...string) {
	t.Helper()
	for _, w := range want {
		o := observe(t, d)
		for o.Facts != nil {
			o = observe(t, d)
		}
		if got := show(o); got != w {
			t.Fatalf("got\n %s\nwant\n %s", got, w)
		}
	}
}

func wantRefused(t *testing.T, err, reason error) {
	t.Helper()
	if !errors.Is(err, chattransport.ErrRefused) || !errors.Is(err, reason) {
		t.Fatalf("got %v, want a refusal because of %v", err, reason)
	}
}

func wantUncertain(t *testing.T, err error) {
	t.Helper()
	if err == nil || errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("got %v, want an open outcome", err)
	}
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(patience); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

// One whole conversation with every kind of step.
func TestSessionConversation(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	p.event("item/started", object{"item": object{"type": "userMessage", "id": "u", "content": []any{}}})
	p.event("item/completed", object{"item": object{"type": "reasoning", "id": "r", "summary": []string{"hm"}}})
	p.say("I will look.")
	p.event("item/started", object{"item": object{"type": "commandExecution", "id": "c1", "command": "ls\n-la", "status": "inProgress"}})
	p.event("item/completed", object{"item": object{"type": "commandExecution", "id": "c1", "command": "ls\n-la", "status": "completed", "aggregatedOutput": "a\nb", "exitCode": 0}})
	p.event("item/completed", object{"item": object{"type": "commandExecution", "id": "c2", "command": "false", "status": "failed", "aggregatedOutput": "no", "exitCode": 3}})
	p.event("item/started", object{"item": object{"type": "mcpToolCall", "id": "m1", "server": "marshal", "tool": "status", "arguments": object{"query": "runs"}, "status": "inProgress"}})
	p.event("item/completed", object{"item": object{"type": "mcpToolCall", "id": "m1", "server": "marshal", "tool": "status", "arguments": object{}, "status": "failed", "error": object{"message": "no run"}}})
	p.event("item/completed", object{"item": object{"type": "webSearch", "id": "w1", "query": "go"}})
	p.event("item/completed", object{"item": object{"type": "userMessage", "id": "u", "content": []any{object{"type": "text", "text": "hi"}}}})
	p.event("item/completed", object{"item": object{"type": "imageGeneration", "id": "i1", "result": 5, "text": object{}}})
	p.event("item/started", object{"threadId": "sub-agent", "item": object{"type": "commandExecution", "id": "x", "command": "hidden"}})
	p.event("item/agentMessage/delta", object{"threadId": "sub-agent", "itemId": "x", "delta": "hidden"})
	p.event("error", object{"willRetry": true, "error": object{"message": "stream lost"}})
	p.event("model/rerouted", object{"fromModel": "big", "toModel": "small", "reason": "highRiskCyberActivity"})
	p.complete("completed", nil)
	expect(t, d,
		"one thinking | codex-turn-1:r | hm",
		"one text_delta | codex-turn-1:message-1 | I will look.",
		"one text | codex-turn-1:message-1 | I will look.",
		"one tool_use | c1 | shell | ls -la",
		"one tool_result | c1 | a b",
		"one tool_use | c2 | shell | false",
		"one tool_result | c2 | exit code 3: no | error",
		"one tool_use | m1 | mcp__marshal__status | runs",
		"one tool_result | m1 | failed: no run | error",
		"one tool_use | w1 | web_search | go",
		"one tool_result | w1",
		"one error | Codex tries again: stream lost | error",
		"one error | Codex uses the model small instead of big",
		"one result | new-thread",
	)
	want := `{"clientUserMessageId":"one","input":[{"text":"text of one","type":"text"}],"threadId":"new-thread"}`
	if got := c.sent("turn/start"); len(got) != 1 || got[0] != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

// The greeting and the launch, and that the thread is the owner's to approve.
func TestSessionOpening(t *testing.T) {
	c := newCodex()
	c.opened = object{"sandbox": object{"type": "readOnly"}}
	d := driver(c, 1)
	defer d.Close()
	s := session()
	s.Args = []string{"-c", `mcp_servers.marshal.command="marshal"`, "--model", "gpt-x", "--sandbox=read-only", "-a", "on-request", "--enable", "goals", "--strict-config"}
	if err := d.Start(testContext(t), s); err != nil {
		t.Fatal(err)
	}
	expect(t, d, " session | new-thread | synthetic-model", " error | Codex uses the model synthetic-model instead of gpt-x")
	own := newCodex()
	other := driver(own, 1)
	defer other.Close()
	listed := session()
	listed.Args = []string{"-c", "sandbox_mode=workspace-write", "-c", `sandbox_workspace_write={writable_roots=["` + listed.Dir + `"]}`}
	if err := other.Start(testContext(t), listed); err != nil {
		t.Errorf("Codex does not name the thread's own folder among the writable ones: %v", err)
	}
	want := []string{"app-server", "-c", `mcp_servers.marshal.command="marshal"`, "-c", `model="gpt-x"`, "-c", `sandbox_mode="read-only"`,
		"-c", `approval_policy="on-request"`, "--enable", "goals", "--strict-config"}
	if !slices.Equal(c.args[0], want) {
		t.Fatalf("launched with\n %q\nwant\n %q", c.args[0], want)
	}
	if got := c.sent("initialize"); !strings.Contains(got[0], `"clientInfo":{"name":"marshal","title":"Marshal","version":"1.2.3"}`) {
		t.Fatalf("greeting %s", got)
	}
	if len(c.sent("initialized")) != 1 {
		t.Fatal("the greeting was not finished")
	}
	if got := c.sent("thread/start"); len(got) != 1 || got[0] != `{"approvalsReviewer":"user","model":"gpt-x"}` {
		t.Fatalf("thread/start %s", got)
	}
	if err := d.Resume(testContext(t), chattransport.SessionRef{ID: "saved"}); err != nil {
		t.Fatal(err)
	}
	if got := c.sent("thread/resume"); len(got) != 1 || got[0] != `{"approvalPolicy":"on-request","approvalsReviewer":"user","cwd":"/project","excludeTurns":true,"model":"gpt-x","sandbox":"read-only","threadId":"saved"}` {
		t.Fatalf("thread/resume %s", got)
	}
	if !slices.Equal(c.args[1], want) {
		t.Fatalf("the next process got other options: %q", c.args[1])
	}
}

// An option that app-server does not know is named, never dropped.
func TestSessionRefusesOptionsItCannotCarry(t *testing.T) {
	for _, args := range [][]string{
		{"-p", "profile"}, {"--approve-for-me"}, {"--dangerously-bypass-approvals-and-sandbox"}, {"--add-dir", "/x"},
		{"-mgpt"}, {"a prompt"}, {"--"}, {"--strict-config=1"},
		{"--model"}, {"-c"}, {"-c", "sandbox_workspace_write.writable_roots=[/x]"},
	} {
		c := newCodex()
		d := driver(c, 1)
		s := session()
		s.Args = args
		err := d.Start(testContext(t), s)
		wantRefused(t, err, chattransport.ErrUnqualified)
		if name, _, _ := strings.Cut(args[0], "="); len(args) == 1 && !strings.Contains(err.Error(), name) {
			t.Errorf("%q: the reason names no option: %v", args, err)
		}
		if len(c.Launches()) != 0 {
			t.Errorf("%q: a process was started", args)
		}
		_ = d.Close()
	}
}

// Whatever Codex opens instead of what was asked is closed again, and the
// launch can be repeated.
func TestSessionRefusesAnotherOpening(t *testing.T) {
	wide := []string{"-c", "sandbox_mode=workspace-write", "-c", `sandbox_workspace_write.writable_roots=["/own"]`, "-c", "sandbox_workspace_write.network_access=false"}
	for name, tc := range map[string]struct {
		opened object
		args   []string
		saved  string
		want   string
	}{
		"other thread":       {object{"thread": object{"id": "other"}}, nil, "saved", "opened session other instead of saved"},
		"no thread":          {object{"thread": object{}}, nil, "", "names no thread"},
		"a model approves":   {object{"approvalsReviewer": "auto_review"}, nil, "", "does not leave approvals to the owner"},
		"reviewer unknown":   {object{"approvalsReviewer": nil}, nil, "", "does not leave approvals to the owner"},
		"other sandbox":      {object{}, []string{"-c", "sandbox_mode='read-only'"}, "", "instead of read-only"},
		"no sandbox":         {object{"sandbox": nil}, []string{"-c", "sandbox_mode=read-only"}, "", "instead of read-only"},
		"more folders":       {object{"sandbox": object{"type": "workspaceWrite", "writableRoots": []string{"/own", "/"}}}, wide, "", "may write in /, which was not allowed"},
		"more folders saved": {object{"sandbox": object{"type": "workspaceWrite", "writableRoots": []string{"/own", "/"}}}, wide, "saved", "may write in /, which was not allowed"},
		"fewer folders":      {object{}, wide, "", "may not write in /own"},
		"network":            {object{"sandbox": object{"type": "workspaceWrite", "networkAccess": true}}, []string{"-c", "sandbox_mode=workspace-write", "-c", "sandbox_workspace_write={network_access=false}"}, "", "use the network"},
		"network to read":    {object{"sandbox": object{"type": "readOnly", "networkAccess": true}}, []string{"-c", "sandbox_mode=read-only"}, "", "use the network"},
		"temporary files":    {object{}, []string{"-c", "sandbox_mode=workspace-write", "-c", "sandbox_workspace_write.exclude_slash_tmp=true"}, "", "write in /tmp"},
		"full access":        {object{"sandbox": object{"type": "dangerFullAccess"}}, wide, "saved", `"dangerFullAccess" instead of workspace-write`},
		"other approval":     {object{}, []string{"-c", `approval_policy="never"`}, "", "instead of never"},
		"approval is object": {object{"approvalPolicy": object{"granular": object{}}}, []string{"-a", "never"}, "", "instead of never"},
		"other folder":       {object{"cwd": "/elsewhere"}, nil, "", "another folder: /elsewhere"},
		"unreadable":         {object{"model": 5}, nil, "", "unreadable"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodex()
			c.opened = tc.opened
			d := driver(c, 1)
			defer d.Close()
			s := session()
			s.Args, s.SessionID = tc.args, tc.saved
			err := d.Start(testContext(t), s)
			if !errors.Is(err, chattransport.ErrRefused) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			select {
			case <-c.current().gone:
			default:
				t.Fatal("the process still runs")
			}
			c.mu.Lock()
			c.opened = object{}
			c.mu.Unlock()
			s.Args = nil
			if err := d.Start(testContext(t), s); err != nil {
				t.Fatalf("starting again: %v", err)
			}
			if o := observe(t, d); o.Generation != 1 {
				t.Fatalf("a failed launch used up a generation: %d", o.Generation)
			}
		})
	}
}

func TestSessionOpeningFails(t *testing.T) {
	t.Run("sign-in", func(t *testing.T) {
		c := newCodex()
		c.refuse["thread/start"] = object{"code": -32600, "message": "no", "data": object{"codexErrorInfo": "unauthorized"}}
		d := driver(c, 1)
		defer d.Close()
		wantRefused(t, d.Start(testContext(t), session()), codexrpc.ErrSignIn)
	})
	t.Run("resume refused", func(t *testing.T) {
		c := newCodex()
		c.refuse["thread/resume"] = object{"code": -32600, "message": "no such thread"}
		d := start(t, c)
		err := d.Resume(testContext(t), chattransport.SessionRef{ID: "lost"})
		if !errors.Is(err, chattransport.ErrRefused) || !strings.Contains(err.Error(), "no such thread") {
			t.Fatalf("got %v", err)
		}
		if len(c.sent("thread/start")) != 1 {
			t.Fatal("a new thread was opened instead of the saved one")
		}
		wantRefused(t, d.Send(testContext(t), text("one"), chattransport.Delivery{}), chattransport.ErrNotRunning)
	})
	t.Run("the process ends", func(t *testing.T) {
		c := newCodex()
		c.exit = errors.New("exit status 2: unexpected argument")
		c.CrashAt(sessiontest.StepStart)
		d := driver(c, 1)
		defer d.Close()
		if err := d.Start(testContext(t), session()); err == nil || !strings.Contains(err.Error(), "unexpected argument") {
			t.Fatalf("the reason is missing: %v", err)
		}
	})
	t.Run("closed while it opens", func(t *testing.T) {
		c := newCodex()
		c.silent["thread/start"] = true
		d := driver(c, 1)
		done := make(chan error, 1)
		go func() { done <- d.Start(testContext(t), session()) }()
		eventually(t, "thread/start", func() bool { return len(c.sent("thread/start")) == 1 })
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		wantRefused(t, <-done, chattransport.ErrDriverClosed)
	})
}

// The process belongs to the driver, not to the call that started it.
func TestSessionOutlivesTheContextOfStart(t *testing.T) {
	c := newCodex()
	d := driver(c, 1)
	ctx, cancel := context.WithCancel(context.Background())
	if err := d.Start(ctx, session()); err != nil {
		t.Fatal(err)
	}
	cancel()
	send(t, d, "one")
	if c.life.Err() != nil {
		t.Fatal("the process ended with the context of Start")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if c.life.Err() == nil {
		t.Fatal("the context of the process was never released")
	}
}

// Events that overtake the reply to turn/start belong to the turn too.
func TestSessionEventsBeforeTheReply(t *testing.T) {
	c := newCodex()
	reply := make(chan object)
	c.hold["turn/start"] = reply
	d := start(t, c)
	sent := make(chan error, 1)
	go func() { sent <- d.Send(testContext(t), text("one"), chattransport.Delivery{}) }()
	eventually(t, "turn/start", func() bool { return len(c.sent("turn/start")) == 1 })
	p := c.current()
	id := p.open()
	p.say("early")
	p.complete("completed", nil)
	reply <- object{"result": object{"turn": object{"id": id}}}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	expect(t, d,
		" session | new-thread | synthetic-model",
		"one text_delta | codex-turn-1:message-1 | early",
		"one text | codex-turn-1:message-1 | early",
		"one result | new-thread",
	)
	delete(c.hold, "turn/start")
	send(t, d, "two")
}

// Codex runs turns of its own. They are shown, but only the owner's turn ends
// the owner's turn.
func TestSessionIgnoresTheEndOfOtherTurns(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	other := object{"threadId": "new-thread", "turn": object{"id": "own-idea", "status": "completed"}}
	p.write(object{"method": "turn/completed", "params": other})
	p.write(object{"method": "turn/completed", "params": object{"threadId": "sub-agent", "turn": object{"id": "codex-turn-1", "status": "completed"}}})
	p.event("item/completed", object{"turnId": "own-idea", "item": object{"type": "agentMessage", "id": "m", "text": "by myself"}})
	expect(t, d, " text | own-idea:m | by myself")
	wantRefused(t, d.Send(testContext(t), text("two"), chattransport.Delivery{}), chattransport.ErrTurnBusy)
	p.complete("completed", nil)
	expect(t, d, "one result | new-thread")
}

func TestSessionHowATurnEnds(t *testing.T) {
	for name, tc := range map[string]struct {
		status  string
		failure object
		before  object // an error event
		want    string
	}{
		"completed":         {"completed", nil, nil, "one result | new-thread"},
		"interrupted":       {"interrupted", nil, nil, "one result | new-thread | interrupted | error"},
		"failed":            {"failed", object{"message": "too long"}, nil, "one result | new-thread | Codex turn failed: too long | error"},
		"reason came first": {"failed", nil, object{"message": "too long"}, "one result | new-thread | Codex turn failed: too long | error"},
		"no reason":         {"failed", nil, nil, "one result | new-thread | Codex turn failed: no reason given | error"},
		"sign-in":           {"failed", object{"message": "401", "codexErrorInfo": "unauthorized"}, nil, "one result | new-thread | Codex needs a sign-in: Codex turn failed: 401 | error"},
		"unknown":           {"paused", nil, nil, "one result | new-thread | the turn ended with an unknown status: paused | error"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodex()
			d := startTurn(t, c)
			if tc.before != nil {
				c.current().event("error", object{"willRetry": false, "error": tc.before})
				expect(t, d, "one error | Codex turn failed: too long | error")
			}
			c.current().complete(tc.status, tc.failure)
			expect(t, d, tc.want)
			send(t, d, "two")
		})
	}
}

// A complete answer without turn/completed is no result: the host has to treat
// the message as uncertain.
func TestSessionMissingEndIsNoResult(t *testing.T) {
	c := newCodex()
	c.exit = errors.New("exit status 101: panicked")
	d := startTurn(t, c)
	p := c.current()
	p.say("All done.")
	p.event("error", object{"willRetry": false, "error": object{"message": "stream lost"}})
	p.raw(`{"method":"turn/comp`) // the crash cuts the last line
	p.end()
	expect(t, d,
		"one text_delta | codex-turn-1:message-1 | All done.",
		"one text | codex-turn-1:message-1 | All done.",
		"one error | Codex turn failed: stream lost | error",
		"one exit | Codex exited before completing message one: exit status 101: panicked | error",
	)
	if got := c.Launches(); len(got) != 1 {
		t.Fatalf("something was started again: %q", got)
	}
}

func TestSessionEndsWhenTheThreadIsClosed(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	c.current().write(object{"method": "thread/closed", "params": object{"threadId": "sub-agent"}})
	c.current().say("still here")
	expect(t, d, "one text_delta | codex-turn-1:message-1 | still here", "one text | codex-turn-1:message-1 | still here")
	c.current().write(object{"method": "thread/closed", "params": object{"threadId": "new-thread"}})
	expect(t, d, "one exit | Codex exited before completing message one: exit status 1 | error")
}

// A line that breaks the protocol ends a process that is still alive.
func TestSessionBrokenProtocol(t *testing.T) {
	c := newCodex()
	c.deaf = true
	c.exit = nil
	d := startTurn(t, c)
	c.current().raw("welcome to codex\n")
	o := observe(t, d)
	if o.Event == nil || o.Event.Kind != chattransport.EventExit || !strings.Contains(o.Event.Text, "broke the protocol") {
		t.Fatalf("got %s", show(o))
	}
	select {
	case <-c.current().gone:
	default:
		t.Fatal("the process still runs")
	}
}

// Codex can ask inside a message. Its turn then waits for more words of the owner.
func TestSessionQuestionInAMessage(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	c.current().event("item/completed", object{"item": object{"type": "agentMessage", "id": "q", "text": "Which?\n- tea\n- coffee", "delivery": "async",
		"questions": []any{object{"title": "Which?", "options": []string{"tea", "coffee"}}, object{"title": "Why?", "options": nil}}}})
	for {
		select {
		case o := <-d.Events():
			if len(o.Questions) == 0 {
				continue
			}
			if o.Ask != nil || o.Event == nil || o.Event.Kind != chattransport.EventText || o.Turn != "one" || len(o.Questions) != 2 ||
				o.Questions[0].Text != "Which?" || len(o.Questions[0].Options) != 2 || o.Questions[0].Options[1].Label != "coffee" || len(o.Questions[1].Options) != 0 {
				t.Fatalf("got %+v", o)
			}
			return
		case <-testContext(t).Done():
			t.Fatal("no question")
		}
	}
}

func TestSessionSteer(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	steer := func(id string, turn chattransport.TurnID) error {
		return d.Send(testContext(t), text(id), chattransport.Delivery{Steer: turn})
	}
	if err := steer("more", "one"); err != nil {
		t.Fatal(err)
	}
	want := `{"clientUserMessageId":"more","expectedTurnId":"codex-turn-1","input":[{"text":"text of more","type":"text"}],"threadId":"new-thread"}`
	if got := c.sent("turn/steer"); len(got) != 1 || got[0] != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	wantRefused(t, steer("x", "zero"), chattransport.ErrNotRunning)
	if len(c.sent("turn/steer")) != 1 {
		t.Fatal("an addition to another turn was sent")
	}

	// Codex moved on to another turn, which Marshal has not read yet.
	c.current().open()
	var no *codexrpc.Error
	if err := steer("late", "one"); !errors.Is(err, chattransport.ErrRefused) || !errors.As(err, &no) {
		t.Fatalf("got %v, want Codex's refusal", err)
	}
	if got := c.Received(); !slices.Equal(got, []string{"text of one", "text of more"}) {
		t.Fatalf("received %q", got)
	}

	// Another turn in the reply: it went somewhere, but not where it should.
	reply := make(chan object, 1)
	reply <- object{"result": object{"turnId": "other"}}
	c.mu.Lock()
	c.hold["turn/steer"] = reply
	c.mu.Unlock()
	wantUncertain(t, steer("odd", "one"))

	// Codex dies before it confirms: nobody knows, and nothing is repeated.
	c.mu.Lock()
	delete(c.hold, "turn/steer")
	c.silent["turn/steer"] = true
	c.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- steer("lost", "one") }()
	eventually(t, "the last addition", func() bool { return len(c.sent("turn/steer")) == 4 })
	c.current().end()
	wantUncertain(t, <-done)
	if got := c.sent("turn/steer"); len(got) != 4 || len(c.Launches()) != 1 {
		t.Fatalf("something was repeated: %q", got)
	}
}

func TestSessionInterrupt(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	ctx := testContext(t)
	wantRefused(t, d.Interrupt(ctx, "zero"), chattransport.ErrNotRunning)
	if len(c.sent("turn/interrupt")) != 0 {
		t.Fatal("another turn was interrupted")
	}
	if err := d.Interrupt(ctx, "one"); err != nil {
		t.Fatal(err)
	}
	if got := c.sent("turn/interrupt"); len(got) != 1 || got[0] != `{"threadId":"new-thread","turnId":"codex-turn-1"}` {
		t.Fatalf("got %s", got)
	}
	expect(t, d, "one result | new-thread | interrupted | error")
	wantRefused(t, d.Interrupt(ctx, "one"), chattransport.ErrNotRunning)
	send(t, d, "two")
}

func TestSessionNoAdditionAfterTheInterrupt(t *testing.T) {
	c := newCodex()
	c.silent["turn/interrupt"] = true
	d := startTurn(t, c)
	ctx := testContext(t)
	go func() { _ = d.Interrupt(ctx, "one") }()
	eventually(t, "turn/interrupt", func() bool { return len(c.sent("turn/interrupt")) == 1 })
	wantRefused(t, d.Send(testContext(t), text("more"), chattransport.Delivery{Steer: "one"}), chattransport.ErrNotRunning)
	if len(c.sent("turn/steer")) != 0 {
		t.Fatal("the addition was sent")
	}
}

func TestSessionRefusedInterruptChangesNothing(t *testing.T) {
	c := newCodex()
	c.refuse["turn/interrupt"] = object{"code": -32600, "message": "not now"}
	d := startTurn(t, c)
	answer := c.Ask("c1")
	expect(t, d, "one tool_use | c1 | shell | make check")
	ask := *observe(t, d).Ask
	if err := d.Interrupt(testContext(t), "one"); !errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("got %v", err)
	}
	if err := d.Decide(testContext(t), ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatalf("the request was lost with the refused interrupt: %v", err)
	}
	if got := <-answer; !got.Allow {
		t.Fatal("the yes did not arrive")
	}
}

// Codex refuses the message, so the owner can send the next one.
func TestSessionRefusedMessage(t *testing.T) {
	c := newCodex()
	c.refuse["turn/start"] = object{"code": -32600, "message": "bad", "data": object{"codexErrorInfo": "unauthorized"}}
	d := start(t, c)
	wantRefused(t, d.Send(testContext(t), text("one"), chattransport.Delivery{}), codexrpc.ErrSignIn)
	c.mu.Lock()
	delete(c.refuse, "turn/start")
	c.mu.Unlock()
	send(t, d, "two")
}

// A caller that leaves does not know the outcome. The turn goes on under its
// name. A refusal that comes later is shown, but it is no result: the message
// stays with the owner, and the session is free again.
func TestSessionSenderLeaves(t *testing.T) {
	for name, tc := range map[string]struct {
		reply object
		want  string
		next  error
	}{
		"accepted": {object{"result": object{"turn": object{"id": "codex-turn-1"}}}, "one text | codex-turn-1:m | hi", chattransport.ErrTurnBusy},
		"refused":  {object{"error": object{"code": 1, "message": "busy"}}, "one error | Codex did not take message one: refused: turn/start: Codex refused the request (1): busy | error", nil},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodex()
			reply := make(chan object, 1)
			c.hold["turn/start"] = reply
			d := start(t, c)
			expect(t, d, " session | new-thread | synthetic-model")
			ctx, cancel := context.WithCancel(context.Background())
			sent := make(chan error, 1)
			go func() { sent <- d.Send(ctx, text("one"), chattransport.Delivery{}) }()
			eventually(t, "turn/start", func() bool { return len(c.sent("turn/start")) == 1 })
			cancel()
			wantUncertain(t, <-sent)
			reply <- tc.reply
			if tc.next != nil {
				c.current().event("item/completed", object{"turnId": "codex-turn-1", "item": object{"type": "agentMessage", "id": "m", "text": "hi"}})
			}
			expect(t, d, tc.want)
			c.mu.Lock()
			delete(c.hold, "turn/start")
			c.mu.Unlock()
			if err := d.Send(testContext(t), text("two"), chattransport.Delivery{}); !errors.Is(err, tc.next) {
				t.Fatalf("the next message: %v, want %v", err, tc.next)
			}
		})
	}
}

// Two processes never continue one thread.
func TestSessionResumeWaitsForTheOldProcess(t *testing.T) {
	c := newCodex()
	c.stubborn = true
	d := start(t, c)
	old := c.current()
	c.mu.Lock()
	c.stubborn = false
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := d.Resume(ctx, chattransport.SessionRef{ID: "saved"}); !errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("got %v", err)
	}
	if got := c.Launches(); len(got) != 1 {
		t.Fatalf("a second process was started beside the first: %q", got)
	}
	old.end()
	if err := d.Resume(testContext(t), chattransport.SessionRef{ID: "saved"}); err != nil {
		t.Fatal(err)
	}
}

// reports sends a limit report without a thread, as Codex does.
func (p *codexProcess) reports(limits object) {
	p.write(object{"method": "account/rateLimits/updated", "params": object{"rateLimits": limits}})
}

// limitsAfter returns the limits once everything said so far has been read.
func limitsAfter(t *testing.T, d *codexrpc.Session, p *codexProcess) usage.Quota {
	t.Helper()
	p.event("error", object{"willRetry": true, "error": object{"message": "mark"}})
	for {
		if o := observe(t, d); o.Event != nil && strings.HasSuffix(o.Event.Text, "mark") {
			break
		}
	}
	q, err := d.Limits(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func wantWindows(t *testing.T, q usage.Quota, want ...string) {
	t.Helper()
	var got []string
	for _, w := range q.Windows {
		got = append(got, fmt.Sprintf("%s %v%% until %d", w.Label, w.LeftPercent, w.ResetsAt.Unix()))
		if !w.Known() || w.ObservedAt.IsZero() {
			t.Errorf("the window %+v has no date or reset", w)
		}
	}
	if !slices.Equal(got, want) || q.Known != (len(want) > 0) {
		t.Fatalf("known %v\ngot  %q\nwant %q", q.Known, got, want)
	}
}

func wantUnknown(t *testing.T, q usage.Quota) {
	t.Helper()
	wantWindows(t, q)
	if q.Provider != "codex" || q.Reason != usage.ReasonNotReported || q.Plan != "" || !q.AsOf.IsZero() {
		t.Fatalf("unknown limits read %+v", q)
	}
}

func TestSessionLimitsMergeSparseUpdates(t *testing.T) {
	c := newCodex()
	d := driver(c, 1)
	_, err := d.Limits(testContext(t))
	wantRefused(t, err, chattransport.ErrNotRunning)
	d = startTurn(t, c)
	p := c.current()
	wantUnknown(t, limitsAfter(t, d, p))

	soon, late := time.Now().Add(time.Hour).Unix(), time.Now().Add(48*time.Hour).Unix()
	short := func(used any) object { return object{"usedPercent": used, "windowDurationMins": 300, "resetsAt": soon} }
	week := func(used any) object {
		return object{"usedPercent": used, "windowDurationMins": 10080, "resetsAt": late}
	}
	fiveHours := func(left int) string { return fmt.Sprintf("5h %d%% until %d", left, soon) }
	weekly := func(left int) string { return fmt.Sprintf("wk %d%% until %d", left, late) }
	p.reports(object{"limitId": "codex", "limitName": nil, "normalModelSlug": nil, "primary": short(20), "secondary": week(40),
		"credits": object{"hasCredits": false}, "planType": "team", "rateLimitReachedType": nil})
	q := limitsAfter(t, d, p)
	wantWindows(t, q, fiveHours(80), weekly(60))
	if q.Plan != "Team" || q.PlanAsOf.IsZero() || q.AsOf.IsZero() || q.Reason != "" || q.Stale || q.ResetCredits != nil || q.UsageAllowed != nil {
		t.Fatalf("got %+v", q)
	}

	for _, step := range []struct {
		name   string
		update object
		want   []string
	}{
		{"one window", object{"limitId": "codex", "primary": short(25), "secondary": nil, "planType": nil}, []string{fiveHours(75), weekly(60)}},
		{"no name", object{"secondary": week(41)}, []string{fiveHours(75), weekly(59)}},
		{"only the figure", object{"primary": object{"usedPercent": 30, "windowDurationMins": nil, "resetsAt": nil}}, []string{fiveHours(70), weekly(59)}},
		{"the week in the first place", object{"primary": week(45)}, []string{fiveHours(70), weekly(55)}},
		{"only the figure of that place", object{"primary": object{"usedPercent": 46}}, []string{fiveHours(70), weekly(54)}},
		{"back again", object{"primary": short(30), "secondary": week(45)}, []string{fiveHours(70), weekly(55)}},
		{"nothing", object{}, []string{fiveHours(70), weekly(55)}},
		{"no figure", object{"primary": short(nil)}, []string{fiveHours(70), weekly(55)}},
		{"impossible figure", object{"primary": short(101), "secondary": week(-1)}, []string{fiveHours(70), weekly(55)}},
		{"unreadable", object{"primary": short("40"), "secondary": week(50)}, []string{fiveHours(70), weekly(55)}},
		{"a period that has not begun", object{"primary": object{"usedPercent": 0, "windowDurationMins": 300, "resetsAt": time.Now().Add(5 * time.Hour).Unix()}}, []string{fiveHours(70), weekly(55)}},
		{"a new window without its reset", object{"limitId": "codex_new", "primary": object{"usedPercent": 1, "windowDurationMins": 300}}, []string{fiveHours(70), weekly(55)}},
		{"a name that is no name", object{"limitId": "someone@example.com", "primary": short(1)}, []string{fiveHours(70), weekly(55), "Other Codex limit · " + fiveHours(99)}},
	} {
		p.reports(step.update)
		q := limitsAfter(t, d, p)
		t.Log(step.name)
		wantWindows(t, q, step.want...)
		if q.Plan != "Team" {
			t.Fatalf("the plan became %q", q.Plan)
		}
	}

	// The limit of one model stays apart from the main one.
	p.reports(object{"limitId": "codex_other", "limitName": "private text", "normalModelSlug": "some-model", "primary": short(99)})
	p.reports(object{"limitId": "codex_other", "primary": short(100)})
	q = limitsAfter(t, d, p)
	wantWindows(t, q, fiveHours(70), weekly(55), "Other Codex limit · "+fiveHours(99), "Other Codex limit · "+fiveHours(0))
	if w := q.Windows[3]; w.LimitID != "codex_other" || w.LimitModel != "some-model" {
		t.Fatalf("got %+v", w)
	}
	if w, ok := q.Binding(); !ok || w.Duration != 7*24*time.Hour {
		t.Fatalf("the limit of one model binds the account: %+v", w)
	}

	// The updates come by themselves. The session asks for nothing, so it can
	// never read sooner than the five minutes between two polls allow.
	if got := c.sent("account/rateLimits/read"); len(got) != 0 {
		t.Fatalf("the session read the limits itself %d times", len(got))
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = d.Limits(testContext(t))
	wantRefused(t, err, chattransport.ErrDriverClosed)
}

func TestSessionIgnoresLimitsOfAnotherAccount(t *testing.T) {
	report := func(used int) object {
		return object{"limitId": "codex", "planType": "team", "primary": object{
			"usedPercent": used, "windowDurationMins": 300, "resetsAt": time.Now().Add(time.Hour).Unix()}}
	}
	account := func(p *codexProcess, params object) { p.write(object{"method": "account/updated", "params": params}) }
	left := func(t *testing.T, q usage.Quota, want float64) {
		t.Helper()
		if len(q.Windows) != 1 || q.Windows[0].LeftPercent != want {
			t.Fatalf("got %+v, want %v%% left", q, want)
		}
	}
	for name, change := range map[string]object{
		"login or switch": {"authMode": "chatgpt", "planType": "plus", "reason": nil},
		"logout":          {"authMode": nil, "planType": nil},
		"unknown reason":  {"authMode": "chatgpt", "reason": "somethingNew"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodex()
			d := startTurn(t, c)
			p := c.current()
			p.reports(report(10))
			account(p, object{"authMode": "chatgpt", "planType": "team", "reason": "workspaceRoutingReady"})
			left(t, limitsAfter(t, d, p), 90)

			account(p, change)
			q := limitsAfter(t, d, p)
			wantUnknown(t, q)
			if q.Err == "" {
				t.Fatal("nothing says why the limits are unknown")
			}
			p.reports(report(70))
			account(p, object{"authMode": "chatgpt", "reason": "workspaceRoutingReady"})
			p.reports(report(71))
			wantUnknown(t, limitsAfter(t, d, p))

			// A new process begins with the sign-in of its own start.
			if err := d.Resume(testContext(t), chattransport.SessionRef{ID: "saved"}); err != nil {
				t.Fatal(err)
			}
			p = c.current()
			wantUnknown(t, limitsAfter(t, d, p))
			p.reports(report(30))
			left(t, limitsAfter(t, d, p), 70)
		})
	}
}

const childEnv = "MARSHAL_TEST_SYNTHETIC_CODEX"

// The test binary is also a small Codex for TestSessionWithARealProcess.
func init() {
	how := os.Getenv(childEnv)
	if how == "" {
		return
	}
	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		var m struct {
			ID     int
			Method string
		}
		_ = json.Unmarshal(lines.Bytes(), &m)
		switch m.Method {
		case "initialize":
			fmt.Printf(`{"id":%d,"result":{}}`+"\n", m.ID)
		case "thread/start":
			dir, _ := json.Marshal(os.Getenv("SYNTHETIC_DIR"))
			fmt.Printf(`{"id":%d,"result":{"thread":{"id":"t"},"cwd":%s,"approvalsReviewer":"user"}}`+"\n", m.ID, dir)
		case "turn/start":
			fmt.Printf(`{"id":%d,"result":{"turn":{"id":"u"}}}`+"\n", m.ID)
			fmt.Println(`{"method":"item/completed","params":{"threadId":"t","turnId":"u","item":{"type":"agentMessage","id":"m","text":"hello"}}}`)
			if how == "crash" {
				fmt.Fprintln(os.Stderr, "synthetic failure")
				os.Exit(7)
			}
			fmt.Println(`{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u","status":"completed"}}}`)
		}
	}
	if how == "hang" {
		select {}
	}
	os.Exit(0)
}

// The same with a process of its own, started as the product starts one.
func TestSessionWithARealProcess(t *testing.T) {
	for how, want := range map[string]string{
		"works": "one result | t",
		"hang":  "one result | t",
		"crash": "one exit | Codex exited before completing message one: exit status 7: synthetic failure | error",
	} {
		t.Run(how, func(t *testing.T) {
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			d := codexrpc.NewSession(codexrpc.Options{}, chattransport.DriverOptions{})
			defer d.Close()
			err = d.Start(testContext(t), chattransport.Session{Binary: binary, Dir: dir, Env: append(os.Environ(), childEnv+"="+how, "SYNTHETIC_DIR="+dir)})
			if err != nil {
				t.Fatal(err)
			}
			send(t, d, "one")
			expect(t, d, " session | t", "one text | u:m | hello", want)
			if err := d.Close(); err != nil {
				t.Fatalf("the process did not end: %v", err)
			}
		})
	}
}

// A stop that comes before Codex has begun to compact ends it when it begins.
func TestStopBeforeACompactBegins(t *testing.T) {
	c := newCodex()
	c.preset = map[string]func(object) object{"thread/compact/start": always(object{})}
	d := start(t, c)
	if err := d.Send(testContext(t), command("one", "/compact"), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	if err := d.Interrupt(testContext(t), "one"); err != nil {
		t.Fatal(err)
	}
	if n := len(c.sent("turn/interrupt")); n != 0 {
		t.Fatalf("%d stops without a name", n)
	}
	p := c.current()
	id := p.open()
	p.write(object{"method": "turn/started", "params": object{"threadId": "new-thread", "turn": object{"id": id}}})
	expect(t, d, " session | new-thread | synthetic-model", "one result | new-thread | interrupted | error")
	if got := c.sent("turn/interrupt"); len(got) != 1 || !strings.Contains(got[0], id) {
		t.Fatalf("sent %s", got)
	}
	send(t, d, "two")
}

// Codex can stay silent about a message. The conversation goes on, and a turn
// that begins after all still belongs to its message.
func TestSilentCodexDoesNotKeepTheConversationBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCodex()
		c.silent["turn/start"] = true
		d := driver(c, 1)
		defer d.Close()
		ctx := context.Background()
		if err := d.Start(ctx, session()); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"one", "two"} {
			err := d.Send(ctx, text(id), chattransport.Delivery{})
			wantUncertain(t, err)
			if !strings.Contains(err.Error(), "did not say within 1m0s") {
				t.Fatal(err)
			}
		}
		p := c.current()
		p.write(object{"method": "turn/started", "params": object{"threadId": "new-thread", "turn": object{"id": p.open()}}})
		p.complete("completed", nil)
		expect(t, d, " session | new-thread | synthetic-model", "two result | new-thread")
	})
}

// An addition is read by the model of the running turn, whatever was chosen
// meanwhile.
func TestPictureForTheRunningModel(t *testing.T) {
	c := newCodex()
	d, p, _ := told(t, c)
	picture := []chattransport.Attachment{{MediaType: "image/png", Data: []byte("x")}}
	blind := modelEntry("model-b", "medium")
	blind["displayName"], blind["inputModalities"] = "Blind", []string{"text"}
	p.tells(askModels, always(object{"data": []object{modelEntry("model-a", "low"), blind}}))
	p.write(object{"method": "account/updated", "params": object{"reason": "workspaceRoutingReady"}})
	factsUntil(t, d, "the new list", func(f chattransport.Facts) bool {
		return slices.ContainsFunc(f.Model.List, func(m chattransport.ModelOption) bool { return m.Name == "Blind" })
	})
	send(t, d, "one")
	if err := chattransport.Configure(testContext(t), d, chattransport.Choice{Option: chattransport.OptionModel, Value: "model-b"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Send(testContext(t), text("two"), chattransport.Delivery{Steer: "one", Attachments: picture}); err != nil {
		t.Fatalf("the running model sees: %v", err)
	}
	p.complete("completed", nil)
	for o := observe(t, d); o.Event.Kind != chattransport.EventResult; o = observe(t, d) {
	}
	if err := d.Send(testContext(t), text("three"), chattransport.Delivery{Attachments: picture}); !errors.Is(err, chattransport.ErrUnsupported) {
		t.Fatalf("the next message is read by the blind one: %v", err)
	}
}
