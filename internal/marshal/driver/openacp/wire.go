package openacp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/opencodecli"
)

const (
	maxLine = 16 << 20 // the longest message the session driver reads
	// pinID is the ID of the one request made here. The session driver
	// numbers its own requests, so a text cannot meet one of them.
	pinID = `"marshal-model"`
	// codeSignIn is the protocol's error for a missing sign-in.
	codeSignIn = -32000
)

// wire starts the agent for the session driver and stands between their pipes
// for the two things that the generic protocol driver does not do. It chooses
// the task's model before the session is handed over, and it keeps the details
// of an error reply, such as the time until a limit ends.
type wire struct {
	inner   chattransport.Runner
	model   string // "provider/model" or "provider/model#variant"; "" leaves it
	started chan error

	mu     sync.Mutex
	failed *opencodecli.StreamError
	killed bool
	exit   *exec.ExitError
}

func (w *wire) Output(ctx context.Context, binary string, args ...string) ([]byte, error) {
	return w.inner.Output(ctx, binary, args...)
}

func (w *wire) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	inner, err := w.inner.Start(ctx, binary, dir, args, env)
	w.started <- err
	if err != nil {
		return nil, err
	}
	p := &process{Process: inner, wire: w}
	p.out, p.in = io.Pipe()
	go p.relay()
	return p, nil
}

// failure is the last error reply of the agent.
func (w *wire) failure() *opencodecli.StreamError {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.failed
}

// exited returns how the process ended. ended is false when it ended well, or
// because Marshal stopped it.
func (w *wire) exited() (exit *exec.ExitError, ended bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.exit, w.exit != nil && !w.killed
}

type process struct {
	chattransport.Process
	wire *wire
	out  *io.PipeReader
	in   *io.PipeWriter

	write  sync.Mutex // one whole line at a time
	mu     sync.Mutex
	opened string // ID of the request that opens the session
}

func (p *process) Stdout() io.Reader     { return p.out }
func (p *process) Stdin() io.WriteCloser { return stdin{p} }

func (p *process) Kill() error {
	p.wire.mu.Lock()
	p.wire.killed = true
	p.wire.mu.Unlock()
	return p.Process.Kill()
}

func (p *process) Wait() error {
	err := p.Process.Wait()
	_ = p.out.Close() // nobody reads any more
	p.wire.mu.Lock()
	defer p.wire.mu.Unlock()
	errors.As(err, &p.wire.exit)
	return err
}

type stdin struct{ p *process }

// Close does not wait for a write: closing is what ends a blocked one.
func (s stdin) Close() error { return s.p.Process.Stdin().Close() }

// Write gets one whole message at a time.
func (s stdin) Write(line []byte) (int, error) {
	if s.p.wire.model != "" {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(line, &m) == nil && m.Method == "session/new" {
			s.p.mu.Lock()
			s.p.opened = string(m.ID)
			s.p.mu.Unlock()
		}
	}
	return s.p.send(line)
}

func (p *process) send(line []byte) (int, error) {
	p.write.Lock()
	defer p.write.Unlock()
	return p.Process.Stdin().Write(line)
}

type rpcError struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Name       string  `json:"errorName"`
		Status     float64 `json:"status"`
		RetryAfter float64 `json:"retryAfterMs"`
	} `json:"data"`
}

type reply struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

