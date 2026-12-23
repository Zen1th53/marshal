// Package chattransport drives the Marshal model through a provider's
// structured mode so the Board can render the conversation in its own
// widget (TUI3-0013). The provider binary is launched with flags only: no
// patching, no wrapper that alters its behaviour, no screen scraping. The
// widget renders Events and never parses terminal text.
//
// A provider permission asked during a turn is surfaced on Permissions and
// is answered only through Decide, which the caller wires to the Board inbox
// and its canonical decision path. Nothing here decides on its own.
package chattransport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// EventKind names one structured event of a conversation.
type EventKind string

const (
	// EventSession reports the native session identity (and model) once the
	// provider has started a turn.
	EventSession EventKind = "session"
	// EventTextDelta is a streamed fragment of an assistant message.
	EventTextDelta EventKind = "text_delta"
	// EventText is one complete assistant text block. It supersedes the
	// deltas of the same message.
	EventText EventKind = "text"
	// EventToolUse is a tool call the model made.
	EventToolUse EventKind = "tool_use"
	// EventToolResult is the result of an earlier tool call.
	EventToolResult EventKind = "tool_result"
	// EventResult ends a turn.
	EventResult EventKind = "result"
	// EventError is a transport or provider failure the operator should see.
	EventError EventKind = "error"
	// EventExit reports that the provider process ended.
	EventExit EventKind = "exit"
	// EventHandOver is a line of Marshal's own in a kept conversation: from here
	// on another provider, or another session of the same one, goes on with it.
	EventHandOver EventKind = "hand_over"
)

// Event is one structured conversation event. Text fields are provider
// authored and untrusted: renderers must sanitise them.
type Event struct {
	TurnID    string // owner turn correlated by the serialized transport
	Kind      EventKind
	SessionID string
	Model     string
	MessageID string // assistant message the text belongs to
	Text      string
	ToolID    string
	ToolName  string
	ToolInput string // bounded, single-line summary of the tool input
	IsError   bool
	At        time.Time // when it happened, on an event read from a journal; else zero
	CostUSD   *float64
	// Usage is what the turn used, on the result of a transport without a
	// session driver. A driver has it in its Observation.
	Usage *Usage
	EventRecord
}

// EventRecord is what an event says only for the record of the conversation. Its
// texts are not masked, so nothing shows them before the record has done that.
type EventRecord struct {
	// Note names an EventError that is no failure: Text has its words.
	Note string
	// Detail is the whole input of a tool call, in one line.
	Detail string
	// Output is the end of what a tool call printed. OutputCut says that there
	// was more before it.
	Output    string
	OutputCut bool
	// Quiet is of a call that only looks at something: QuietRead or QuietSearch.
	Quiet string
	// Answered is the model that answered, on an EventResult. Empty is not known.
	Answered string
}

// The values of EventRecord.Quiet.
const (
	QuietRead   = "read"
	QuietSearch = "search"
)

// The values of EventRecord.Note.
const (
	NoteModel   = "model"
	NoteWarning = "warning"
	NoteRetry   = "retry"
	// NoteCompacted can be on a tool call too: the provider makes it to shorten
	// the conversation.
	NoteCompacted = "compacted"
	// NoteHelper is the report of a helper that worked in the background.
	NoteHelper = "helper"
	// NoteQuestion goes with a question that the agent does not wait for.
	NoteQuestion = "question"
)

const (
	recordDetail = 16 << 10 // characters
	recordOutput = 64 << 10 // bytes
)

// CallRecord is the record of a tool call with this input.
func CallRecord(input json.RawMessage) EventRecord {
	return EventRecord{Detail: Summarize(input, recordDetail)}
}

// LineRecord is the record of a tool call that one line of text describes.
func LineRecord(text string) EventRecord { return EventRecord{Detail: OneLine(text, recordDetail)} }

