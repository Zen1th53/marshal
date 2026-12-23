//go:build linux || darwin

// Package ptyharness runs a full-screen program on a pseudo-terminal of its
// own, for tests: it types keys, resizes the terminal, reads the screen with
// its colours, and collects the exit code. It needs no terminal multiplexer.
//
// Test support only; production code must not import it.
package ptyharness

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

// What a terminal sends for the keys that have no character. Every other key
// is its own text. Arrows are in the normal cursor-key mode.
const (
	Enter     = "\r"
	Escape    = "\x1b"
	Tab       = "\t"
	Backspace = "\x7f"
	Up        = "\x1b[A"
	Down      = "\x1b[B"
	Right     = "\x1b[C"
	Left      = "\x1b[D"
	PageUp    = "\x1b[5~"
	PageDown  = "\x1b[6~"
	F11       = "\x1b[23~"
)

// Ctrl is what a terminal sends for Ctrl and a letter.
func Ctrl(letter byte) string { return string(rune(letter & 0x1f)) }

// Options describes the terminal and the program's surroundings.
type Options struct {
	Cols, Rows int      // 120 x 40 when zero
	Dir        string   // working directory; the test's own when empty
	Env        []string // os.Environ() when nil
	// Timeout bounds WaitFor and Exit; 10 seconds when zero.
	Timeout time.Duration
	// Grace is how long Stop waits after asking before it forces the
	// program to end; 2 seconds when zero.
	Grace time.Duration
}

// Identity names one process for good: a PID alone may be reused.
type Identity struct {
	PID   int
	Start string // the kernel's own start value
}

// Terminal is a running program and the screen it paints.
type Terminal struct {
	t     testing.TB
	opts  Options
	id    Identity
	name  string
	done  chan struct{} // the program was reaped; state is set
	state *os.ProcessState

	stopRead chan struct{}
	readDone chan struct{}

	mu     sync.Mutex // guards what follows
	master int        // -1 once closed
	screen *screen
}

// Start runs a program on a new terminal. The test fails if it cannot start,
// and stops it at the end.
func Start(t testing.TB, opts Options, path string, args ...string) *Terminal {
	t.Helper()
	if opts.Cols == 0 {
		opts.Cols = 120
	}
	if opts.Rows == 0 {
		opts.Rows = 40
	}
	if opts.Timeout == 0 {
		opts.Timeout = 10 * time.Second
	}
	if opts.Grace == 0 {
		opts.Grace = 2 * time.Second
	}
	if opts.Env == nil {
		opts.Env = os.Environ()
	}
	term, err := start(t, opts, path, args)
	if err != nil {
		t.Fatalf("start %s on a pseudo-terminal: %v", path, err)
	}
	t.Cleanup(func() {
		if err := term.Stop(); err != nil {
			t.Errorf("stop %s: %v", path, err)
		}
	})
	return term
}

func start(t testing.TB, opts Options, path string, args []string) (*Terminal, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	defer slave.Close()
	term := &Terminal{t: t, opts: opts, name: path, master: master, done: make(chan struct{}),
		stopRead: make(chan struct{}), readDone: make(chan struct{})}
	term.screen = newScreen(opts.Cols, opts.Rows, func(s string) { _ = term.write(s) })
	if err := setSize(master, opts.Cols, opts.Rows); err != nil {
		_ = unix.Close(master)
		return nil, err
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = opts.Dir
	// The program must not believe it runs inside somebody's multiplexer.
	cmd.Env = append(slices.DeleteFunc(slices.Clone(opts.Env), func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"TMUX", "TMUX_PANE", "COLUMNS", "LINES", "TERM"}, key)
	}), "TERM=xterm-256color")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	// A session of its own makes the program the leader of a process group,
	// so a signal to the group also reaches the children it left there.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		_ = unix.Close(master)
		return nil, err
	}
	term.id.PID = cmd.Process.Pid
	// Nothing has reaped the program yet, so this reads the right process.
	term.id.Start, err = startOf(term.id.PID)
	go term.read()
	go func() {
		_ = cmd.Wait()
		term.state = cmd.ProcessState
		close(term.done)
	}()
	if err != nil {
		_ = cmd.Process.Kill()
		<-term.done
		term.closeTerminal()
		return nil, err
	}
	return term, nil
}

// Identity is the program's PID and start value. Start is empty if the
// program ended before it could be read.
func (term *Terminal) Identity() Identity { return term.id }

// Text is the screen: one line per row, trailing blanks cut.
func (term *Terminal) Text() string {
	term.mu.Lock()
	defer term.mu.Unlock()
	return term.screen.text()
}

// ModesOn lists the private terminal modes the program has switched on and not
// off again. "25" stands for a hidden cursor.
func (term *Terminal) ModesOn() []string {
	term.mu.Lock()
	defer term.mu.Unlock()
	var on []string
	for mode, set := range term.screen.modes {
		if set {
			on = append(on, mode)
		}
	}
	slices.Sort(on)
	return on
}

// Row is one line of Text, counted from zero.
func (term *Terminal) Row(y int) string {
	term.t.Helper()
	rows := strings.Split(term.Text(), "\n")
	if y < 0 || y >= len(rows) {
		term.t.Fatalf("row %d of a %d-row screen", y, len(rows))
	}
	return rows[y]
}

// Cell is the character at a column and row, counted from zero, with its
// colours and attributes.
func (term *Terminal) Cell(x, y int) Cell {
	term.t.Helper()
	term.mu.Lock()
	defer term.mu.Unlock()
	if x < 0 || y < 0 || x >= term.screen.cols || y >= term.screen.rows {
		term.t.Fatalf("cell %d,%d of a %dx%d screen", x, y, term.screen.cols, term.screen.rows)
	}
	return term.screen.grid[y][x]
}

