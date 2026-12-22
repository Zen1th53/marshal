//go:build governed

package proposalmcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// This edition has no permission broker: a socket or a file that the chat can
// reach is also in reach of every other confined process. Claude Code asks on
// the output pipe that Marshal already reads instead, and gets the answer on
// its input pipe. No socket, file or grant is added, and other confined
// processes have no path to these pipes. The pipes carry the owner's messages
// too, so what runs inside Claude's own process tree is as trusted with an
// answer as it already is with a message.

const (
	claudePermissionFlag = "--permission-prompt-tool"
	claudeGreetingID     = "marshal-permissions"
	// maxClaudeLine bounds one line of output, as the transport does.
	maxClaudeLine = 16 << 20
)

// NewClaudeChat returns an unstarted Claude transport whose permission requests
// need no tool of an MCP server. They appear on Permissions, and only Decide
// answers them. A nil runner starts real processes.
func NewClaudeChat(runner chattransport.Runner) *chattransport.Claude {
	if runner == nil {
		runner = chattransport.ExecRunner{}
	}
	r := &claudeAskRunner{Runner: runner}
	r.chat = chattransport.NewClaude(r)
	return r.chat
}

type claudeAskRunner struct {
	chattransport.Runner
	chat *chattransport.Claude
}

func (r *claudeAskRunner) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	args, err := askOnPipe(args)
	if err != nil {
		return nil, err
	}
	proc, err := r.Runner.Start(ctx, binary, dir, args, env)
	if err != nil {
		return nil, err
	}
	p := &claudeAskProcess{Process: proc, chat: r.chat, out: bufio.NewReaderSize(proc.Stdout(), 64<<10), asks: map[string]openAsk{}}
	p.ctx, p.end = context.WithCancel(ctx)
	// Claude Code expects this request before any other. The lock is taken
	// here, so that a message cannot overtake it.
	p.writing.Lock()
	go func() {
		defer p.writing.Unlock()
		_ = p.writeLocked(map[string]any{"type": "control_request", "request_id": claudeGreetingID, "request": map[string]any{"subtype": "initialize"}})
	}()
	return p, nil
}

// askOnPipe selects the pipe instead of the tool that the transport names. A
// launch without that choice could not ask, so it is refused.
func askOnPipe(args []string) ([]string, error) {
	for i, arg := range args {
		if arg == claudePermissionFlag && i+1 < len(args) && args[i+1] == chattransport.ClaudePermissionTool {
			out := append([]string(nil), args...)
			out[i+1] = "stdio"
			return out, nil
		}
	}
	return nil, errors.New("the Claude Code launch names no way to ask for permission")
}

// claudeAskProcess takes the permission requests out of the output of one
// process. Every other line passes unchanged.
type claudeAskProcess struct {
	chattransport.Process
	chat *chattransport.Claude
	ctx  context.Context // ends with the output
	end  context.CancelFunc

	out  *bufio.Reader // only the reader of the output uses these
	rest []byte
	err  error

	writing sync.Mutex // one line at a time on the input

	mu   sync.Mutex
	asks map[string]openAsk // by request ID
}

type openAsk struct {
	id     string // as the owner's card knows it
	cancel context.CancelFunc
}

func (p *claudeAskProcess) Stdin() io.WriteCloser { return claudeAskInput{p} }
func (p *claudeAskProcess) Stdout() io.Reader     { return claudeAskOutput{p} }

type claudeAskInput struct{ p *claudeAskProcess }

func (in claudeAskInput) Write(b []byte) (int, error) {
	in.p.writing.Lock()
	defer in.p.writing.Unlock()
	return in.p.Process.Stdin().Write(b)
}

// Close does not wait for a blocked write; closing is what ends it.
func (in claudeAskInput) Close() error { return in.p.Process.Stdin().Close() }

func (p *claudeAskProcess) write(message any) error {
	p.writing.Lock()
	defer p.writing.Unlock()
	return p.writeLocked(message)
}

