package cli

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// bugReportDir is where failure records, the crash file and saved reports
// live; tests point it at a temporary folder.
var bugReportDir = bugreport.Dir

func bugRing() (*bugreport.Ring, error) {
	dir, err := bugReportDir()
	if err != nil {
		return nil, err
	}
	return &bugreport.Ring{Dir: dir}, nil
}

// failureHint is the one line a real failure gets. Usage errors, refusals
// and approvals never get an id: people would learn to ignore it.
const failureHint = "Error %s. To report it: marshal report"

// machineFacing is output a program reads: --json and the MCP paths never
// get the hint or the next-start notice.
func (c *command) machineFacing(args []string) bool {
	return c.json || (len(args) > 0 && args[0] == "mcp")
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// reportFailure records a reportable failure and prints its hint. Other
// errors are left alone. A record that cannot be written costs only the id.
func (c *command) reportFailure(args []string, err error) bool {
	failure, ok := bugreport.AsReportable(err)
	if !ok || c.tuiChild {
		// The launcher of an in-tmux control centre records its failed
		// exit with the kept stderr; a second record would double count.
		return false
	}
	ring, ringErr := bugRing()
	if ringErr != nil {
		return false
	}
	code := failure.ExitCode
	if code == 0 {
		code = exitCode(err)
	}
	source := failure.Source
	if source == "" {
		source = bugreport.SourceError
	}
	root := failure.ProjectRoot
	if root == "" {
		root = c.canonicalRoot(context.Background())
	}
	blocked := failure.AutoReportBlocked
	if failure.At.IsZero() {
		blocked = blocked || c.crashReportOptOut()
	}
	record, added, recordErr := ring.RecordWithStatus(bugreport.Failure{
		Kind: failure.Kind, ErrorClass: failure.ErrorClass, Command: firstArg(args),
		ExitCode: code, Source: source, Stack: failure.Stack, ProjectRoot: root, At: failure.At, AutoReportBlocked: blocked, TUIInstance: failure.TUIInstance,
	})
	if recordErr != nil {
		return false
	}
	c.failureID = record.ID
	if !c.supervisedCrash && !c.machineFacing(args) && (added || source != bugreport.SourceTUIChild) {
		fmt.Fprintf(c.stderr, failureHint+"\n", record.ID)
	}
	return added
}

// reportPanic records a panic recovered at the CLI entry before it is
// raised again, so even a one-shot command's crash can be reported.
func (c *command) reportPanic(args []string, value any) {
	defer func() { _ = recover() }() // reporting must never mask the panic
	if c.tuiChild {
		return
	}
	ring, err := bugRing()
	if err != nil {
		return
	}
	record, err := ring.Record(bugreport.Failure{
		Kind: bugreport.KindPanic, ErrorClass: bugreport.ClassifyRecovered(value), Command: firstArg(args),
		ExitCode: 2, Source: bugreport.SourceRecover, Stack: bugreport.StackFromTrace(string(debug.Stack())), ProjectRoot: c.canonicalRoot(context.Background()),
		AutoReportBlocked: c.crashReportOptOut(),
	})
	if err != nil || c.machineFacing(args) {
		return
	}
	fmt.Fprintf(c.stderr, "Marshal crashed. "+failureHint+"\n", record.ID)
}

// startsSession is a command a person runs to open or prepare work, where a
// one-line notice about the last crash belongs.
func startsSession(args []string) bool {
	if len(args) > 1 && args[0] == "tui" && args[1] == telemetryChildFlag {
		return false
	}
	return showsHostNotice(args)
}

// crashNotices turns crashes the runtime wrote since the last start into
// records and mentions each once.
func (c *command) crashNotices(ctx context.Context) {
	ring, err := bugRing()
	if err != nil {
		return
	}
	_, _ = ring.ImportCrashes()
	notices, err := ring.TakeProjectNotices(c.canonicalRoot(ctx))
	if err != nil {
		return
	}
	for i, notice := range notices {
		if i == 3 {
			break
		}
		fmt.Fprintf(c.stderr, "Marshal crashed last time (%s). Run `marshal report`.\n", notice.ID)
	}
}

func (c *command) crashReportOptOut() bool {
	sender := c.crashSender()
	return sender == nil || !sender.Enabled() || sender.Consent() == settingscatalog.CrashReportsNever
}

// captureCrashes sends a long-lived process's fatal errors to the shared
// crash file. Only the control centre and `marshal serve` call it.
func (c *command) captureCrashes(kind, root string) func() {
	dir, err := bugReportDir()
	if err != nil {
		return func() {}
	}
	sender := c.crashSender()
	instance := ""
	if c.tuiChild {
		instance = os.Getenv(centreInstanceEnv)
	}
	stop, err := bugreport.EnableCrashOutputForInstance(dir, kind, root, instance, sender != nil && sender.Enabled())
	if err != nil {
		return func() {}
	}
	return stop
}
