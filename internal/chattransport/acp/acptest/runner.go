package acptest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// Runner starts the stand-in inside the test, without a process. Every start
// takes the next of Scenarios and stays at the last one, so a list can hold a
// version that crashes and then the one before it.
type Runner struct {
	Face      string
	Version   string
	Scenarios []Scenario

	store Memory

	mu      sync.Mutex
	started int
	journal []Entry
}

var _ chattransport.Runner = (*Runner)(nil)

func (r *Runner) Output(context.Context, string, ...string) ([]byte, error) {
	return []byte(r.Version + "\n"), nil
}

func (r *Runner) Start(ctx context.Context, _, _ string, args, env []string) (chattransport.Process, error) {
	r.mu.Lock()
	var s Scenario
	if n := len(r.Scenarios); n > 0 {
		s = r.Scenarios[min(r.started, n-1)]
	}
	r.started++
	r.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	p := &process{kill: cancel, reaped: make(chan struct{})}
	in, stdin := io.Pipe()
	stdout, out := io.Pipe()
	p.stdin, p.stdout = stdin, stdout
	a := Agent{Face: r.Face, Version: r.Version, Scenario: s, Args: args, Env: env, Store: &r.store, Journal: r.note}
	go func() {
		context.AfterFunc(ctx, func() { _ = out.Close() }) // a killed process does not wait for a reader
		p.code = a.Run(ctx, in, out, &p.diagnostics)
		_ = out.Close()
		_ = in.CloseWithError(errors.New("the stand-in ended"))
		close(p.reaped)
		cancel()
	}()
	return p, nil
}

func (r *Runner) note(e Entry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.journal = append(r.journal, e)
}

// Journal is everything written down so far.
func (r *Runner) Journal() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Entry{}, r.journal...)
}

// Params are the parameters of every request with this method, in order.
func (r *Runner) Params(method string) []json.RawMessage {
	var out []json.RawMessage
	for _, e := range r.Journal() {
		var m incoming
		if e.Kind == "got" && json.Unmarshal(e.Data, &m) == nil && m.Method == method {
			out = append(out, m.Params)
		}
	}
	return out
}

// process is one stand-in that runs inside the test.
type process struct {
	stdin       io.WriteCloser
	stdout      io.Reader
	kill        context.CancelFunc
	diagnostics bytes.Buffer // read it after reaped is closed
	reaped      chan struct{}
	code        int
}

func (p *process) Stdin() io.WriteCloser { return p.stdin }
func (p *process) Stdout() io.Reader     { return p.stdout }
func (p *process) Kill() error           { p.kill(); return nil }

// Diagnostics is what it wrote to its error output, once it has ended.
func (p *process) Diagnostics() string {
	<-p.reaped
	return p.diagnostics.String()
}

func (p *process) Wait() error {
	<-p.reaped
	if p.code == 0 {
		return nil
	}
	return fmt.Errorf("exit status %d: %s", p.code, strings.TrimSpace(p.diagnostics.String()))
}
