package openacp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/opencodecli"
)

const (
	maxLine = 16 << 20 // the longest message the session driver reads
	// codeSignIn is the protocol's error for a missing sign-in.
	codeSignIn = -32000
)

// wire gives the started agent to the session driver and stands between their
// pipes for what the generic protocol driver does not do: it keeps the details
// of an error reply, such as the time until a limit ends.
type wire struct {
	session *driver.WorkerSession

	mu     sync.Mutex
	failed *opencodecli.StreamError
	killed bool
	exit   *exec.ExitError
	shells map[string]bool // background commands; true when already told
}

func (*wire) Output(context.Context, string, ...string) ([]byte, error) {
	return nil, errors.New("a worker runs one command only")
}

// Start hands over the process, which already runs with these arguments.
func (w *wire) Start(context.Context, string, string, []string, []string) (chattransport.Process, error) {
	p := &process{WorkerSession: w.session, wire: w}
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

// left notes a command that OpenCode moved to the background. The protocol says
// when that happens, but not when the command ends.
func (w *wire) left(shell string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.shells == nil {
		w.shells = map[string]bool{}
	}
	if shell != "" && !w.shells[shell] {
		w.shells[shell] = false
	}
}

// newShells says whether commands were left in the background since it was last
// asked.
func (w *wire) newShells() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	found := false
	for shell, told := range w.shells {
		found = found || !told
		w.shells[shell] = true
	}
	return found
}

// exited returns how the process ended. ended is false when it ended well, or
// because Marshal stopped it.
func (w *wire) exited() (exit *exec.ExitError, ended bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.exit, w.exit != nil && !w.killed
}

type process struct {
	*driver.WorkerSession
	wire *wire
	out  *io.PipeReader
	in   *io.PipeWriter
}

func (p *process) Stdout() io.Reader { return p.out }

func (p *process) Kill() error {
	p.wire.mu.Lock()
	p.wire.killed = true
	p.wire.mu.Unlock()
	return p.WorkerSession.Kill()
}

func (p *process) Wait() error {
	err := p.WorkerSession.Wait()
	_ = p.out.Close() // nobody reads any more
	p.wire.mu.Lock()
	defer p.wire.mu.Unlock()
	errors.As(err, &p.wire.exit)
	if detail := chattransport.LastDiagnosticLine(p.Stderr()); err != nil && detail != "" {
		return fmt.Errorf("%w: %s", err, detail)
	}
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
	Params struct {
		Update struct {
			Status string `json:"status"`
			Output struct {
				Metadata struct {
					Status string `json:"status"`
					Shell  string `json:"shellID"`
				} `json:"metadata"`
			} `json:"rawOutput"`
		} `json:"update"`
	} `json:"params"`
}

// relay passes the agent's messages on, in their order.
func (p *process) relay() {
	lines := bufio.NewScanner(p.WorkerSession.Stdout())
	lines.Buffer(make([]byte, 64<<10), maxLine)
	for lines.Scan() {
		line := lines.Bytes()
		var m reply
		if json.Unmarshal(line, &m) == nil {
			switch update := m.Params.Update; {
			case m.Method == "" && len(m.ID) > 0:
				p.wire.note(m.Error)
			case m.Method == "session/update" && update.Status == "completed" && update.Output.Metadata.Status == "running":
				p.wire.left(update.Output.Metadata.Shell)
			}
		}
		if _, err := p.in.Write(append(line[:len(line):len(line)], '\n')); err != nil {
			return
		}
	}
	_ = p.in.CloseWithError(lines.Err()) // nil is the ordinary end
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
