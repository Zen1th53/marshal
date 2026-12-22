package openacp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/opencodecli"
)

const (
	maxLine = 16 << 20 // the longest message the session driver reads
	// codeSignIn is the protocol's error for a missing sign-in.
	codeSignIn = -32000
)

// wire starts the agent for the session driver and stands between their pipes
// for what the generic protocol driver does not do: it keeps the details of an
// error reply, such as the time until a limit ends.
type wire struct {
	inner   chattransport.Runner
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
}

func (p *process) Stdout() io.Reader { return p.out }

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
	Error  json.RawMessage `json:"error"`
}

// relay passes the agent's messages on, in their order.
func (p *process) relay() {
	lines := bufio.NewScanner(p.Process.Stdout())
	lines.Buffer(make([]byte, 64<<10), maxLine)
	for lines.Scan() {
		line := lines.Bytes()
		var m reply
		if json.Unmarshal(line, &m) == nil && m.Method == "" && len(m.ID) > 0 {
			p.wire.note(m.Error)
		}
		if _, err := p.in.Write(append(line[:len(line):len(line)], '\n')); err != nil {
			return
		}
	}
	_ = p.in.CloseWithError(lines.Err()) // nil is the ordinary end
}

// choices are the settings of a task's model, which is "provider/model" or
// "provider/model#variant". `opencode acp` has no launch option for it, and a
// configured default would lose to a model that the owner's agent names.
func choices(model string) []chattransport.Choice {
	model, variant, _ := strings.Cut(strings.TrimSpace(model), "#")
	if model == "" {
		return nil
	}
	out := []chattransport.Choice{{Option: chattransport.OptionModel, Value: model}}
	if variant != "" {
		out = append(out, chattransport.Choice{Option: chattransport.OptionLevel, Value: variant})
	}
	return out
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
