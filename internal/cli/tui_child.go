package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func tuiChildPaths(root string) (string, string) {
	return statepath.Path(root, "logs", "tui-child.stderr"), statepath.Path(root, "logs", "tui-child.status")
}

// prepareTUIChild captures stderr and the actual child's status, rather than
// tmux attach's status (which is zero even when the pane failed). The shell
// records status before the pane exits, so tmux attach returning
// cannot race the report. Keep it across detach for the next attachment.
// The shell's own stderr is closed after the arguments are read: a child ended
// by a signal would otherwise make the shell print "Killed" or "Terminated"
// into the pane, next to the one line Marshal prints about the exit.
func (c *command) prepareTUIChild(ctx context.Context, root string, argv []string) ([]string, error) {
	sender := c.crashSender()
	if c.reportFailure([]string{"tui"}, tuiChildResult(root, nil)) && sender != nil {
		sender.FlushAsync(ctx)
	}
	return prepareTUIChild(root, argv, sender != nil && sender.Enabled())
}

func prepareTUIChild(root string, argv []string, reportsEnabled bool) ([]string, error) {
	reason, status := tuiChildPaths(root)
	if err := os.MkdirAll(filepath.Dir(reason), 0700); err != nil {
		return nil, err
	}
	// The last runs are kept (current, .1, .2) instead of deleted, so
	// `marshal report` can still show why the control centre exited after
	// it was opened again.
	for _, path := range []string{reason, status} {
		if err := keepTUIChildGenerations(path); err != nil {
			return nil, fmt.Errorf("keep TUI child report: %w", err)
		}
	}
	reporting := "reports-disabled"
	if reportsEnabled {
		reporting = "reports-enabled"
	}
	// Pass every path and argument as a positional parameter, never shell text.
	return append([]string{"/bin/sh", "-c", `umask 077
reason=$1; status=$2; reporting=$3; shift 3
exec 2>/dev/null
trap ':' HUP TERM
"$@" 2>"$reason"
code=$?
printf '%s\n%s\n%s\n' "$code" "$reporting" "$MARSHAL_TUI_INSTANCE" >"$status.tmp"
mv -f -- "$status.tmp" "$status"
exit "$code"`, "marshal-tui-child", reason, status, reporting}, argv...), nil
}

// keepTUIChildGenerations shifts path to path.1 and path.1 to path.2,
// dropping the oldest, so bugreport.TUIChildKeep runs are kept.
func keepTUIChildGenerations(path string) error {
	generation := func(i int) string {
		if i == 0 {
			return path
		}
		return fmt.Sprintf("%s.%d", path, i)
	}
	if err := os.Remove(generation(bugreport.TUIChildKeep - 1)); err != nil && !os.IsNotExist(err) {
		return err
	}
	for i := bugreport.TUIChildKeep - 2; i >= 0; i-- {
		if err := os.Rename(generation(i), generation(i+1)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// reportableTUIChild marks a failed control-centre exit for a problem
// report: a Go panic in its stderr is a panic with its class and Marshal
// frames, anything else is an abnormal exit. The stderr text itself is not
// recorded.
func reportableTUIChild(code int, reason []byte, err error) *bugreport.Error {
	if crashes := bugreport.ParseCrashes(string(reason)); len(crashes) > 0 {
		return &bugreport.Error{Kind: bugreport.KindPanic, ErrorClass: crashes[0].ErrorClass, ExitCode: code, Source: bugreport.SourceTUIChild, Stack: crashes[0].Stack, Err: err}
	}
	return &bugreport.Error{Kind: bugreport.KindTUIExit, ErrorClass: "exit_" + strconv.Itoa(code), ExitCode: code, Source: bugreport.SourceTUIChild, Err: err}
}

func tuiChildResult(root string, attachErr error) error {
	result, _ := tuiChildInstanceResult(root, "", attachErr)
	return result
}

// tuiChildInstanceResult finds status written by the specified child. The
// empty instance is used for status from a legacy session.
func tuiChildInstanceResult(root, instance string, attachErr error) (error, bool) {
	for _, paths := range bugreport.TUIChildGenerations(root) {
		result, found := readTUIChildResult(root, instance, paths.Stderr, paths.Status, attachErr)
		if found || instance == "" {
			return result, found
		}
	}
	return attachErr, false
}

func readTUIChildResult(root, instance, reasonPath, statusPath string, attachErr error) (error, bool) {
	status, err := os.Open(statusPath)
	if os.IsNotExist(err) {
		// A user may detach while the child is still running.
		return attachErr, false
	}
	if err != nil {
		return fmt.Errorf("read TUI child status: %w", err), false
	}
	defer status.Close()
	data, err := io.ReadAll(io.LimitReader(status, 128))
	if err != nil {
		return fmt.Errorf("read TUI child status: %w", err), false
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if instance != "" && (len(lines) < 3 || lines[2] != instance) {
		return attachErr, false
	}
	code, reportsEnabled, err := bugreport.ParseTUIChildStatus(data)
	if err != nil {
		return fmt.Errorf("invalid TUI child status %q", data), true
	}
	if code == 0 {
		return attachErr, true
	}
	reason, err := os.ReadFile(reasonPath)
	if code == bugreport.TUIChildRefused {
		if text := strings.TrimSpace(string(reason)); text != "" {
			return errors.New(text), true
		}
		return errors.New("Marshal could not open this project."), true
	}
	var exitErr error
	switch {
	case err != nil:
		exitErr = fmt.Errorf("MARSHAL TUI child exited with status %d; read failure reason: %w", code, err)
	case strings.TrimSpace(string(reason)) != "":
		exitErr = fmt.Errorf("MARSHAL TUI child exited with status %d: %s", code, strings.TrimSpace(string(reason)))
	default:
		exitErr = fmt.Errorf("MARSHAL TUI child exited with status %d in %q; run `marshal doctor` for details", code, root)
	}
	if !bugreport.FailedTUIChildExit(code) {
		return fmt.Errorf("Marshal stopped (status %d). Your work is kept. Run marshal here to start again.", code), true
	}
	failure := reportableTUIChild(code, reason, exitErr)
	failure.ProjectRoot = root
	if len(lines) >= 3 {
		failure.TUIInstance = lines[2]
	}
	if info, err := status.Stat(); err == nil {
		failure.At = info.ModTime()
	}
	failure.AutoReportBlocked = !reportsEnabled || failure.At.IsZero()
	return failure, true
}
