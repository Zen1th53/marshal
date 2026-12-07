package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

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
		c.askCrashReports(s)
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
	if startsControlCenter(args) && crashPromptTerminal(c) {
		c.askCrashReports(s)
	}
	s.FlushAsync(ctx)
}

// startsControlCenter reports whether args open the TUI.
func startsControlCenter(args []string) bool {
	return len(args) == 0 || args[0] == "tui"
}

// askCrashReports is the one-time question about failures nobody has been
// asked about yet.
func (c *command) askCrashReports(s *crashsend.Sender) {
	if s.Consent() != settingscatalog.CrashReportsAsk {
		return
	}
	pending, err := s.Pending()
	if err != nil || len(pending) == 0 {
		return
	}
	fmt.Fprintln(c.stderr, crashsend.Question(pending))
	fmt.Fprint(c.stderr, crashsend.TerminalChoices)
	answer := readLine(c.stdin)
	choice := crashsend.ParseAnswer(answer)
	if err := s.Decide(choice, pending, "owner"); err != nil {
		fmt.Fprintln(c.stderr, "Could not save the crash report choice: "+err.Error())
		return
	}
	fmt.Fprintln(c.stderr, crashsend.Outcome(choice))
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
