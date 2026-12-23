package chattransport

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/usage"
)

// ClaudePermissionTool is the MARSHAL MCP tool Claude Code calls, through
// --permission-prompt-tool, whenever a tool call needs a decision. Its answer
// comes from the Board inbox; Claude never shows a prompt of its own.
const ClaudePermissionTool = "mcp__marshal__marshal_permission_prompt"

// ClaudeRange is where the stream-json input and output,
// --include-partial-messages and --permission-prompt-tool contract starts.
// It has no upper end: a newer Claude Code is used, not refused for its
// version number.
var ClaudeRange = Range{Min: "2.0.0"}

// Claude drives `claude -p --input-format stream-json --output-format
// stream-json`. One process carries the whole conversation: each operator
// turn is one JSON line on stdin. When the process ends, the next turn (or
// Resume) starts a new one with --resume, so the native session continues.
type Claude struct {
	runner Runner
	events chan Event
	perms  chan PermissionAsk
	asks   claudeAsks

	mu        sync.Mutex
	session   Session
	sessionID string
	turnID    string
	proc      Process
	ctx       context.Context
	cancel    context.CancelFunc
	started   bool
	closed    bool
	gen       int // bumps per process, so a stale reader cannot clear a newer one

	// native is set for a ClaudeSession only. Everything the process says then
	// goes there instead of events, with what an Event cannot carry.
	native  chan claudeOutput
	version version
	begun   bool     // the process said that it took up the message turnID
	begins  bool     // it has said so of a message, so it does for every one
	added   []string // messages for the running turn that it has not taken yet
	tracked bool     // the process names the messages it takes up
	said    bool     // the running turn has text of its own

	writeMu sync.Mutex // serialises stdin writes without holding mu
}

// NewClaude returns an unstarted Claude transport.
func NewClaude(runner Runner) *Claude {
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Claude{runner: runner, events: make(chan Event, 512), perms: make(chan PermissionAsk, 16)}
}

func (c *Claude) Events() <-chan Event              { return c.events }
func (c *Claude) Permissions() <-chan PermissionAsk { return c.perms }

// SessionID is the native session this transport continues.
func (c *Claude) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionID
}

// ClaudeArgs is the exact argument vector for one Claude process: the
// structured-mode flags, the resume target, then the caller's own launch
// arguments unchanged.
func ClaudeArgs(s Session, sessionID string) []string {
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--permission-prompt-tool", ClaudePermissionTool,
	}
	if sessionID != "" {
		args = append(args, claudeResumeArgs(s, sessionID)...)
	}
	return append(args, s.Args...)
}

// Start qualifies the installed version and starts the provider process.
func (c *Claude) Start(ctx context.Context, s Session) error {
	if strings.TrimSpace(s.Binary) == "" {
		return fmt.Errorf("%w: no Claude Code binary", ErrUnqualified)
	}
	out, err := c.runner.Output(ctx, s.Binary, "--version")
	if err != nil {
		return fmt.Errorf("%w: claude --version: %v", ErrUnqualified, err)
	}
	if err := ClaudeRange.Qualify(string(out)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("chat transport is closed")
	}
	if c.started {
		return errors.New("chat transport already started")
	}
	c.session = s
	if c.native != nil {
		c.version, _ = parseVersion(string(out))
		c.session.Args = slices.Concat(claudeThinkingArgs(c.version, s), s.Args)
	}
	c.sessionID = s.SessionID
	c.ctx, c.cancel = context.WithCancel(context.WithoutCancel(ctx))
	c.started = true
	return c.spawnLocked()
}

func (c *Claude) spawnLocked() error {
	proc, err := c.runner.Start(c.ctx, c.session.Binary, c.session.Dir, ClaudeArgs(c.session, c.sessionID), c.session.Env)
	if err != nil {
		return fmt.Errorf("start Claude Code: %w", err)
	}
	c.gen++
	c.proc = proc
	// The totals of a new session count from zero, those of a continued one
	// from a number that is not known.
	resumed := c.sessionID != ""
	go c.read(c.ctx, proc, c.gen, &claudeMeter{resumed: resumed, last: claudeTotals{known: !resumed}})
	return nil
}

