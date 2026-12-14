package cli

import (
	"bytes"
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
	filter, err := os.Executable()
	if err != nil {
		return nil, err
	}
	reason, status := tuiChildPaths(root)
	if err := os.MkdirAll(filepath.Dir(reason), 0700); err != nil {
		return nil, err
	}
	// Older builds saved the entire refusal. Do not rotate those bytes
	// into another generation. Keep the status for detached clients.
	for _, generation := range bugreport.TUIChildGenerations(root) {
		b, err := os.ReadFile(generation.Status)
		if err != nil {
			continue
		}
		if code, _, _ := bugreport.ParseTUIChildStatus(b); code == bugreport.TUIChildRefused {
			data, err := os.ReadFile(generation.Stderr)
			if err == nil && string(data) != tuiRefusalMessage(data)+"\n" {
				if err := os.Remove(generation.Stderr); err != nil && !os.IsNotExist(err) {
					return nil, fmt.Errorf("discard old TUI refusal: %w", err)
				}
			}
		}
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
reason=$1; status=$2; reporting=$3; filter=$4; flag=$5; shift 5
exec 2>/dev/null
trap 'stopped=129' HUP
trap 'stopped=130' INT
trap 'stopped=143' TERM
pipe="$reason.$$.pipe"
mkfifo "$pipe" || exit 1
"$filter" "$flag" "$status.tmp" <"$pipe" >"$reason" &
reader=$!
exec 3>"$pipe"
rm -f -- "$pipe"
"$@" 2>&3 3>&-
code=${stopped:-$?}
printf '%s\n%s\n%s\n' "$code" "$reporting" "$MARSHAL_TUI_INSTANCE" >"$status.tmp"
exec 3>&-
wait "$reader"
mv -f -- "$status.tmp" "$status"
exit "$code"`, "marshal-tui-child", reason, status, reporting, filter, tuiDiagnosticFlag}, argv...), nil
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

const tuiDiagnosticFlag = "--marshal-internal-tui-diagnostic"

// Drain the pipe so a verbose child cannot block. The shell holds the
// write end until it has saved the exit status. Only a handled refusal
// needs a local explanation for the operator.
func filterTUIDiagnostic(in io.Reader, out io.Writer, status string) int {
	data, err := io.ReadAll(io.LimitReader(in, 64<<10))
	if err != nil {
		return 1
	}
	if _, err = io.Copy(io.Discard, in); err != nil {
		return 1
	}
	b, err := os.ReadFile(status)
	if err != nil {
		return 1
	}
	code, _, err := bugreport.ParseTUIChildStatus(b)
	if err != nil {
		return 1
	}
	switch {
	case code == bugreport.TUIChildRefused:
		_, err = fmt.Fprintln(out, tuiRefusalMessage(data))
	case bugreport.FailedTUIChildExit(code):
		if trace := bugreport.ReduceTraceback(string(data)); len(trace) > 0 {
			_, err = fmt.Fprintln(out, strings.Join(trace, "\n"))
		} else {
			_, err = fmt.Fprintln(out, tuiExitCause(data))
		}
	}
	if err != nil {
		return 1
	}
	return 0
}

// Return only fixed advice, including when reading an older reason file.
func tuiRefusalMessage(data []byte) string {
	first, _, _ := bytes.Cut(data, []byte("\n"))
	switch {
	case bytes.Contains(first, []byte("Marshal isn't set up in this project yet.")):
		if bytes.Contains(first, []byte("Run `marshal` here")) {
			return "Marshal isn't set up in this project yet. Run `marshal` here and it sets the project up."
		}
		return "Marshal isn't set up in this project yet. Run `marshal init` here."
	case bytes.Contains(first, []byte(heldElsewhereLine)):
		return heldElsewhereLine
	case bytes.Contains(first, []byte("permission denied")):
		return "Marshal could not open this project (permission denied). Check the project folder permissions."
	default:
		return "Marshal could not open this project. Run `marshal doctor` here to check the setup."
	}
}

// Only fixed labels cross the child boundary. Never turn free text (even
// apparently harmless words, identifiers or paths) into a payload token.
func tuiExitCause(reason []byte) string {
	first, _, _ := bytes.Cut(reason, []byte("\n"))
	line := string(first)
	line = strings.ToLower(strings.TrimSpace(line))
	if line == "" || line == "no_stderr" {
		return "no_stderr"
	}
	for _, rule := range []struct{ match, label string }{
		{"runtime close", "runtime_close"}, {"close runtime", "runtime_close"}, {"close marshal runtime", "runtime_close"},
		{"open marshal project", "runtime_open"}, {"runtime open", "runtime_open"}, {"open runtime", "runtime_open"},
		{"open database", "database_open"}, {"database is locked", "database_locked"}, {"database", "database"},
		{"read terminal input", "terminal_read"}, {"terminal", "terminal"}, {"tmux", "tmux"},
		{"permission denied", "permission_denied"}, {"no space left", "disk_full"}, {"no such file", "missing_file"},
		{"address already in use", "address_in_use"}, {"broken pipe", "broken_pipe"}, {"timeout", "timeout"},
		{"context deadline exceeded", "deadline"}, {"context canceled", "cancelled"},
	} {
		if line == rule.label || strings.Contains(line, rule.match) {
			return rule.label
		}
	}
	return "other"
}

// reportableTUIChild marks a failed control-centre exit for a problem
// report: a Go panic in its stderr is a panic with its class and Marshal
// frames, anything else is an abnormal exit. The stderr text itself is not
// recorded.
func reportableTUIChild(code int, reason []byte, err error) *bugreport.Error {
	if crashes := bugreport.ParseCrashes(string(reason)); len(crashes) > 0 {
		return &bugreport.Error{Kind: bugreport.KindPanic, ErrorClass: crashes[0].ErrorClass, ExitCode: code, Source: bugreport.SourceTUIChild, Stack: crashes[0].Stack, Err: err}
	}
	return &bugreport.Error{Kind: bugreport.KindTUIExit, ErrorClass: "exit_" + strconv.Itoa(code) + "." + tuiExitCause(reason), ExitCode: code, Source: bugreport.SourceTUIChild, Err: err}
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
	reason, _ := os.ReadFile(reasonPath)
	if code == bugreport.TUIChildRefused {
		return errors.New(tuiRefusalMessage(reason)), true
	}
	exitErr := fmt.Errorf("MARSHAL TUI child exited with status %d", code)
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
