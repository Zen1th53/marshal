package driver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// WorkerSession is the process of a worker that Marshal talks with on its
// pipes for as long as the task takes. It is started, watched and recorded in
// the same way as the command of a Native worker: with the saved output, the
// supervisor's identity, the terminal of the host and the startup barrier.
type WorkerSession struct {
	cmd     *exec.Cmd
	ctx     context.Context // what the host observes the worker with
	cancel  context.CancelFunc
	stdin   io.WriteCloser
	stdout  *io.PipeReader
	tail    tailBuffer
	attempt *attemptRecorder
	record  io.Writer
	release func() error
	close   func() // the gate and the worker's lifeline
	clean   func() // the terminal and the launch files

	ended chan struct{}
	err   error // read it after ended
	once  sync.Once
}

// StartWorkerSession starts the process. A key holds it behind the startup
// barrier until Release. Whoever gets a session ends it with Finish or Abort.
func StartWorkerSession(ctx context.Context, provider, binary string, args, env []string, req Request, key string) (*WorkerSession, error) {
	if key != "" {
		env = append(env[:len(env):len(env)], LaunchKeyEnv+"="+key)
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &WorkerSession{ctx: ctx, cancel: cancel, release: func() error { return nil }, ended: make(chan struct{})}
	undo := []func(){cancel}
	fail := func(err error) (*WorkerSession, error) {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		return nil, err
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir, cmd.Env = req.Worktree, env
	s.cmd = cmd
	closeScratch, err := workerlaunch.Prepare(cmd)
	if err != nil {
		return fail(err)
	}
	undo = append(undo, closeScratch)
	if s.stdin, err = cmd.StdinPipe(); err != nil {
		return fail(err)
	}
	undo = append(undo, func() { _ = s.stdin.Close() })
	var out *io.PipeWriter
	s.stdout, out = io.Pipe()
	s.attempt = recordAttempt(provider, req)
	undo = append(undo, s.attempt.discard)
	cmd.Stdout = untilClosed{out}
	// What the worker says to Marshal is a protocol. The host's window, meter
	// and filter get the worker's record of its work in its place, which is
	// what the command of a Native worker prints.
	shown := &exec.Cmd{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &s.tail}
	if s.attempt != nil {
		shown.Stdout = s.attempt.log.Stdout()
		shown.Stderr = io.MultiWriter(s.attempt.log.Stderr(), &s.tail)
	}
	if key != "" {
		s.release, s.close, err = wrapHeld(cmd)
	} else {
		s.close, err = processgroup.WrapOwned(cmd)
	}
	if err != nil {
		return fail(err)
	}
	undo = append(undo, s.close)
	setProcessGroup(cmd)
	terminal := ctx
	if req.Manual && marshal.ManualSafeguardsOptional {
		terminal = workerterminal.WithOutputFilter(ctx, redaction.Private)
	}
	closeTerminal, err := workerterminal.Attach(terminal, shown)
	if err != nil {
		return fail(err)
	}
	undo = append(undo, closeTerminal)
	s.record, cmd.Stderr = shown.Stdout, shown.Stderr
	s.clean = func() { closeTerminal(); closeScratch() }
	if err := processgroup.Start(cmd); err != nil {
		return fail(fmt.Errorf("start %s: %w", provider, err))
	}
	centreproc.Record(cmd.Process.Pid, cmd.Dir, nil)
	if err := workerterminal.Started(ctx, cmd); err != nil {
		_ = processgroup.Stop(cmd)
		_ = s.stdout.Close()
		_ = cmd.Wait()
		return fail(err)
	}
	go func() {
		err := cmd.Wait()
		// A tool left behind can hold the output of a process that ended well.
		if !errors.Is(err, exec.ErrWaitDelay) {
			s.err = err
		}
		s.close()
		_ = out.Close()
		close(s.ended)
	}()
	return s, nil
}

// untilClosed passes output on for as long as somebody reads it. After that it
// is dropped: a worker must not be ended by its own last words.
type untilClosed struct{ io.Writer }

func (w untilClosed) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if errors.Is(err, io.ErrClosedPipe) {
		return len(p), nil
	}
	return n, err
}

// tailBuffer keeps the end of what is written, where the reason of an exit is.
type tailBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if extra := len(b.data) - maxOutput; extra > 0 {
		b.data = append(b.data[:0], b.data[extra:]...)
	}
	return len(p), nil
}

// Stdin is the worker's input.
func (s *WorkerSession) Stdin() io.WriteCloser { return s.stdin }

// Stdout is the worker's output. It has one reader.
func (s *WorkerSession) Stdout() io.Reader { return s.stdout }

// Stderr is the end of the worker's error output so far.
func (s *WorkerSession) Stderr() string {
	s.tail.mu.Lock()
	defer s.tail.mu.Unlock()
	return string(s.tail.data)
}

// Wait returns how the process ended. Its output is not read any more.
func (s *WorkerSession) Wait() error {
	_ = s.stdout.Close()
	<-s.ended
	return s.err
}

// Kill stops the process and everything it started, without waiting for the
// end.
func (s *WorkerSession) Kill() error {
	go func() { _ = s.cmd.Cancel() }()
	return nil
}

// Record takes the worker's own record of its work, one JSON event per line.
// The host shows it, and LastAttempt can read it after a crash of Marshal.
// Writing to it never fails.
func (s *WorkerSession) Record(line []byte) { _, _ = s.record.Write(line) }

// Release opens the startup barrier.
func (s *WorkerSession) Release() error { return s.release() }

// Identity is the exact process behind the startup barrier.
func (s *WorkerSession) Identity() (ProcessIdentity, error) { return heldIdentity(s.cmd) }

// Finish ends the session after the process, which it stops if it still runs.
// It stores the result and tells the host the exit code. A stopped worker gets
// no result, so its saved output never reads as finished work.
func (s *WorkerSession) Finish(code int, stopped bool) (err error) {
	s.once.Do(func() {
		s.stop()
		if stopped {
			s.attempt.close()
		} else {
			s.attempt.finish(code)
		}
		err = workerterminal.Completed(s.ctx, code)
		s.clean()
		s.cancel()
	})
	return err
}

// Abort ends a session whose worker never started to work. A closed barrier
// makes the process exit by itself.
func (s *WorkerSession) Abort() {
	s.once.Do(func() {
		s.close()
		_ = s.stdin.Close()
		_ = s.stdout.Close()
		select {
		case <-s.ended:
		case <-time.After(5 * time.Second):
			s.stop()
		}
		s.attempt.discard()
		s.clean()
		s.cancel()
	})
}

func (s *WorkerSession) stop() {
	_ = s.stdin.Close()
	_ = s.stdout.Close()
	select {
	case <-s.ended:
		return
	default:
	}
	if err := s.cmd.Cancel(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		_ = processgroup.Kill(s.cmd)
	}
	<-s.ended
}