// Resume ends the current process and continues sessionID in a new one.
func (c *Claude) Resume(ctx context.Context, sessionID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.started || c.closed {
		return errors.New("chat transport is not running")
	}
	if c.proc != nil {
		_ = c.proc.Stdin().Close()
		_ = c.proc.Kill()
		c.proc = nil
	}
	c.sessionID = sessionID
	return c.spawnLocked()
}

// claudeUserLine is one stream-json input message.
type claudeUserLine struct {
	Type    string `json:"type"`
	UUID    string `json:"uuid,omitempty"`
	Message struct {
		Role    string        `json:"role"`
		Content []claudeInput `json:"content"`
	} `json:"message"`
	// Priority "next" adds the message to the running turn.
	Priority string `json:"priority,omitempty"`
}

// claudeInput is one block of an input message.
type claudeInput struct {
	Type   string        `json:"type"`
	Text   string        `json:"text,omitempty"`
	Source *claudeSource `json:"source,omitempty"` // of a picture
}

// claudeWriteError means that the message may have reached the process.
type claudeWriteError struct{ err error }

func (e claudeWriteError) Error() string { return "send to Claude Code: " + e.err.Error() }
func (e claudeWriteError) Unwrap() error { return e.err }

// Send writes one operator turn. A process that has ended is resumed first.
func (c *Claude) Send(ctx context.Context, t Turn) error { return c.send(t, Delivery{}) }

func (c *Claude) send(t Turn, how Delivery) error {
	if strings.TrimSpace(t.Text) == "" {
		return errors.New("empty message")
	}
	var line claudeUserLine
	line.Type = "user"
	line.UUID = t.ID
	line.Message.Role = "user"
	line.Message.Content = append(claudePictures(how.Attachments), claudeInput{Type: "text", Text: t.Text})
	if how.Steer != "" {
		line.Priority = "next"
	}
	data, err := json.Marshal(line)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if !c.started || c.closed {
		c.mu.Unlock()
		return Refuse(fmt.Errorf("the chat with Claude Code: %w", ErrNotRunning))
	}
	if how.Steer != "" {
		if c.proc == nil || c.turnID != string(how.Steer) {
			c.mu.Unlock()
			return fmt.Errorf("%w: turn %s", ErrNotRunning, how.Steer)
		}
		proc := c.proc
		c.added = append(c.added, t.ID)
		c.mu.Unlock()
		return c.write(proc, data)
	}
	if c.proc == nil {
		if err := c.spawnLocked(); err != nil {
			c.mu.Unlock()
			return Refuse(err)
		}
	}
	proc := c.proc
	c.turnID, c.begun = t.ID, false
	c.mu.Unlock()
	return c.write(proc, data)
}

// write sends one line to a process.
func (c *Claude) write(proc Process, data []byte) error {
	// The write happens outside mu: a provider blocked on its own stdout
	// must still be drained by the reader, which needs no lock to emit.
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := proc.Stdin().Write(append(data, '\n')); err != nil {
		return claudeWriteError{err}
	}
	return nil
}

// Ask is called by the permission tool's broker for one tool call. It
// surfaces the ask once on Permissions and waits for Decide or ctx. A
// re-asked ID (the broker long-polls) joins the waiting entry.
func (c *Claude) Ask(ctx context.Context, ask PermissionAsk) (Decision, error) {
	if strings.TrimSpace(ask.ID) == "" {
		return Decision{}, errors.New("permission ask has no id")
	}
	ask.Provider = "claude"
	if ask.Summary == "" {
		ask.Summary = Summarize(ask.Input, 160)
	}
	ch, fresh := c.asks.register(ask.ID)
	if fresh {
		select {
		case c.perms <- ask:
		case <-ctx.Done():
			c.asks.drop(ask.ID)
			return Decision{}, ctx.Err()
		}
	}
	select {
	case d := <-ch:
		c.asks.drop(ask.ID)
		return d, nil
	case <-ctx.Done():
		return Decision{}, ctx.Err()
	}
}