// OutputRecord is the record of what a tool call printed. A long output begins
// at the start of a line, so that no value is cut in half.
func OutputRecord(text string) EventRecord {
	text = strings.ToValidUTF8(text, "")
	if len(text) <= recordOutput {
		return EventRecord{Output: text}
	}
	text = text[len(text)-recordOutput:]
	_, text, _ = strings.Cut(text, "\n") // one endless line is not kept
	return EventRecord{Output: text, OutputCut: true}
}

// DiffBytes is how much of a diff is kept.
const DiffBytes = 256 << 10

// DiffRecord is the record of a diff. A long one ends after a whole line.
func DiffRecord(diff string) EventRecord {
	diff = strings.ToValidUTF8(diff, "")
	if len(diff) <= DiffBytes {
		return EventRecord{Output: diff}
	}
	diff = diff[:DiffBytes]
	return EventRecord{Output: diff[:strings.LastIndexByte(diff, '\n')+1], OutputCut: true}
}

// PermissionAsk is a provider asking whether a tool call may run. ID is
// stable for one tool call, so a re-asked call joins its pending entry.
type PermissionAsk struct {
	ID       string
	Provider string
	ToolName string
	Input    json.RawMessage
	Summary  string // bounded, single-line input summary for the inbox
}

// Decision answers a PermissionAsk.
type Decision struct {
	Allow   bool
	Message string // shown to the model on deny
	// Words are what the owner wrote with a No, without Marshal's own words
	// around them. Empty when the owner wrote nothing.
	Words string
	// Answers are the owner's answers to a question, by the text of each. Only
	// an allowed request has them.
	Answers map[string]string
}

// DeniedInInbox tells the model of a No of the owner. The owner's words may
// follow it, after DeniedReason.
const (
	DeniedInInbox = "Denied by the operator in the MARSHAL inbox."
	DeniedReason  = " Reason: "
)

// RefusedByMarshal begins the message of a request that the owner allowed and
// Marshal's rules refused.
const RefusedByMarshal = "Marshal refused this request: "

// OwnerWords gives the part of a No's message that the owner wrote.
func OwnerWords(message string) string {
	message = strings.TrimSpace(message)
	if strings.HasPrefix(message, RefusedByMarshal) {
		return ""
	}
	if after, ok := strings.CutPrefix(message, DeniedInInbox); ok {
		message = strings.TrimPrefix(after, DeniedReason)
	}
	return strings.TrimSpace(message)
}

// Session is how a transport launches its provider. Args are the provider's
// own launch arguments (briefing, MCP configuration, model); the transport
// appends only the flags of its structured mode.
type Session struct {
	Binary    string
	Dir       string
	Args      []string
	Env       []string
	SessionID string // resume this native session when set
}

// Turn is one operator message.
type Turn struct {
	ID    string
	Text  string
	Owner bool `json:",omitempty"`
}

// Transport is one provider's structured conversation mode.
type Transport interface {
	Start(ctx context.Context, s Session) error
	Send(ctx context.Context, t Turn) error
	Events() <-chan Event
	Permissions() <-chan PermissionAsk
	Decide(ctx context.Context, ask PermissionAsk, d Decision) error
	Resume(ctx context.Context, sessionID string) error
	SessionID() string
	Close() error
}

// ErrUnqualified refuses a provider (or a provider version) whose structured
// mode is not qualified. The chat is then not started and says why.
var ErrUnqualified = errors.New("Marshal cannot use this chat")

// Process is one running provider process with piped stdio.
type Process interface {
	Stdin() io.WriteCloser
	Stdout() io.Reader
	Wait() error
	Kill() error
}

// Runner starts provider processes. Tests replace it with a fake; the real
// runner is exec.
type Runner interface {
	Start(ctx context.Context, binary, dir string, args, env []string) (Process, error)
	Output(ctx context.Context, binary string, args ...string) ([]byte, error)
}

// ExecRunner runs real processes.
type ExecRunner struct{}

type execProcess struct {
	session     *processgroup.Session
	stdin       io.WriteCloser
	stdout      *processOutput
	diagnostics boundedDiagnostics
	reaped      chan struct{}
}

func (p *execProcess) Stdin() io.WriteCloser { return p.stdin }
func (p *execProcess) Stdout() io.Reader     { return p.stdout }

