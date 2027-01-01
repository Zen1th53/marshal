//go:build !windows

package device

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/Zen1th53/marshal/internal/terminal/device/signals"
)

// Open takes over a real terminal. Close gives it back as it was.
func Open(in, out *os.File) (*Device, error) {
	fd := int(in.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(out.Fd())) {
		return nil, ErrNoTerminal
	}
	cols, rows, err := term.GetSize(int(out.Fd()))
	if err != nil {
		return nil, ErrNoTerminal
	}
	before, err := term.MakeRaw(fd)
	if err != nil {
		return nil, ErrNoTerminal
	}
	d := newDevice(out)
	d.knows = signals.Of(os.Getenv)
	d.giveBack = func() {
		d.reader.Wait() // one reader at a time
		dropLateReports(fd)
		_ = term.Restore(fd, before)
	}
	fmt.Fprint(out, modesOn)
	if able := Abilities(); d.knows.Titles && !able.None {
		fmt.Fprint(out, signals.AskGround)
	}
	d.start(cols, rows, func(chunks chan<- []byte) { readTerminal(d.ctx, fd, chunks) })
	go d.watch(int(out.Fd()), cols, rows)
	return d, nil
}

// watch reports a new size and a request to end. A size can change unannounced,
// so it is also looked at.
func (d *Device) watch(fd, cols, rows int) {
	resized, ending := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	signal.Notify(ending, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT)
	defer signal.Stop(resized)
	defer signal.Stop(ending)
	look := time.NewTicker(time.Second)
	defer look.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-ending:
			signal.Stop(ending) // a second signal has its ordinary effect
			give(d.ctx, d.events, Event{Kind: Ended})
			continue
		case <-resized:
		case <-look.C:
		}
		c, r, err := term.GetSize(fd)
		if err == nil && (c != cols || r != rows) {
			cols, rows = c, r
			d.Resize(c, r)
		}
	}
}

// readTerminal waits for input or the end of ctx, so that no reader is left
// behind to swallow what is typed after the window was closed.
func readTerminal(ctx context.Context, fd int, chunks chan<- []byte) {
	r, w, err := os.Pipe()
	if err != nil {
		return
	}
	defer r.Close()
	defer w.Close()
	defer context.AfterFunc(ctx, func() { _ = w.Close() })()
	for {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}, {Fd: int32(r.Fd()), Events: unix.POLLIN}}
		if _, err := unix.Poll(fds, -1); err != nil && err != unix.EINTR {
			return
		}
		if ctx.Err() != nil {
			return
		}
		if fds[0].Revents == 0 {
			continue
		}
		buf := make([]byte, 4096)
		n, err := unix.Read(fd, buf)
		if err == unix.EINTR || err == unix.EAGAIN {
			continue
		}
		if err != nil || n <= 0 || !give(ctx, chunks, buf[:n]) {
			return
		}
	}
}

// dropLateReports reads away mouse reports sent before the terminal switched
// them off: the shell would take them for typed text.
func dropLateReports(fd int) {
	buf := make([]byte, 1024)
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, 50)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 || fds[0].Revents&unix.POLLIN == 0 {
			return
		}
		if n, err := unix.Read(fd, buf); n <= 0 || err != nil {
			return
		}
	}
}
