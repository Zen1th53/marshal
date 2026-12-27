//go:build linux || darwin

package process

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/process/left"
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

// Process is a program in a terminal session of its own, together with
// everything it started, also what left its group.
type Process struct {
	input  io.WriteCloser
	output *os.File
	ended  chan struct{} // closed once nothing of it is left to wait for
	exit   error         // read it after ended is closed

	mu     sync.Mutex
	family *family
	page   *left.Page // nil without a book

	stop    sync.Once
	stopErr error
}

// Start starts a program. It is waited for from the beginning, so it never stays
// behind as a zombie. The caller ends it with Stop.
func Start(o Order) (*Process, error) {
	cmd := exec.Command(o.Program, o.Args...)
	cmd.Dir, cmd.Env = o.Folder, append([]string{}, o.Env...) // nil would inherit everything
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, theirs, err := os.Pipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	cmd.Stdout = theirs
	if o.Errors {
		cmd.Stderr = theirs
	}
	err = cmd.Start()
	_ = theirs.Close()
	if err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	// Read before the program is waited for: until then its number is its own.
	first, _, _ := identify(cmd.Process.Pid)
	p := &Process{input: input, output: output, ended: make(chan struct{}), family: newFamily(first)}
	if o.Book != "" {
		p.page = bookIn(o.Book).Open(first.mark())
	}
	exited := make(chan struct{})
	go p.watch(exited)
	go func() {
		p.exit = cmd.Wait()
		close(exited)
		if p.clear() == nil { // what it left behind
			p.page.Close()
		}
		close(p.ended)
	}()
	return p, nil
}

// Input is the program's standard input.
func (p *Process) Input() io.WriteCloser { return p.input }

// Output is the program's standard output. The reader closes it at its end.
func (p *Process) Output() io.ReadCloser { return p.output }

// watch remembers what runs below the program. A tool that left the group is
// still found after its father has ended, because it was seen before.
func (p *Process) watch(exited <-chan struct{}) {
	ticker := time.NewTicker(lookEvery)
	defer ticker.Stop()
	for {
		select {
		case <-exited:
			return
		case <-ticker.C:
			_, _ = p.look()
		}
	}
}

func (p *Process) look() (living int, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	err = p.family.refresh()
	if err == nil && p.page != nil {
		marks := make([]left.Mark, 0, len(p.family.live))
		for _, e := range p.family.live {
			marks = append(marks, e.id.mark())
		}
		p.page.Now(marks)
	}
	return len(p.family.live), err
}

// quiet waits until nothing runs any more.
func (p *Process) quiet(limit time.Duration) bool {
	for deadline := time.Now().Add(limit); ; time.Sleep(pollEvery) {
		if left, err := p.look(); err == nil && left == 0 {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

func (p *Process) signal(s syscall.Signal) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.family.signal(s)
}

// clear asks everything that still runs to end, and kills what does not.
func (p *Process) clear() error {
	if left, err := p.look(); err == nil && left == 0 {
		return nil
	}
	p.signal(syscall.SIGTERM)
	if p.quiet(insist) {
		return nil
	}
	for deadline := time.Now().Add(force); time.Now().Before(deadline); {
		p.signal(syscall.SIGKILL)
		if p.quiet(4 * pollEvery) {
			return nil
		}
	}
	return errors.New("a program of the engine did not end")
}

// Stop closes the input, waits a moment for the program to end by itself, and
// ends everything it started. It returns when nothing of it is left. Every call
// waits for the same stop.
func (p *Process) Stop() error { return p.finish(patience) }

// StopNow signals the process family immediately and still waits for cleanup.
func (p *Process) StopNow() error { return p.finish(0) }

func (p *Process) finish(grace time.Duration) error {
	p.stop.Do(func() {
		_, _ = p.look()
		_ = p.input.Close()
		if grace == 0 || !p.quiet(grace) {
			p.stopErr = p.clear()
		}
		select {
		case <-p.ended:
		case <-time.After(insist + force):
		}
	})
	return p.stopErr
}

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
