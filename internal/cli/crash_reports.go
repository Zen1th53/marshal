package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// crashFlushWait bounds how long a finishing command waits for a crash
// report it started sending. It is only ever waited for when a report was
// queued; an ordinary run waits for nothing.
const crashFlushWait = 1500 * time.Millisecond

// crashPromptTerminal decides whether the crash report question may be
// asked on this terminal; tests replace it.
var crashPromptTerminal = func(c *command) bool { return c.isInteractiveTerminal() }

// crashSenderFor is the automatic crash report sender for the
// problem-report folder; tests replace it.
var crashSenderFor = func(dir string) *crashsend.Sender {
	return crashsend.New(dir, cloudClientVersion(Version))
}

// crashSender is this process's sender, nil when there is no folder.
func (c *command) crashSender() *crashsend.Sender {
	if c.crashReports != nil {
		return c.crashReports
	}
	dir, err := bugReportDir()
	if err != nil {
		return nil
	}
	return crashSenderFor(dir)
}

// startCrashReports runs at the start of a command a person runs to open or
// prepare work. Under always it queues what no hook could (a crash the
// runtime wrote) and sends the queue in the background. Under ask, a
// terminal is asked once about a new failure, except when the control centre
// is starting: the TUI asks on its home, or afterFailure asks here when it
// does not start. Without a terminal nothing is asked and nothing is sent.
func (c *command) startCrashReports(ctx context.Context, s *crashsend.Sender, args []string) {
	if s == nil || !s.Enabled() {
		return
	}
	_, _ = s.Catchup()
	if !startsControlCenter(args) && crashPromptTerminal(c) {
		c.askCrashReports(ctx, s, "")
	}
	s.FlushAsync(ctx)
}

// afterFailure runs after a reportable failure was recorded. A control
// centre that failed to start, or whose TUI ended abnormally, cannot ask on
// its home, so the launcher's terminal asks now. Under always the hook has
// queued the record; it is sent in the background, and Execute waits for it
// at most crashFlushWait.
func (c *command) afterFailure(ctx context.Context, s *crashsend.Sender, args []string, err error) {
	if s == nil || c.tuiChild || c.machineFacing(args) {
		return
	}
	if _, ok := bugreport.AsReportable(err); !ok || !s.Enabled() {
		return
	}
	if startsControlCenter(args) && c.failureID != "" && crashPromptTerminal(c) {
		c.askCrashReports(ctx, s, c.failureID)
	}
	s.FlushAsync(ctx)
}

// startsControlCenter reports whether args open the TUI.
func startsControlCenter(args []string) bool {
	return len(args) == 0 || args[0] == "tui"
}

// askCrashReports is the one-time question about failures nobody has been
// asked about yet.
func (c *command) askCrashReports(ctx context.Context, s *crashsend.Sender, failureID string) {
	if s.Consent() != settingscatalog.CrashReportsAsk {
		return
	}
	pending, err := s.PendingForProject(c.canonicalRoot(ctx))
	pending = slices.DeleteFunc(pending, func(rec bugreport.FailureRecord) bool {
		return failureID != "" && rec.ID != failureID
	})
	if err != nil || len(pending) == 0 {
		return
	}
	prompt := func() {
		fmt.Fprintln(c.stderr, crashsend.Question(pending))
		fmt.Fprint(c.stderr, crashsend.TerminalChoices)
	}
	answer := ""
	if in, ok := c.stdin.(*os.File); ok {
		var ready bool
		answer, ready = readCrashKey(ctx, in, 30*time.Second, prompt)
		if !ready {
			return
		}
		fmt.Fprintln(c.stderr)
	} else {
		// The interactive terminal check only accepts files. The test seam
		// also permits an in-memory reader.
		prompt()
		answer = readLine(c.stdin)
	}
	choice := crashsend.ParseAnswer(answer)
	if err := s.Decide(choice, pending, "owner"); err != nil {
		fmt.Fprintln(c.stderr, "Could not save the crash report choice: "+err.Error())
		return
	}
	fmt.Fprintln(c.stderr, crashsend.Outcome(choice))
}

// readCrashKey borrows raw mode for a single answer and waits at most timeout.
// In raw mode Ctrl+C arrives as a byte even if main catches SIGINT.
func readCrashKey(ctx context.Context, in *os.File, timeout time.Duration, prompt func()) (string, bool) {
	fd := int(in.Fd())
	flags, err := unix.FcntlInt(in.Fd(), unix.F_GETFL, 0)
	if err != nil {
		return "", false
	}
	if flags&unix.O_NONBLOCK == 0 {
		if err := unix.SetNonblock(fd, true); err != nil {
			return "", false
		}
		defer unix.FcntlInt(in.Fd(), unix.F_SETFL, flags)
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", false
	}
	defer term.Restore(fd, state)
	prompt()
	return readCrashKeyFD(ctx, fd, timeout), true
}

func readCrashKeyFD(ctx context.Context, fd int, timeout time.Duration) string {
	return readKeyFD(ctx, fd, timeout, "aAyYtToOnN")
}

// readOfferKey is readCrashKey for the queued problem report offer: s, k or
// d, lower case.
func readOfferKey(ctx context.Context, in *os.File, timeout time.Duration, prompt func()) (string, bool) {
	fd := int(in.Fd())
	flags, err := unix.FcntlInt(in.Fd(), unix.F_GETFL, 0)
	if err != nil {
		return "", false
	}
	if flags&unix.O_NONBLOCK == 0 {
		if err := unix.SetNonblock(fd, true); err != nil {
			return "", false
		}
		defer unix.FcntlInt(in.Fd(), unix.F_SETFL, flags)
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", false
	}
	defer term.Restore(fd, state)
	prompt()
	return strings.ToLower(readKeyFD(ctx, fd, timeout, "sSkKdD")), true
}

// readKeyFD waits at most timeout for one of the accepted keys; Enter,
// Ctrl+C and Ctrl+D answer "".
func readKeyFD(ctx context.Context, fd int, timeout time.Duration, accepted string) string {
	deadline := time.Now().Add(timeout)
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	var key [1]byte
	for ctx.Err() == nil && time.Now().Before(deadline) {
		ms := min(100, int(time.Until(deadline).Milliseconds())+1)
		n, err := unix.Poll(fds, max(0, ms))
		if err == unix.EINTR || n == 0 && err == nil {
			continue
		}
		if err != nil || fds[0].Revents&unix.POLLIN == 0 {
			break
		}
		n, err = unix.Read(fd, key[:])
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			break
		}
		switch {
		case key[0] == '\r' || key[0] == '\n' || key[0] == 3 || key[0] == 4:
			return ""
		case strings.IndexByte(accepted, key[0]) >= 0:
			return string(key[:])
		}
	}
	return ""
}

// readLine reads one line a byte at a time, so nothing after it is taken
// from a later reader of the same input.
func readLine(r io.Reader) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	buf := make([]byte, 1)
	for i := 0; i < 256 && b.Len() < 64; i++ {
		n, err := r.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				break
			}
			b.WriteByte(buf[0])
		}
		if err != nil {
			break
		}
	}
	return strings.TrimSpace(b.String())
}
