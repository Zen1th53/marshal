package chattransport_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
)

// Lines of testdata/synthetic_claude_session.jsonl. The file was written by
// hand after the stream-json format; it is not a recording.
const (
	lineInit = iota
	lineMessageStart
	lineDelta
	lineText
	lineToolUse
	lineToolResult
	lineResult
	lineCount
)

func fixture(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("testdata/synthetic_claude_session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != lineCount {
		t.Fatalf("fixture has %d lines, want %d", len(lines), lineCount)
	}
	return lines
}

// scriptedClaude is a Runner whose processes follow the test's script. It is
// also the provider side of the conformance suite.
type scriptedClaude struct {
	lines      []string
	generation uint64
	driver     *chattransport.ClaudeSession

	mu       sync.Mutex
	crash    map[sessiontest.Step]bool
	launches []string
	received []string
	late     string
	tokens   int64 // totals of the session, as the result lines give them
	modelMs  int64
	proc     *scriptedProcess
	block    chan struct{} // when set, stdin writes wait for it or the end
	stubborn bool          // new processes ignore being killed
	version  string
	requests []scriptedRequest // control requests nobody answered yet
	answers  func(scriptedRequest) (reply string, ok bool)
	inputs   []string // every line that was written
}

// scriptedRequest is a control request as the provider got it.
type scriptedRequest struct {
	ID   string
	Kind string
	Body map[string]any
	proc *scriptedProcess
}

func (q scriptedRequest) answer(reply string) {
	_, _ = fmt.Fprintf(q.proc.in, `{"type":"control_response","response":{"subtype":"success","request_id":%q,"response":%s}}`+"\n", q.ID, reply)
}

func (q scriptedRequest) refuse(text string) {
	_, _ = fmt.Fprintf(q.proc.in, `{"type":"control_response","response":{"subtype":"error","request_id":%q,"error":%q}}`+"\n", q.ID, text)
}

// request waits for an unanswered control request of a kind and takes it.
func (r *scriptedClaude) request(kind string) scriptedRequest {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		i := slices.IndexFunc(r.requests, func(q scriptedRequest) bool { return q.Kind == kind && q.proc == r.proc })
		if i >= 0 {
			q := r.requests[i]
			r.requests = slices.Delete(r.requests, i, i+1)
			r.mu.Unlock()
			return q
		}
		r.mu.Unlock()
	}
	panic("no control request " + kind)
}

// scriptedAnswers are the requests the provider agrees to by itself.
func scriptedAnswers(q scriptedRequest) (string, bool) {
	switch q.Kind {
	case "set_model", "apply_flag_settings", "set_permission_mode":
		return "{}", true
	case "interrupt":
		return `{"still_queued":[]}`, true
	}
	return "", false
}

// Report answers the first questions of the driver. Claude tells its present
// model apart from the list, and the context only when it is asked.
func (r *scriptedClaude) Report(f chattransport.Facts) {
	if f.Context.Used != nil {
		r.request("get_context_usage").answer(fmt.Sprintf(`{"totalTokens":%d,"rawMaxTokens":%d}`, *f.Context.Used, *f.Context.Size))
		return
	}
	greeting := r.request("initialize")
	r.sayModel(f.Model.Current)
	type model struct {
		Value  string   `json:"value"`
		Name   string   `json:"displayName"`
		Levels []string `json:"supportedEffortLevels"`
	}
	var models []model
	for _, m := range f.Model.List {
		models = append(models, model{m.ID, m.Name, f.Level.List})
	}
	list, _ := json.Marshal(models)
	greeting.answer(fmt.Sprintf(`{"commands":[],"models":%s,"claude_code_version":"2.1.354"}`, list))
}

func modelLine(model string) string {
	return fmt.Sprintf(`{"type":"system","subtype":"init","session_id":"synthetic-session","model":%q}`+"\n", model)
}

func (r *scriptedClaude) sayModel(model string) {
	_, _ = io.WriteString(r.current().in, modelLine(model))
}

func (r *scriptedClaude) LateFacts(f chattransport.Facts) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.late = modelLine(f.Model.Current)
}

// TakeBack ends the tool call whose request waits, as Claude does after a stop.
func (r *scriptedClaude) TakeBack() {
	r.play(sessiontest.StepAsk, "call-1", lineToolResult)
}

