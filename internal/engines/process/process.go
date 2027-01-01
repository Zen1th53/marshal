//go:build linux || darwin

package process

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/process/left"
)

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