// Type sends text or keys to the program.
func (term *Terminal) Type(keys ...string) {
	term.t.Helper()
	for _, key := range keys {
		if err := term.write(key); err != nil {
			term.t.Fatalf("type %q: %v", key, err)
		}
	}
}

// Resize changes the terminal's size; the kernel tells the program.
func (term *Terminal) Resize(cols, rows int) {
	term.t.Helper()
	term.mu.Lock()
	defer term.mu.Unlock()
	term.screen.resize(cols, rows)
	if err := setSize(term.master, cols, rows); err != nil {
		term.t.Fatalf("resize to %dx%d: %v", cols, rows, err)
	}
}

// WaitFor waits until the screen satisfies ok and returns it. The test fails
// with the last screen when that does not happen in time.
func (term *Terminal) WaitFor(what string, ok func(screen string) bool) string {
	term.t.Helper()
	deadline := time.Now().Add(term.opts.Timeout)
	for {
		text := term.Text()
		if ok(text) {
			return text
		}
		if time.Now().After(deadline) {
			term.t.Fatalf("%s: never seen; the screen shows:\n%s", what, text)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// WaitText waits until the screen contains a text.
func (term *Terminal) WaitText(want string) string {
	term.t.Helper()
	return term.WaitFor(fmt.Sprintf("text %q", want), func(s string) bool { return strings.Contains(s, want) })
}

// Exit waits until the program ends by itself and returns its exit code, or
// -1 when a signal ended it. The screen then holds everything it wrote.
func (term *Terminal) Exit() int {
	term.t.Helper()
	select {
	case <-term.done:
	case <-time.After(term.opts.Timeout):
		term.t.Fatalf("%s is still running; the screen shows:\n%s", term.name, term.Text())
	}
	select { // a child left behind may keep the terminal open
	case <-term.readDone:
	case <-time.After(time.Second):
	}
	return term.state.ExitCode()
}

// Stop ends the program if it still runs, and everything it started: it asks
// first, then forces what is left, also a tool with a session of its own or one
// that ignores the request. It signals only processes whose PID and start value
// it has read. What a program left behind that ended by itself is not looked
// for, and neither is a tool whose parent had already ended; a test of clean-up
// checks those itself. Calling it again does nothing.
func (term *Terminal) Stop() error {
	defer term.closeTerminal()
	select {
	case <-term.done:
		return nil
	default:
	}
	program := processgroup.Reference{PID: term.id.PID, Start: term.id.Start}
	var started []processgroup.Reference
	if program.Start != "" {
		var err error
		// Read now: without its parent a tool cannot be told from a stranger.
		if started, err = processgroup.Descendants(program); err != nil {
			return errors.Join(err, term.stopProgram())
		}
	}
	if err := term.stopProgram(); err != nil || len(started) == 0 {
		return err
	}
	left, err := processgroup.StopOwned(program, processgroup.StopOptions{Known: started, Grace: term.opts.Grace})
	if err != nil {
		return fmt.Errorf("%d processes of %s still run: %w", len(left), term.name, err)
	}
	return nil
}

// stopProgram ends the program itself; the request also goes to its group.
func (term *Terminal) stopProgram() error {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		select {
		case <-term.done:
			return nil
		default:
		}
		if err := signalGroup(term.id, sig); err != nil {
			return err
		}
		select {
		case <-term.done:
			return nil
		case <-time.After(term.opts.Grace):
		}
	}
	return fmt.Errorf("process %d did not end after it was killed", term.id.PID)
}

// signalGroup signals the process group a process leads, after checking that
// the PID still belongs to that process. A process that is gone is no error.
func signalGroup(id Identity, sig syscall.Signal) error {
	now, err := startOf(id.PID)
	if err != nil {
		return err
	}
	if now == "" {
		return nil
	}
	if id.PID <= 1 || now != id.Start {
		return fmt.Errorf("process %d is not the one that was started; not signalled", id.PID)
	}
	if err := syscall.Kill(-id.PID, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

func (term *Terminal) write(s string) error {
	for data := []byte(s); len(data) > 0; {
		n, err := unix.Write(term.master, data)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

// read keeps the screen up to date. It never stops reading while the program
// runs, because a program blocks on a full terminal. The timeout lets Stop
// end it even when a leftover child still holds the terminal.
func (term *Terminal) read() {
	defer close(term.readDone)
	buf := make([]byte, 64<<10)
	for {
		select {
		case <-term.stopRead:
			return
		default:
		}
		var ready unix.FdSet
		ready.Set(term.master)
		n, err := unix.Select(term.master+1, &ready, nil, nil, &unix.Timeval{Usec: 100_000})
		if errors.Is(err, syscall.EINTR) || err == nil && n == 0 {
			continue
		}
		if err == nil {
			n, err = unix.Read(term.master, buf)
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil || n <= 0 {
			return // the program closed the terminal: EIO on Linux, no data on macOS
		}
		term.mu.Lock()
		term.screen.feed(buf[:n])
		term.mu.Unlock()
	}
}

func (term *Terminal) closeTerminal() {
	term.mu.Lock()
	closed := term.master < 0
	term.mu.Unlock()
	if closed {
		return
	}
	close(term.stopRead)
	<-term.readDone
	term.mu.Lock()
	defer term.mu.Unlock()
	_ = unix.Close(term.master)
	term.master = -1
}

func setSize(fd, cols, rows int) error {
	return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
}