// Decide answers a pending ask.
func (c *Claude) Decide(_ context.Context, ask PermissionAsk, d Decision) error {
	return c.asks.resolve(ask.ID, d)
}

// ClaudePermissionResult is the permission tool's answer in the shape
// Claude Code reads: allow with the unchanged input, or deny with a reason. The
// answers to a question are the one addition to an input.
func ClaudePermissionResult(input json.RawMessage, d Decision) json.RawMessage {
	var out []byte
	if d.Allow {
		if len(input) == 0 || !json.Valid(input) {
			input = json.RawMessage("{}")
		}
		if answered, ok := claudeAnswered(input, d.Answers); ok {
			input = answered
		}
		out, _ = json.Marshal(struct {
			Behavior     string          `json:"behavior"`
			UpdatedInput json.RawMessage `json:"updatedInput"`
		}{"allow", input})
	} else {
		msg := strings.TrimSpace(d.Message)
		if msg == "" {
			msg = "Denied by the operator in the MARSHAL inbox."
		}
		out, _ = json.Marshal(struct {
			Behavior string `json:"behavior"`
			Message  string `json:"message"`
		}{"deny", msg})
	}
	return out
}

// Close stops the process and denies every unanswered ask.
func (c *Claude) Close() error {
	c.mu.Lock()
	c.closed = true
	proc := c.proc
	c.proc = nil
	cancel := c.cancel
	c.mu.Unlock()
	if proc != nil {
		_ = proc.Stdin().Close()
		_ = proc.Kill()
	}
	if cancel != nil {
		cancel()
	}
	c.asks.denyAll("The Marshal chat closed before the operator decided.")
	return nil
}

func (c *Claude) emit(ctx context.Context, e Event) {
	if c.native != nil {
		c.pass(ctx, claudeOutput{events: []Event{e}})
		return
	}
	select {
	case c.events <- e:
	case <-ctx.Done():
	}
}

func (c *Claude) read(ctx context.Context, proc Process, gen int, meter *claudeMeter) {
	sc := bufio.NewScanner(proc.Stdout())
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	p := claudeParser{thinking: c.native != nil}
	for sc.Scan() {
		events := p.parse(sc.Bytes())
		if c.native != nil {
			c.pass(ctx, c.follow(readClaudeNative(sc.Bytes()), events, gen))
			continue
		}
		meter.line(sc.Bytes())
		for _, e := range events {
			if e.Kind == EventResult {
				e.Usage = meter.next()
			}
			c.mu.Lock()
			e.TurnID = c.turnID
			if e.Kind == EventResult {
				c.turnID = ""
			}
			c.mu.Unlock()
			if e.Kind == EventSession && e.SessionID != "" {
				c.mu.Lock()
				if c.gen == gen {
					c.sessionID = e.SessionID
				}
				c.mu.Unlock()
			}
			c.emit(ctx, e)
		}
	}
	scanErr := sc.Err()
	if scanErr != nil {
		_ = proc.Kill()
	}
	waitErr := proc.Wait()
	c.mu.Lock()
	current := c.gen == gen
	if current {
		c.proc = nil
	}
	closed := c.closed
	turnID := c.turnID
	if current {
		c.turnID = ""
	}
	c.mu.Unlock()
	if !current || closed {
		return
	}
	// The asks this process made can no longer be answered by it.
	c.asks.denyAll("The Marshal process ended before the operator decided.")
	text := "Claude Code exited"
	if turnID != "" {
		text += " before completing message " + turnID
	}
	if err := errors.Join(scanErr, waitErr); err != nil {
		text += ": " + OneLine(err.Error(), 160)
	}
	c.emit(ctx, Event{Kind: EventExit, TurnID: turnID, Text: text, IsError: scanErr != nil || waitErr != nil || turnID != ""})
}