// Wait returns the outcome of the process. The process is reaped without it, and
// it leaves the output open: what was written before the end can still be read.
func (p *execProcess) Wait() error {
	<-p.reaped
	// A tool left behind can still hold the error output of a process that ended
	// well.
	if err := p.session.Wait(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if detail := LastDiagnosticLine(p.diagnostics.String()); detail != "" {
			return fmt.Errorf("%w: %s", err, detail)
		}
		return err
	}
	return nil
}

// Kill stops the process and everything it started. It does not wait for the
// end: a caller may hold what the reader of the output needs.
func (p *execProcess) Kill() error {
	go func() { _ = p.session.Stop() }()
	return nil
}

const (
	// outputQuiet is how long the output of an ended process may stay silent
	// before it counts as finished.
	outputQuiet = 200 * time.Millisecond
	// outputSettle is how long after the end the reader still waits that long.
	// Later it takes little more than what is already there, which a slow reader
	// must still get in full.
	outputSettle = 5 * time.Second
	outputRest   = 50 * time.Millisecond
	// outputLate bounds what is read after the end. It is more than a pipe
	// holds, so everything the process itself wrote fits.
	outputLate = 1 << 20
)

// processOutput reads the output of a process to its end. A tool that the
// process left behind can hold the pipe open for ever; then the output ends
// with the process. It has one reader.
type processOutput struct {
	file  *os.File
	ended atomic.Pointer[time.Time]
	late  int
	eof   bool
}

// finish says that the process has ended.
func (o *processOutput) finish() {
	now := time.Now()
	o.ended.Store(&now)
	_ = o.file.SetReadDeadline(now.Add(outputQuiet))
}

func (o *processOutput) Read(p []byte) (int, error) {
	if o.eof {
		return 0, io.EOF
	}
	// The time may have run out while the reader was busy elsewhere, with
	// output still waiting. Only a full quiet period of its own ends a read.
	for retried := false; ; retried = true {
		n, err := o.file.Read(p)
		if ended := o.ended.Load(); ended != nil {
			o.late += n
			if errors.Is(err, os.ErrDeadlineExceeded) && !retried {
				quiet := outputQuiet
				if time.Since(*ended) > outputSettle {
					quiet = outputRest
				}
				_ = o.file.SetReadDeadline(time.Now().Add(quiet))
				continue
			}
			if errors.Is(err, os.ErrDeadlineExceeded) || o.late > outputLate {
				err = io.EOF
			}
		}
		if err == io.EOF {
			o.eof = true
			_ = o.file.Close()
			if n > 0 {
				err = nil
			}
		}
		return n, err
	}
}

func (o *processOutput) Close() error { return o.file.Close() }

// LastDiagnosticLine returns the last substantive line of provider stderr
// or a dead pane capture, with joined terminal wraps supplied by the caller.
func LastDiagnosticLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" && !strings.HasPrefix(line, "Pane is dead (") {
			return line
		}
	}
	return ""
}

// Retain the diagnostic tail: startup errors often follow routine warnings.
type boundedDiagnostics struct{ bytes.Buffer }

func (b *boundedDiagnostics) Write(p []byte) (int, error) {
	const limit = 64 << 10
	n := len(p)
	if n >= limit {
		b.Reset()
		p = p[n-limit:]
	} else if excess := b.Len() + n - limit; excess > 0 {
		b.Next(excess)
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}

func (ExecRunner) Start(ctx context.Context, binary, dir string, args, env []string) (Process, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.WaitDelay = time.Second
	cmd.Dir = dir
	cmd.Env = env
	cleanup, err := workerlaunch.Prepare(cmd)
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	output, childOutput, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		cleanup()
		return nil, err
	}
	cmd.Stdout = childOutput
	// Bound diagnostics and surface rejection text through events, never directly
	// through the Board's terminal.
	process := &execProcess{stdin: stdin, stdout: &processOutput{file: output}, reaped: make(chan struct{})}
	cmd.Stderr = &process.diagnostics
	process.session, err = processgroup.StartSession(cmd, processgroup.SessionOptions{Stdin: stdin})
	_ = childOutput.Close()
	if err != nil {
		_ = stdin.Close()
		_ = output.Close()
		cleanup()
		return nil, err
	}
	centreproc.Record(process.session.PID(), cmd.Dir, nil)
	go func() {
		<-process.session.Ended()
		process.stdout.finish()
		cleanup()
		close(process.reaped)
	}()
	return process, nil
}

