//go:build linux || darwin || windows

package process

import (
	"bufio"
	"context"
	"io"
	"time"
)

const (
	// patience is how long a program may take to end by itself after its input
	// closed: it saves its state in that time.
	patience = 3 * time.Second
	// insist is how long it may take after it was asked with a signal.
	insist = time.Second
	// force bounds the wait for what was killed.
	force = 2 * time.Second

	pollEvery = 25 * time.Millisecond
	lookEvery = time.Second
)

// Order says what to start.
type Order struct {
	Program string
	Args    []string
	Folder  string
	Env     []string
	// Errors adds what the program writes as errors to its output. Without it
	// that is thrown away.
	Errors bool
	// Book is a folder in which is written what runs, for EndLeft after a crash. It can
	// be empty.
	Book string
}

// Input is the program's standard input.
func (p *Process) Input() io.WriteCloser { return p.input }

// Output is the program's standard output. The reader closes it at its end.
func (p *Process) Output() io.ReadCloser { return p.output }

// Stop closes the input, waits a moment for the program to end by itself, and
// ends everything it started. It returns when nothing of it is left. Every call
// waits for the same stop.
func (p *Process) Stop() error { return p.finish(patience) }

// StopNow signals the process family immediately and still waits for cleanup.
func (p *Process) StopNow() error { return p.finish(0) }

// Run starts a program without input, hands on what it prints line by line, and
// returns when it has ended. The end of ctx stops it.
func Run(ctx context.Context, o Order, line func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := Start(o)
	if err != nil {
		return err
	}
	_ = p.input.Close()
	defer context.AfterFunc(ctx, func() { _ = p.clear() })()
	lines := bufio.NewScanner(p.output)
	lines.Buffer(make([]byte, 4<<10), 1<<20)
	for lines.Scan() {
		line(lines.Text())
	}
	_ = p.output.Close()
	<-p.ended
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.exit
}
