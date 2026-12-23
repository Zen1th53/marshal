package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// terminalWriter is the one way to the terminal: a frame, the bell and a copy
// sequence never land inside each other. It also notices when the terminal is
// gone, which a program is not always told by a signal.
type terminalWriter struct {
	mu     sync.Mutex
	out    io.Writer
	shut   bool   // the terminal was handed back; what comes now is dropped
	lent   bool   // another program has the terminal; what comes now is dropped
	failed int    // writes that found no terminal, in a row
	lost   func() // called when the terminal is gone
}

// lostAfter is how many writes in a row must find no terminal.
const lostAfter = 5

func (w *terminalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if w.shut || w.lent {
		w.mu.Unlock()
		return len(p), nil
	}
	n, err := w.out.Write(p)
	var lost func()
	if errors.Is(err, syscall.EIO) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ENXIO) {
		if w.failed++; w.failed == lostAfter {
			lost = w.lost
		}
	} else if err == nil {
		w.failed = 0
	}
	w.mu.Unlock()
	if lost != nil {
		// Its own goroutine: the caller may hold a lock the handler needs.
		go lost()
	}
	return n, err
}

// handBack writes the last bytes and drops everything after them. A writer
// stuck in the terminal does not hold it up for more than a moment.
func (w *terminalWriter) handBack(last string) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.mu.Lock()
		defer w.mu.Unlock()
		if !w.shut && !w.lent && last != "" {
			_, _ = io.WriteString(w.out, last)
		}
		w.shut = true
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}

// reopen lets writes through again.
func (w *terminalWriter) reopen() {
	w.mu.Lock()
	w.shut, w.failed = false, 0
	w.mu.Unlock()
}

// terminalOutput uses a separately opened nonblocking descriptor: changing the
// flags of stdout itself would also change a native child's inherited terminal.
// A terminal that stopped reading must not leave a paint waiting forever.
type terminalOutput struct {
	fd      int
	timeout time.Duration
}

// boundOutput gives every write to the terminal a deadline until the returned
// function is called. A terminal that cannot be opened a second time keeps its
// plain output.
func (t *Terminal) boundOutput() (func(), error) {
	path := ""
	if t.outFd >= 0 {
		path = terminalPath(t.outFd)
	}
	if path == "" {
		return func() {}, nil
	}
	fd, err := unix.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		return func() {}, nil
	}
	w, ok := t.out.(*terminalWriter)
	if !ok {
		w = &terminalWriter{out: t.out}
		t.out = w
	}
	w.mu.Lock()
	original := w.out
	w.out = &terminalOutput{fd: fd, timeout: 250 * time.Millisecond}
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		w.out = original
		w.mu.Unlock()
		_ = unix.Close(fd)
	}, nil
}

// terminalPath is a path that opens fd's terminal anew, "" for none. Outside
// Linux /dev/fd/N only duplicates the descriptor, flags included, so the
// device itself is looked up.
func terminalPath(fd int) string {
	if runtime.GOOS == "linux" {
		return fmt.Sprintf("/proc/self/fd/%d", fd)
	}
	var want, st unix.Stat_t
	if unix.Fstat(fd, &want) != nil || want.Mode&unix.S_IFMT != unix.S_IFCHR {
		return ""
	}
	names, _ := filepath.Glob("/dev/tty?*")
	for _, name := range names {
		if unix.Stat(name, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFCHR && st.Rdev == want.Rdev {
			return name
		}
	}
	return ""
}

func (w *terminalOutput) Write(p []byte) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), w.timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	written := 0
	for len(p) > 0 {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, err := unix.Write(w.fd, p)
		if n > 0 {
			written += n
			p = p[n:]
		}
		if err == unix.EINTR {
			continue
		}
		if err == unix.EAGAIN {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return written, context.DeadlineExceeded
			}
			_, err = unix.Poll([]unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLOUT}}, int((remaining+time.Millisecond-1)/time.Millisecond))
			if err == unix.EINTR {
				continue
			}
			if err != nil {
				return written, err
			}
			continue
		}
		if err != nil {
			return written, err
		}
		if n == 0 {
			return written, io.ErrNoProgress
		}
	}
	return written, nil
}