// relay passes the agent's messages on, in their order.
func (p *process) relay() {
	lines := bufio.NewScanner(p.Process.Stdout())
	lines.Buffer(make([]byte, 64<<10), maxLine)
	var held json.RawMessage // the opened session, while its model is chosen
	for lines.Scan() {
		line := lines.Bytes()
		var m reply
		if json.Unmarshal(line, &m) == nil && m.Method == "" && len(m.ID) > 0 {
			p.wire.note(m.Error)
			p.mu.Lock()
			opened := p.opened
			p.mu.Unlock()
			switch {
			case string(m.ID) == pinID:
				if held == nil {
					continue
				}
				line, held = p.wire.pinned(opened, held, m), nil
			case opened != "" && string(m.ID) == opened && len(m.Result) > 0 && held == nil:
				if err := p.pin(m.Result); err != nil {
					line = refusal(opened, err.Error())
				} else {
					held = append(json.RawMessage{}, m.Result...)
					continue
				}
			}
		}
		if _, err := p.in.Write(append(line[:len(line):len(line)], '\n')); err != nil {
			return
		}
	}
	_ = p.in.CloseWithError(lines.Err()) // nil is the ordinary end
}

// pin asks for the task's model. `opencode acp` has no option for it, and a
// configured default would lose to a model that the owner's agent names.
func (p *process) pin(opened json.RawMessage) error {
	var session struct {
		ID string `json:"sessionId"`
	}
	if json.Unmarshal(opened, &session) != nil || session.ID == "" {
		return errors.New("the reply names no session")
	}
	line, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": json.RawMessage(pinID), "method": "session/set_config_option",
		"params": map[string]string{
			"sessionId": session.ID, "configId": "model",
			"value": strings.Replace(p.wire.model, "#", "/", 1),
		},
	})
	if err == nil {
		_, err = p.send(append(line, '\n'))
	}
	return err
}

// pinned is the reply that opens the session, with what the agent says about
// the model now. If that is not the model of the task, the session is refused,
// so no message can reach another model.
func (w *wire) pinned(id string, opened json.RawMessage, m reply) []byte {
	if len(m.Error) > 0 && string(m.Error) != "null" {
		var refused rpcError
		_ = json.Unmarshal(m.Error, &refused)
		return refusal(id, fmt.Sprintf("model %s was refused: %s", w.model, refused.Message))
	}
	var chosen struct {
		Options []struct {
			ID       string `json:"id"`
			Category string `json:"category"`
			Value    any    `json:"currentValue"`
		} `json:"configOptions"`
	}
	_ = json.Unmarshal(m.Result, &chosen)
	var model, variant string
	for _, o := range chosen.Options {
		value, _ := o.Value.(string)
		switch {
		case o.Category == "model" && model == "":
			model = value
		case o.Category == "thought_level" && variant == "":
			variant = value
		}
	}
	wantModel, wantVariant, _ := strings.Cut(w.model, "#")
	switch {
	case model == "":
		return refusal(id, "OpenCode does not say which model it uses; the task names "+w.model)
	case model != wantModel:
		return refusal(id, "OpenCode uses model "+model+"; the task names "+w.model)
	case wantVariant != "" && variant != wantVariant:
		return refusal(id, fmt.Sprintf("OpenCode uses variant %q of model %s; the task names %s", variant, model, w.model))
	}
	var session map[string]json.RawMessage
	var options struct {
		Options json.RawMessage `json:"configOptions"`
	}
	if json.Unmarshal(opened, &session) != nil || json.Unmarshal(m.Result, &options) != nil {
		return refusal(id, "the reply is unreadable")
	}
	session["configOptions"] = options.Options
	line, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "result": session})
	if err != nil {
		return refusal(id, err.Error())
	}
	return line
}

func refusal(id, why string) []byte {
	line, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": json.RawMessage(id),
		"error": map[string]any{"code": -32602, "message": why},
	})
	return line
}

// note keeps an error reply in the form today's worker command reports it.
func (w *wire) note(raw json.RawMessage) {
	var e rpcError
	if len(raw) == 0 || json.Unmarshal(raw, &e) != nil || e.Code == 0 {
		return
	}
	kind := e.Data.Name
	if e.Code == codeSignIn {
		kind = kindSignIn
	}
	detail := map[string]any{"type": kind, "message": e.Message, "status": e.Data.Status}
	if e.Data.RetryAfter > 0 {
		detail["retryAfterMs"] = e.Data.RetryAfter
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failed = failure(detail)
}