func newScriptedClaude(t *testing.T, generation uint64) *scriptedClaude {
	r := &scriptedClaude{lines: fixture(t), generation: generation, crash: map[sessiontest.Step]bool{}, answers: scriptedAnswers, version: "2.1.354 (Claude Code)"}
	r.driver = chattransport.NewClaudeSession(chattransport.DriverOptions{Runner: r, Generation: generation})
	t.Cleanup(func() {
		if p := r.current(); p != nil {
			p.end("")
		}
	})
	return r
}

func (r *scriptedClaude) Output(context.Context, string, ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return []byte(r.version), nil
}

func (r *scriptedClaude) Start(_ context.Context, _, _ string, args, _ []string) (chattransport.Process, error) {
	session := ""
	if i := slices.Index(args, "--resume"); i >= 0 {
		session = args[i+1]
	}
	p := &scriptedProcess{runner: r, gone: make(chan struct{})}
	p.out, p.in = io.Pipe()
	r.mu.Lock()
	p.stubborn = r.stubborn
	step := sessiontest.StepStart
	if len(r.launches) > 0 {
		step = sessiontest.StepResume
	}
	r.launches = append(r.launches, session)
	r.proc = p
	r.mu.Unlock()
	if r.crashes(step) {
		p.end("")
	}
	return p, nil
}

func (r *scriptedClaude) current() *scriptedProcess {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.proc
}

func (r *scriptedClaude) crashes(step sessiontest.Step) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	hit := r.crash[step]
	delete(r.crash, step)
	return hit
}

func (r *scriptedClaude) line(n int, text string) string {
	quoted, _ := json.Marshal(text)
	inner := string(quoted[1 : len(quoted)-1])
	return strings.NewReplacer("SYNTHETIC_TEXT", inner, "SYNTHETIC_CALL", inner).Replace(r.lines[n]) + "\n"
}

// play runs one output step of the present process.
func (r *scriptedClaude) play(step sessiontest.Step, text string, lines ...int) {
	p := r.current()
	if r.crashes(step) {
		p.end("")
		return
	}
	for _, n := range lines {
		_, _ = io.WriteString(p.in, r.line(n, text))
	}
}

func (r *scriptedClaude) CrashAt(step sessiontest.Step) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.crash[step] = true
}

func (r *scriptedClaude) Say(text string) {
	r.play(sessiontest.StepOutput, text, lineMessageStart, lineDelta, lineText)
}

