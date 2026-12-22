//go:build linux || darwin

package processgroup

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// providerGrace is how long a provider may take to finish after it was asked to
// stop. A conversation saves its state in that time.
const providerGrace = 250 * time.Millisecond

// SessionOptions adjusts StartSession.
type SessionOptions struct {
	// Stdin is the caller's end of the child's input. Stop closes it before
	// anything is signalled.
	Stdin io.Closer
}

// Session is a provider process in a terminal session of its own, together with
// everything it starts. It is waited for from the beginning, so it never stays
// behind as a zombie.
type Session struct {
	cmd        *exec.Cmd
	stdin      io.Closer
	started    chan struct{} // closed once supervisor is known
	supervisor Reference
	ended      chan struct{} // closed once waitErr is known
	waitErr    error

	stop    sync.Once
	stopErr error
}

// StartSession starts cmd through the starter thread and under the lifeline of
// WrapOwned. The child has no controlling terminal. The caller prepares
// everything else on cmd before; its WaitDelay is kept, and the end of its
// context stops the session.
func StartSession(cmd *exec.Cmd, options SessionOptions) (*Session, error) {
	waitDelay := cmd.WaitDelay
	release, err := wrapOwned(cmd, providerGrace)
	if err != nil {
		return nil, err
	}
	cmd.WaitDelay = waitDelay
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	s := &Session{cmd: cmd, stdin: options.Stdin, started: make(chan struct{}), ended: make(chan struct{})}
	if cmd.Cancel != nil {
		cmd.Cancel = s.Stop
	}
	if err := Start(cmd); err != nil {
		release()
		return nil, err
	}
	// Read before the command is waited for: until then its PID is its own.
	s.supervisor, _ = Identify(cmd)
	close(s.started)
	go func() {
		s.waitErr = cmd.Wait()
		release()
		close(s.ended)
	}()
	return s, nil
}

// PID is the process ID of the session's supervisor.
func (s *Session) PID() int { return s.cmd.Process.Pid }

// Ended is closed when the child has ended and was waited for.
func (s *Session) Ended() <-chan struct{} { return s.ended }

// Wait returns the outcome of the child. It can be called repeatedly.
func (s *Session) Wait() error {
	<-s.ended
	return s.waitErr
}

// Stop ends the session in the order of StopOwned and returns when nothing of it
// is left. Every call after the first waits for the same stop. A session that
// has ended by itself is left alone.
func (s *Session) Stop() error {
	<-s.started
	s.stop.Do(func() {
		select {
		case <-s.ended:
			return
		default:
		}
		if s.supervisor == (Reference{}) {
			// It ended before it could be identified, or cannot be identified.
			// A finished command refuses the signal.
			if s.stdin != nil {
				_ = s.stdin.Close()
			}
			_ = s.cmd.Process.Signal(syscall.SIGTERM)
			return
		}
		_, s.stopErr = StopOwned(s.supervisor, StopOptions{Stdin: s.stdin, Grace: time.Second})
	})
	return s.stopErr
}

// SessionOutput runs cmd as a session to its end and returns what it wrote. It
// is cmd.Output with the start and the stop of a session: a failure carries the
// beginning and the end of the error output in the same way.
func SessionOutput(cmd *exec.Cmd) ([]byte, error) {
	if cmd.Stdout != nil {
		return nil, errors.New("the output of the command is already taken")
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	var stderr *edges
	if cmd.Stderr == nil {
		stderr = &edges{}
		cmd.Stderr = stderr
	}
	s, err := StartSession(cmd, SessionOptions{})
	if err != nil {
		return nil, err
	}
	err = s.Wait()
	var exit *exec.ExitError
	if stderr != nil && errors.As(err, &exit) {
		exit.Stderr = stderr.bytes()
	}
	return stdout.Bytes(), err
}

// edgeSize is what os/exec keeps from each end of the error output.
const edgeSize = 32 << 10

// edges keeps the first and the last part of what is written to it.
type edges struct {
	head, tail []byte
	dropped    int64
}

func (e *edges) Write(p []byte) (int, error) {
	n := len(p)
	take := min(edgeSize-len(e.head), n)
	e.head = append(e.head, p[:take]...)
	e.tail = append(e.tail, p[take:]...)
	if over := len(e.tail) - edgeSize; over > 0 {
		e.tail = append(e.tail[:0], e.tail[over:]...)
		e.dropped += int64(over)
	}
	return n, nil
}

func (e *edges) bytes() []byte {
	var b bytes.Buffer
	b.Write(e.head)
	if e.dropped > 0 {
		fmt.Fprintf(&b, "\n... omitting %d bytes ...\n", e.dropped)
	}
	b.Write(e.tail)
	return b.Bytes()
}