func (ExecRunner) Output(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.WaitDelay = 100 * time.Millisecond
	return workerlaunch.Output(cmd)
}

// New returns the structured transport for a Marshal provider, or
// ErrUnqualified when that provider has none MARSHAL qualifies yet.
func New(provider string, runner Runner) (Transport, error) {
	if runner == nil {
		runner = ExecRunner{}
	}
	switch provider {
	case "claude":
		return NewClaude(runner), nil
	case "codex":
		return NewCodex(runner), nil
	default:
		return nil, fmt.Errorf("%w: %s has no qualified structured chat mode", ErrUnqualified, provider)
	}
}

// version is a dotted numeric version.
type version [3]int

func parseVersion(s string) (version, bool) {
	var v version
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) == 0 {
		return v, false
	}
	parts := strings.SplitN(strings.TrimPrefix(fields[0], "v"), ".", 3)
	if len(parts) < 2 {
		return v, false
	}
	for i, p := range parts {
		// Pre-release and build suffixes do not change the range.
		if j := strings.IndexAny(p, "-+"); j >= 0 {
			p = p[:j]
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func (v version) less(o version) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] < o[i]
		}
	}
	return false
}

func (v version) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

// Range is a qualified [Min, Below) version range. An empty Below has no
// upper end: a newer release is used until it actually fails to speak the
// protocol, rather than being refused for its number.
type Range struct{ Min, Below string }

// Qualify reports whether reported (a `--version` line) lies in r.
func (r Range) Qualify(reported string) error {
	v, ok := parseVersion(reported)
	if !ok {
		return fmt.Errorf("%w: unreadable version %q", ErrUnqualified, strings.TrimSpace(reported))
	}
	lo, _ := parseVersion(r.Min)
	if v.less(lo) {
		return fmt.Errorf("%w: version %s is older than %s, the first with this protocol", ErrUnqualified, v, r.Min)
	}
	if r.Below == "" {
		return nil
	}
	hi, _ := parseVersion(r.Below)
	if !v.less(hi) {
		return fmt.Errorf("%w: version %s is outside the qualified range >=%s <%s", ErrUnqualified, v, r.Min, r.Below)
	}
	return nil
}

// Summarize bounds a raw JSON tool input to one printable line.
func Summarize(raw json.RawMessage, limit int) string {
	var obj map[string]any
	text := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &obj) == nil {
		// The fields that name what a tool call does, most telling first.
		for _, key := range []string{"command", "file_path", "path", "pattern", "url", "query", "description", "prompt"} {
			if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
				text = v
				break
			}
		}
	}
	return OneLine(text, limit)
}

// OneLine collapses whitespace and control characters and bounds s to limit
// runes.
func OneLine(s string, limit int) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == ' ' {
			if !space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if runes := []rune(out); limit > 0 && len(runes) > limit {
		out = string(runes[:max(0, limit-1)]) + "…"
	}
	return out
}

// Probe qualifies a provider binary without starting a conversation, so a
// caller can fall back before preparing anything for the structured mode.
func Probe(ctx context.Context, provider, binary string, runner Runner) error {
	if runner == nil {
		runner = ExecRunner{}
	}
	if provider == "codex" {
		_, err := probeCodex(ctx, binary, runner)
		return err
	}
	if provider != "claude" {
		_, err := New(provider, runner)
		return err
	}
	out, err := runner.Output(ctx, binary, "--version")
	if err != nil {
		return fmt.Errorf("%w: claude --version: %v", ErrUnqualified, err)
	}
	return ClaudeRange.Qualify(string(out))
}