// resultLine is a synthetic result with totals of the whole session. Its usage
// field has the count of the main conversation alone.
func resultLine(session string, tokens, modelMs int64) string {
	return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"result":"","session_id":%q,"duration_api_ms":%d,"usage":{"output_tokens":1},"modelUsage":{"synthetic-model":{"outputTokens":%d},"synthetic-helper":{"outputTokens":5}}}`+"\n",
		session, modelMs, tokens-5)
}

func (r *scriptedClaude) FinishUsing(outputTokens, modelMs int64) {
	r.mu.Lock()
	r.tokens += outputTokens
	r.modelMs += modelMs
	line, p := resultLine("synthetic-session", r.tokens, r.modelMs), r.proc
	r.mu.Unlock()
	_, _ = io.WriteString(p.in, line)
}

func (r *scriptedClaude) Finish() { r.play(sessiontest.StepResult, "", lineResult) }

// ask is the permission tool's side of a request. It runs apart from the
// output stream, as in the product.
func (r *scriptedClaude) ask(call string) <-chan chattransport.Decision {
	r.mu.Lock()
	asker, p := r.driver.Asker(r.generation+uint64(len(r.launches))-1), r.proc
	r.mu.Unlock()
	answer := make(chan chattransport.Decision, 1)
	go func() {
		d, err := asker.Ask(context.Background(), chattransport.PermissionAsk{ID: call, ToolName: "Bash", Input: json.RawMessage(`{"command":"make check"}`)})
		if err != nil {
			return
		}
		if r.crashes(sessiontest.StepDecide) {
			p.end("")
		}
		answer <- d
	}()
	return answer
}

func (r *scriptedClaude) Ask(call string) <-chan chattransport.Decision {
	if r.crashes(sessiontest.StepAsk) {
		r.current().end("")
		return make(chan chattransport.Decision)
	}
	// The request is under way before its tool call is in the output.
	answer := r.ask(call)
	r.play(sessiontest.StepAsk, call, lineToolUse)
	return answer
}

func (r *scriptedClaude) Late(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.late = r.line(lineText, text) + r.line(lineResult, "")
}

func (r *scriptedClaude) Launches() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.launches)
}

func (r *scriptedClaude) Received() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.received)
}

type scriptedProcess struct {
	runner   *scriptedClaude
	out      *io.PipeReader
	in       *io.PipeWriter
	once     sync.Once
	gone     chan struct{}
	reaped   atomic.Bool
	stubborn bool
}

func (p *scriptedProcess) Stdin() io.WriteCloser { return scriptedStdin{p} }
func (p *scriptedProcess) Stdout() io.Reader     { return p.out }
func (p *scriptedProcess) Wait() error {
	<-p.gone
	p.reaped.Store(true)
	return errors.New("exit status 1")
}

func (p *scriptedProcess) Kill() error {
	if p.stubborn {
		return nil
	}
	p.runner.mu.Lock()
	late := p.runner.late
	p.runner.late = ""
	p.runner.mu.Unlock()
	p.end(late)
	return nil
}

// end lets the process write its last words and then ends it.
func (p *scriptedProcess) end(last string) {
	p.once.Do(func() {
		go func() {
			_, _ = io.WriteString(p.in, last)
			_ = p.in.Close()
			close(p.gone)
		}()
	})
}

type scriptedStdin struct{ p *scriptedProcess }

func (s scriptedStdin) Close() error { return nil }
func (s scriptedStdin) Write(b []byte) (int, error) {
	r := s.p.runner
	r.mu.Lock()
	block := r.block
	r.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-s.p.gone:
			return 0, io.ErrClosedPipe
		}
	}
	var control struct {
		Type    string
		ID      string `json:"request_id"`
		Request map[string]any
	}
	if err := json.Unmarshal(b, &control); err != nil {
		return 0, err
	}
	if control.Type != "user" {
		select {
		case <-s.p.gone:
			return 0, io.ErrClosedPipe
		default:
		}
		if control.Type == "control_request" {
			kind, _ := control.Request["subtype"].(string)
			q := scriptedRequest{ID: control.ID, Kind: kind, Body: control.Request, proc: s.p}
			r.mu.Lock()
			answers := r.answers
			reply, ok := answers(q)
			if !ok {
				r.requests = append(r.requests, q)
			}
			r.mu.Unlock()
			if ok {
				go q.answer(reply)
			}
		}
		r.mu.Lock()
		r.inputs = append(r.inputs, string(b))
		r.mu.Unlock()
		return len(b), nil
	}
	if r.crashes(sessiontest.StepSend) {
		s.p.end("")
		return 0, io.ErrClosedPipe
	}
	select {
	case <-s.p.gone:
		return 0, io.ErrClosedPipe
	default:
	}
	var line struct {
		Message struct {
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(b, &line); err != nil {
		return 0, err
	}
	r.mu.Lock()
	r.inputs = append(r.inputs, string(b))
	r.received = append(r.received, line.Message.Content[len(line.Message.Content)-1].Text)
	r.mu.Unlock()
	if r.crashes(sessiontest.StepReceived) {
		s.p.end("")
	}
	return len(b), nil
}

func launchSession() chattransport.Session { return chattransport.Session{Binary: "claude", Dir: "/p"} }

func TestClaudeSessionConforms(t *testing.T) {
	sessiontest.Run(t, func(t *testing.T, generation uint64) sessiontest.Subject {
		r := newScriptedClaude(t, generation)
		return sessiontest.Subject{Driver: r.driver, Session: launchSession(), Control: r}
	})
}

func startScripted(t *testing.T) *scriptedClaude {
	t.Helper()
	r := newScriptedClaude(t, 1)
	t.Cleanup(func() { _ = r.driver.Close() })
	if err := r.driver.Start(context.Background(), launchSession()); err != nil {
		t.Fatal(err)
	}
	return r
}

func observe(t *testing.T, d chattransport.SessionDriver) chattransport.Observation {
	t.Helper()
	select {
	case o, ok := <-d.Events():
		if !ok {
			t.Fatal("the stream closed")
		}
		return o
	case <-time.After(10 * time.Second):
		t.Fatal("no observation")
	}
	return chattransport.Observation{}
}

func turn(id string) chattransport.Turn { return chattransport.Turn{ID: id, Text: "text of " + id} }

// The whole synthetic conversation comes through unchanged and in order.
func TestClaudeSessionKeepsTheStream(t *testing.T) {
	r := startScripted(t)
	if err := r.driver.Send(context.Background(), turn("turn-1"), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	go func() {
		for n := range lineCount {
			_, _ = io.WriteString(r.current().in, r.line(n, "x"))
		}
	}()
	want := []chattransport.Event{
		{Kind: chattransport.EventSession, SessionID: "synthetic-session", Model: "synthetic-model"},
		{Kind: chattransport.EventTextDelta, MessageID: "synthetic-message", Text: "x"},
		{Kind: chattransport.EventText, MessageID: "synthetic-message", Text: "x"},
		{Kind: chattransport.EventToolUse, MessageID: "synthetic-message", ToolID: "x", ToolName: "Bash", ToolInput: "make check"},
		{Kind: chattransport.EventToolResult, ToolID: "x", Text: "ok"},
		{Kind: chattransport.EventResult, SessionID: "synthetic-session"},
	}
	for i, w := range want {
		w.TurnID = "turn-1"
		o := observe(t, r.driver)
		if o.Event == nil || *o.Event != w || o.Turn != "turn-1" || o.Generation != 1 || o.Call != w.ToolID {
			t.Fatalf("observation %d\n got %+v %+v\nwant %+v", i, o, o.Event, w)
		}
		if o.At.IsZero() {
			t.Fatalf("observation %d has no time", i)
		}
	}
}

// The request can overtake its tool call, because the two arrive on different
// ways. It is shown after the call.
func TestClaudeSessionHoldsARequestForItsToolCall(t *testing.T) {
	r := startScripted(t)
	if err := r.driver.Send(context.Background(), turn("turn-1"), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	r.ask("call-1")
	time.Sleep(100 * time.Millisecond) // the request is there first
	r.play(sessiontest.StepAsk, "call-1", lineToolUse)
	if o := observe(t, r.driver); o.Event == nil || o.Event.Kind != chattransport.EventToolUse {
		t.Fatalf("first %+v", o)
	}
	if o := observe(t, r.driver); o.Ask == nil || o.Call != "call-1" {
		t.Fatalf("second %+v", o)
	}
}

// backlog writes more output than the driver's stream holds, so what follows
// stays unseen by the driver until the test reads.
func backlog(r *scriptedClaude) {
	for range 260 { // two events each
		r.Say("x")
	}
}

// The driver learns late that its process ended. A message sent before that
// must not start a new process.
func TestClaudeSessionNeverStartsAProcessForAMessage(t *testing.T) {
	r := startScripted(t)
	backlog(r)
	p := r.current()
	p.end("")
	for deadline := time.Now().Add(10 * time.Second); !p.reaped.Load(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the process was not reaped")
		}
	}
	time.Sleep(50 * time.Millisecond) // the transport notes the end
	err := r.driver.Send(context.Background(), turn("turn-1"), chattransport.Delivery{})
	if !errors.Is(err, chattransport.ErrRefused) || !errors.Is(err, chattransport.ErrNotRunning) {
		t.Fatalf("send to an ended process: %v", err)
	}
	if got := r.Launches(); len(got) != 1 {
		t.Fatalf("processes %q", got)
	}
}

// The old process's result is read only after the new process has a turn.
func TestClaudeSessionLateResultLeavesTheNewTurn(t *testing.T) {
	r := startScripted(t)
	if err := r.driver.Send(context.Background(), turn("turn-1"), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	backlog(r)
	r.Late("late")
	if err := r.driver.Resume(context.Background(), chattransport.SessionRef{ID: "session-b"}); err != nil {
		t.Fatal(err)
	}
	if err := r.driver.Send(context.Background(), turn("turn-2"), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	results := 0
	for {
		o := observe(t, r.driver)
		want := chattransport.TurnID("turn-1")
		if results > 0 {
			want = "" // the exit comes after the turn has ended
		}
		if o.Generation != 1 || o.Turn != want {
			t.Fatalf("late observation %+v %+v", o, o.Event)
		}
		if o.Event.Kind == chattransport.EventResult {
			results++
		}
		if o.Event.Kind == chattransport.EventExit {
			break
		}
	}
	if results != 1 {
		t.Fatalf("%d late results", results)
	}
	if err := r.driver.Send(context.Background(), turn("turn-3"), chattransport.Delivery{}); !errors.Is(err, chattransport.ErrTurnBusy) {
		t.Fatalf("the late result ended the new turn: %v", err)
	}
}

// A request whose tool call never appears in the output is still shown.
func TestClaudeSessionShowsARequestWithoutItsToolCall(t *testing.T) {
	r := startScripted(t)
	if err := r.driver.Send(context.Background(), turn("turn-1"), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	answer := r.ask("input:0011")
	o := observe(t, r.driver)
	if o.Ask == nil || o.Call != "" || o.Turn != "turn-1" || o.Ask.Provider != "claude" || o.Ask.Summary != "make check" {
		t.Fatalf("observation %+v %+v", o, o.Ask)
	}
	select {
	case d := <-answer:
		t.Fatalf("the wait answered the request: %+v", d)
	case <-time.After(50 * time.Millisecond):
	}
}

// The permission tool polls. A poll that ends keeps the request, an answer
// between two polls is kept too, and the request is shown once.
func TestClaudeSessionKeepsARequestBetweenPolls(t *testing.T) {
	r := startScripted(t)
	ask := chattransport.PermissionAsk{ID: "call-1", ToolName: "Bash"}
	poll, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := r.driver.Asker(1).Ask(poll, ask); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first poll: %v", err)
	}
	shown := observe(t, r.driver)
	if shown.Ask == nil {
		t.Fatalf("observation %+v", shown)
	}
	if err := r.driver.Decide(context.Background(), *shown.Ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if d, err := r.driver.Asker(1).Ask(context.Background(), ask); err != nil || !d.Allow {
		t.Fatalf("second poll: %+v %v", d, err)
	}
	select {
	case o := <-r.driver.Events():
		t.Fatalf("shown twice: %+v", o)
	case <-time.After(50 * time.Millisecond):
	}
}

// The permission tool of a replaced process cannot ask in the name of the new
// one.
func TestClaudeSessionRefusesARequestOfAnOldProcess(t *testing.T) {
	r := startScripted(t)
	if err := r.driver.Resume(context.Background(), chattransport.SessionRef{ID: "session-b"}); err != nil {
		t.Fatal(err)
	}
	_, err := r.driver.Asker(1).Ask(context.Background(), chattransport.PermissionAsk{ID: "call-1", ToolName: "Bash"})
	if !errors.Is(err, chattransport.ErrRefused) || !errors.Is(err, chattransport.ErrNotPending) {
		t.Fatalf("old process: %v", err)
	}
}

// A provider that stops reading cannot hold the caller, and the message is
// uncertain rather than refused. Close still ends everything.
func TestClaudeSessionSendGivesUpOnABlockedProvider(t *testing.T) {
	r := startScripted(t)
	r.mu.Lock()
	r.block = make(chan struct{})
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := r.driver.Send(ctx, turn("turn-1"), chattransport.Delivery{})
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("blocked send: %v", err)
	}
	if err := r.driver.Send(context.Background(), turn("turn-2"), chattransport.Delivery{}); !errors.Is(err, chattransport.ErrTurnBusy) {
		t.Fatalf("the uncertain turn was forgotten: %v", err)
	}
	if err := r.driver.Close(); err != nil {
		t.Fatal(err)
	}
}

// Two processes never continue one session: while the old one is alive, Resume
// starts nothing. It works once the old one is gone.
func TestClaudeSessionResumeWaitsForTheOldProcess(t *testing.T) {
	r := newScriptedClaude(t, 1)
	t.Cleanup(func() { _ = r.driver.Close() })
	r.stubborn = true
	if err := r.driver.Start(context.Background(), launchSession()); err != nil {
		t.Fatal(err)
	}
	old := r.current()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := r.driver.Resume(ctx, chattransport.SessionRef{ID: "session-b"})
	if !errors.Is(err, chattransport.ErrRefused) || len(r.Launches()) != 1 {
		t.Fatalf("resume beside a living process: %v, processes %q", err, r.Launches())
	}
	if err := r.driver.Send(context.Background(), turn("turn-1"), chattransport.Delivery{}); !errors.Is(err, chattransport.ErrNotRunning) {
		t.Fatalf("send to a process being replaced: %v", err)
	}
	old.end("")
	if err := r.driver.Resume(context.Background(), chattransport.SessionRef{ID: "session-b"}); err != nil {
		t.Fatal(err)
	}
	if got := r.Launches(); !slices.Equal(got, []string{"", "session-b"}) {
		t.Fatalf("processes %q", got)
	}
	r.current().end("") // it ignores being killed; let Close finish
}

// An installation that does not qualify starts nothing and can be tried again.
func TestClaudeSessionStartCanBeRetriedAfterARefusal(t *testing.T) {
	r := newScriptedClaude(t, 1)
	t.Cleanup(func() { _ = r.driver.Close() })
	r.version = "1.0.99 (Claude Code)"
	err := r.driver.Start(context.Background(), launchSession())
	if !errors.Is(err, chattransport.ErrUnqualified) || !errors.Is(err, chattransport.ErrRefused) || len(r.Launches()) != 0 {
		t.Fatalf("old version: %v, processes %q", err, r.Launches())
	}
	r.mu.Lock()
	r.version = "2.1.354 (Claude Code)"
	r.mu.Unlock()
	if err := r.driver.Start(context.Background(), launchSession()); err != nil {
		t.Fatal(err)
	}
}

// turnUsage runs one turn that ends with the given output and returns what the
// driver says it used.
func turnUsage(t *testing.T, r *scriptedClaude, id, output string) *chattransport.Usage {
	t.Helper()
	if err := r.driver.Send(context.Background(), turn(id), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	p := r.current()
	go func() { _, _ = io.WriteString(p.in, output) }()
	for {
		o := observe(t, r.driver)
		if o.Event != nil && o.Event.Kind == chattransport.EventResult {
			if o.Turn != chattransport.TurnID(id) {
				t.Fatalf("result of turn %q, want %q", o.Turn, id)
			}
			return o.Usage
		}
	}
}

func wantUsage(t *testing.T, name string, got *chattransport.Usage, tokens, ms int64) {
	t.Helper()
	if got == nil || got.OutputTokens == nil || got.ModelMs == nil || *got.OutputTokens != tokens || *got.ModelMs != ms {
		t.Fatalf("%s: usage %+v, want %d tokens in %d ms", name, got, tokens, ms)
	}
}

func recordedResults(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("testdata/recorded_claude_results.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(strings.TrimSpace(string(data))+"\n", "\n")
	if len(lines) != 5 { // the last one is empty
		t.Fatalf("%d recorded lines", len(lines)-1)
	}
	return lines[:4]
}

const recordedSession = "00000000-0000-4000-8000-000000000003"

// A recorded session of three turns, continued by a second process. The totals
// go on after the restart, and the first reply is still counted alone.
func TestClaudeSessionUsageOfARecording(t *testing.T) {
	lines := recordedResults(t)
	r := startScripted(t)
	wantUsage(t, "first", turnUsage(t, r, "turn-1", lines[0]), 20, 821)
	wantUsage(t, "second", turnUsage(t, r, "turn-2", lines[1]), 214, 5217)
	wantUsage(t, "third", turnUsage(t, r, "turn-3", lines[2]), 131, 2584)
	if err := r.driver.Resume(context.Background(), chattransport.SessionRef{ID: recordedSession}); err != nil {
		t.Fatal(err)
	}
	wantUsage(t, "after the restart", turnUsage(t, r, "turn-4", lines[3]), 130, 5445)

	// A new driver has no saved totals.
	fresh := newScriptedClaude(t, 1)
	t.Cleanup(func() { _ = fresh.driver.Close() })
	session := launchSession()
	session.SessionID = recordedSession
	if err := fresh.driver.Start(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	if got := turnUsage(t, fresh, "turn-1", lines[3]); got != nil {
		t.Fatalf("usage without saved totals: %+v", got)
	}
}

// Whatever makes a difference meaningless makes the usage unknown, and the turn
// after it is counted again.
func TestClaudeSessionUsageUnknown(t *testing.T) {
	first := resultLine("s", 100, 1000)
	for name, c := range map[string]struct {
		second string
		third  bool // the third turn has a known start
	}{
		"no figures":      {`{"type":"result","subtype":"success","session_id":"s"}` + "\n", false},
		"a model without": {strings.Replace(resultLine("s", 200, 2000), `"outputTokens":5`, `"inputTokens":5`, 1), false},
		"unreadable":      {strings.Replace(resultLine("s", 200, 2000), `"duration_api_ms":2000`, `"duration_api_ms":"x"`, 1), false},
		"smaller totals":  {resultLine("s", 50, 500), true},
		"a time of zero":  {resultLine("s", 200, 0), false},
		"failed at zero":  {strings.Replace(resultLine("s", 100, 0), `"is_error":false`, `"is_error":true`, 1), false},
		"a smaller time":  {resultLine("s", 200, 500), false},
		"another session": {resultLine("other", 200, 2000), false},
		"a failed turn":   {strings.Replace(resultLine("s", 200, 2000), `"is_error":false`, `"is_error":true`, 1), true},
		"an aborted turn": {strings.Replace(resultLine("s", 200, 2000), `"success"`, `"error_during_execution"`, 1), true},
	} {
		t.Run(name, func(t *testing.T) {
			r := startScripted(t)
			wantUsage(t, "first", turnUsage(t, r, "turn-1", first), 100, 1000)
			if got := turnUsage(t, r, "turn-2", c.second); got != nil {
				t.Fatalf("second: %+v", got)
			}
			got := turnUsage(t, r, "turn-3", resultLine("s", 300, 3000))
			if !c.third {
				if got != nil {
					t.Fatalf("third: %+v", got)
				}
			} else if got == nil {
				t.Fatal("the third turn was not counted")
			}
			wantUsage(t, "fourth", turnUsage(t, r, "turn-4", resultLine("s", 340, 3500)), 40, 500)
		})
	}
	// A version that does not say what is new since the last result leaves the
	// first turn after a restart open.
	r := startScripted(t)
	wantUsage(t, "first", turnUsage(t, r, "turn-1", first), 100, 1000)
	if err := r.driver.Resume(context.Background(), chattransport.SessionRef{ID: "s"}); err != nil {
		t.Fatal(err)
	}
	if got := turnUsage(t, r, "turn-2", resultLine("s", 200, 2000)); got != nil {
		t.Fatalf("after the restart: %+v", got)
	}
	wantUsage(t, "next", turnUsage(t, r, "turn-3", resultLine("s", 230, 2300)), 30, 300)
}

// A command without a model right after a restart: it uses nothing, and the
// reply after it is still checked like the first one.
func TestClaudeSessionUsageAfterACommandWithoutAModel(t *testing.T) {
	r := startScripted(t)
	wantUsage(t, "first", turnUsage(t, r, "turn-1", resultLine("s", 100, 1000)), 100, 1000)
	if err := r.driver.Resume(context.Background(), chattransport.SessionRef{ID: "s"}); err != nil {
		t.Fatal(err)
	}
	if got := turnUsage(t, r, "turn-2", resultLine("s", 100, 0)); got != nil {
		t.Fatalf("the command: %+v", got)
	}
	if got := turnUsage(t, r, "turn-3", resultLine("s", 200, 2000)); got != nil {
		t.Fatalf("a reply that no count confirms: %+v", got)
	}
	wantUsage(t, "next", turnUsage(t, r, "turn-4", resultLine("s", 230, 2300)), 30, 300)

	// Without saved totals the zero must not become the start either.
	r = newScriptedClaude(t, 1)
	t.Cleanup(func() { _ = r.driver.Close() })
	session := launchSession()
	session.SessionID = "s"
	if err := r.driver.Start(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	for i, tokens := range []int64{100, 200} {
		if got := turnUsage(t, r, fmt.Sprint("turn-", i), resultLine("s", tokens, int64(i)*2000)); got != nil {
			t.Fatalf("turn %d without a known start: %+v", i, got)
		}
	}
}

func TestDriverSelector(t *testing.T) {
	s := chattransport.NewDriverSelector()
	d, err := s.Driver("claude", chattransport.DriverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, ok := d.(*chattransport.ClaudeSession); !ok {
		t.Fatalf("claude gives %T", d)
	}
	for _, p := range []string{"", "codex", "agy", "opencode"} {
		if _, err := s.Driver(p, chattransport.DriverOptions{}); !errors.Is(err, chattransport.ErrUnqualified) {
			t.Fatalf("%q: %v", p, err)
		}
	}
	fake := sessiontest.NewProvider(chattransport.Capabilities{})
	factory := func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) { return fake.Driver(o), nil }
	if err := s.Register("fake", factory); err != nil {
		t.Fatal(err)
	}
	got, err := s.Driver("fake", chattransport.DriverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	for name, f := range map[string]chattransport.DriverFactory{"fake": factory, "claude": factory, " ": factory, "none": nil} {
		if err := s.Register(name, f); err == nil {
			t.Fatalf("registered %q", name)
		}
	}
	if _, err := chattransport.NewDriverSelector().Driver("fake", chattransport.DriverOptions{}); err == nil {
		t.Fatal("selectors share their providers")
	}
}