// claudeParser turns stream-json lines into Events. It keeps the message
// being streamed so deltas name the message they belong to.
// claudeParser implements the stream-json v1 contract selected by ClaudeRange.
type claudeParserV1 struct {
	message string
	// thinking passes on the thinking text.
	thinking bool
}

// claudeParser selects the qualified stream contract.
type claudeParser = claudeParserV1

type claudeLine struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	SessionID string          `json:"session_id"`
	Model     string          `json:"model"`
	IsError   bool            `json:"is_error"`
	Result    string          `json:"result"`
	Errors    []string        `json:"errors"`
	CostUSD   *float64        `json:"total_cost_usd"`
	Event     json.RawMessage `json:"event"`
	Message   json.RawMessage `json:"message"`
	Detail    json.RawMessage `json:"tool_use_result"`
}

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	ToolName  string          `json:"tool_name"` // of a tool_reference
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type claudeMessage struct {
	ID      string          `json:"id"`
	Content json.RawMessage `json:"content"`
}

func (p *claudeParserV1) parse(line []byte) []Event {
	line = []byte(strings.TrimSpace(string(line)))
	if len(line) == 0 {
		return nil
	}
	// Claude reports its limits only in this stream now; keep the latest.
	usage.RecordClaudeRateLimit(line)
	var l claudeLine
	if json.Unmarshal(line, &l) != nil {
		log.Printf("claude events v1: malformed event")
		return nil
	}
	switch l.Type {
	case "system":
		if l.Subtype == "init" && l.SessionID != "" {
			return []Event{{Kind: EventSession, SessionID: l.SessionID, Model: l.Model}}
		}
		if l.Subtype == "compact_boundary" {
			return []Event{{Kind: EventError, Text: "Claude shortened the conversation", EventRecord: EventRecord{Note: NoteCompacted}}}
		}
	case "stream_event":
		var se struct {
			Type    string `json:"type"`
			Message struct {
				ID string `json:"id"`
			} `json:"message"`
			Delta struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"delta"`
		}
		if json.Unmarshal(l.Event, &se) != nil {
			log.Printf("claude events v1: malformed stream event")
			return nil
		}
		switch se.Type {
		case "message_start":
			p.message = se.Message.ID
		case "content_block_delta":
			if se.Delta.Type == "text_delta" && se.Delta.Text != "" {
				return []Event{{Kind: EventTextDelta, MessageID: p.message, Text: se.Delta.Text}}
			}
			if p.thinking && se.Delta.Type == "thinking_delta" && se.Delta.Thinking != "" {
				return []Event{{Kind: EventThinkingDelta, MessageID: p.message, Text: se.Delta.Thinking}}
			}
		case "content_block_start", "content_block_stop", "message_delta", "message_stop", "ping":
		default:
			log.Printf("claude events v1: ignored stream type %q", OneLine(se.Type, 80))
		}
	case "assistant":
		var m claudeMessage
		if json.Unmarshal(l.Message, &m) != nil {
			return nil
		}
		var out []Event
		for _, b := range blocks(m.Content) {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					out = append(out, Event{Kind: EventText, MessageID: m.ID, Text: b.Text})
				}
			case "thinking":
				if p.thinking && strings.TrimSpace(b.Thinking) != "" {
					out = append(out, Event{Kind: EventThinking, MessageID: m.ID, Text: b.Thinking})
				}
			case "tool_use":
				out = append(out, Event{Kind: EventToolUse, MessageID: m.ID, ToolID: b.ID, ToolName: b.Name, ToolInput: Summarize(b.Input, 160), EventRecord: claudeCallRecord(b)})
			}
		}
		return out
	case "user":
		var m claudeMessage
		if json.Unmarshal(l.Message, &m) != nil {
			return nil
		}
		var out []Event
		content := blocks(m.Content)
		for _, b := range content {
			if b.Type == "tool_result" {
				text := resultText(b.Content)
				if report := helperReport(l.Detail); report != "" && len(content) == 1 && !b.IsError {
					text = report
				}
				record := OutputRecord(text)
				if !b.IsError {
					text = OneLine(text, 160)
				}
				out = append(out, Event{Kind: EventToolResult, ToolID: b.ToolUseID, Text: text, IsError: b.IsError, EventRecord: record})
			}
		}
		return out
	case "rate_limit_event", "command_lifecycle", "control_request", "control_response", "control_cancel_request", "keep_alive":
		return nil
	case "result":
		e := Event{Kind: EventResult, SessionID: l.SessionID, IsError: l.IsError || (l.Subtype != "" && l.Subtype != "success"), CostUSD: l.CostUSD}
		if e.IsError {
			e.Text = OneLine(strings.TrimSpace(l.Result+" "+strings.Join(l.Errors, "; ")), 240)
			if e.Text == "" {
				e.Text = l.Subtype
			}
		}
		return []Event{e}
	default:
		log.Printf("claude events v1: ignored type %q", OneLine(l.Type, 80))
	}
	return nil
}

func claudeCallRecord(b claudeBlock) EventRecord {
	record := CallRecord(b.Input)
	switch b.Name {
	case "Read", "NotebookRead":
		record.Quiet = QuietRead
	case "Grep", "Glob", "LS":
		record.Quiet = QuietSearch
	}
	return record
}

func blocks(raw json.RawMessage) []claudeBlock {
	var bs []claudeBlock
	if json.Unmarshal(raw, &bs) == nil {
		return bs
	}
	return nil
}

// helperReport is what a helper reported, from the detail that Claude sends
// beside the result of its call. The result itself wraps the report in a long
// fixed introduction. It is empty for every other result.
func helperReport(detail json.RawMessage) string {
	var d struct {
		Agent   string          `json:"agentId"`
		Status  string          `json:"status"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(detail, &d) != nil || d.Agent == "" || d.Status != "completed" {
		return ""
	}
	return strings.TrimSpace(resultText(d.Content))
}

// resultText reads a tool_result content, which is a string or a list of
// text blocks. A search for tools answers with their names instead.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts, tools []string
	for _, b := range blocks(raw) {
		switch {
		case b.Type == "text":
			parts = append(parts, b.Text)
		case b.Type == "tool_reference" && b.ToolName != "":
			tools = append(tools, b.ToolName)
		}
	}
	if len(tools) > 0 {
		parts = append(parts, strings.Join(tools, ", "))
	}
	return strings.Join(parts, " ")
}

// claudeAsks is the pending-ask table. A decision made while nobody waits
// (the broker is between long-polls) stays buffered for the next Ask.
type claudeAsks struct {
	mu      sync.Mutex
	entries map[string]*askEntry
}

type askEntry struct {
	ch       chan Decision
	resolved bool
}

func (a *claudeAsks) register(id string) (chan Decision, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.entries == nil {
		a.entries = map[string]*askEntry{}
	}
	if e, ok := a.entries[id]; ok {
		return e.ch, false
	}
	e := &askEntry{ch: make(chan Decision, 1)}
	a.entries[id] = e
	return e.ch, true
}

func (a *claudeAsks) drop(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.entries, id)
}

func (a *claudeAsks) resolve(id string, d Decision) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	e, ok := a.entries[id]
	if !ok || e.resolved {
		return fmt.Errorf("permission ask %q is not pending", id)
	}
	e.resolved = true
	e.ch <- d
	return nil
}

func (a *claudeAsks) denyAll(msg string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range a.entries {
		if !e.resolved {
			e.resolved = true
			e.ch <- Decision{Message: msg}
		}
	}
}

var _ Transport = (*Claude)(nil)