func (p *claudeAskProcess) writeLocked(message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	_, err = p.Process.Stdin().Write(append(data, '\n'))
	return err
}

type claudeAskOutput struct{ p *claudeAskProcess }

func (o claudeAskOutput) Read(b []byte) (int, error) {
	p := o.p
	for len(p.rest) == 0 {
		if p.err != nil {
			return 0, p.err
		}
		var line []byte
		line, p.err = p.line()
		if p.err != nil {
			p.end() // no request of this process can be answered any more
		}
		if !p.take(line) {
			p.rest = line
		}
	}
	n := copy(b, p.rest)
	p.rest = p.rest[n:]
	return n, nil
}

func (p *claudeAskProcess) line() ([]byte, error) {
	var line []byte
	for {
		part, err := p.out.ReadSlice('\n')
		line = append(line, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
		if len(line) > maxClaudeLine {
			return nil, bufio.ErrTooLong
		}
	}
}

// take handles a line that belongs to the permission requests and reports
// whether it was one.
func (p *claudeAskProcess) take(line []byte) bool {
	if !bytes.Contains(line, []byte(`control_`)) {
		return false
	}
	var l struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype   string          `json:"subtype"`
			ToolName  string          `json:"tool_name"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
		} `json:"request"`
	}
	if err := json.Unmarshal(line, &l); err != nil {
		if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
			return false
		}
	}
	switch l.Type {
	case "control_cancel_request":
		p.withdraw(l.RequestID)
		return true
	case "control_request":
	default:
		return false
	}
	if l.Request.Subtype != "can_use_tool" || l.Request.ToolName == "" {
		// Without an answer Claude would wait for ever, and no answer of ours
		// may allow anything.
		go func() {
			_ = p.write(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "error", "request_id": l.RequestID, "error": "Marshal does not support this request",
			}})
		}()
		return true
	}
	ask := chattransport.PermissionAsk{ID: l.Request.ToolUseID, ToolName: l.Request.ToolName, Input: l.Request.Input}
	ctx, cancel := context.WithCancel(p.ctx)
	p.mu.Lock()
	if _, twice := p.asks[l.RequestID]; twice {
		p.mu.Unlock()
		cancel()
		return true // the first one is still open and gets the answer
	}
	// One decision answers one request, so two open ones never share an ID.
	shared := ask.ID == ""
	for _, other := range p.asks {
		shared = shared || other.id == ask.ID
	}
	if shared {
		ask.ID = "request:" + l.RequestID
	}
	p.asks[l.RequestID] = openAsk{id: ask.ID, cancel: cancel}
	p.mu.Unlock()
	go p.answer(ctx, l.RequestID, ask)
	return true
}

func (p *claudeAskProcess) withdraw(id string) {
	p.mu.Lock()
	ask, open := p.asks[id]
	p.mu.Unlock()
	if open {
		ask.cancel()
	}
}

// answer waits for the owner, for as long as the request is open.
func (p *claudeAskProcess) answer(ctx context.Context, id string, ask chattransport.PermissionAsk) {
	decision, err := p.chat.Ask(ctx, ask)
	p.mu.Lock()
	open := ctx.Err() == nil
	p.asks[id].cancel()
	delete(p.asks, id)
	p.mu.Unlock()
	if err != nil {
		// The request was taken back or its process ended. Settle it, so that
		// a late click is told that nothing waits for it.
		late := context.Background()
		if p.chat.Decide(late, ask, chattransport.Decision{Message: "The request was taken back before the owner decided."}) == nil {
			_, _ = p.chat.Ask(late, ask) // takes the decision out of the table
		}
		decision = chattransport.Decision{Message: "Marshal could not ask the owner: " + err.Error()}
	}
	if !open {
		return
	}
	_ = p.write(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": id, "response": chattransport.ClaudePermissionResult(ask.Input, decision),
	}})
}
