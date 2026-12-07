package cli

import (
	"fmt"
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
// records status before the pane exits, so attach returning after [exited]
// cannot race the report. Keep it across detach for the next attachment.
func prepareTUIChild(root string, argv []string) ([]string, error) {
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
	// Pass every path and argument as a positional parameter, never shell text.
	return append([]string{"/bin/sh", "-c", `umask 077
reason=$1; status=$2; shift 2
"$@" 2>"$reason"
code=$?
printf '%s\n' "$code" >"$status.tmp"
mv -f -- "$status.tmp" "$status"
exit "$code"`, "marshal-tui-child", reason, status}, argv...), nil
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

// userEndedTUIChild are the statuses of a child ended by a hangup, an
// interrupt or a termination signal (128+n): the person closed it, which is
// not a failure to report.
var userEndedTUIChild = map[int]bool{129: true, 130: true, 143: true}

// reportableTUIChild marks a failed control-centre exit for a problem
// report: a Go panic in its stderr is a panic with its class and Marshal
// frames, anything else is an abnormal exit. The stderr text itself is not
// recorded.
func reportableTUIChild(code int, reason []byte, err error) error {
	if userEndedTUIChild[code] {
		return err
	}
	if crashes := bugreport.ParseCrashes(string(reason)); len(crashes) > 0 {
		return &bugreport.Error{Kind: bugreport.KindPanic, ErrorClass: crashes[0].ErrorClass, ExitCode: code, Source: bugreport.SourceTUIChild, Stack: crashes[0].Stack, Err: err}
	}
	return &bugreport.Error{Kind: bugreport.KindTUIExit, ErrorClass: "exit_" + strconv.Itoa(code), ExitCode: code, Source: bugreport.SourceTUIChild, Err: err}
}

func tuiChildResult(root string, attachErr error) error {
	reasonPath, statusPath := tuiChildPaths(root)
	data, err := os.ReadFile(statusPath)
	if os.IsNotExist(err) {
		// A user may detach while the child is still running.
		return attachErr
	}
	if err != nil {
		return fmt.Errorf("read TUI child status: %w", err)
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return fmt.Errorf("invalid TUI child status %q", data)
	}
	if code == 0 {
		return attachErr
	}
	reason, err := os.ReadFile(reasonPath)
	if err != nil {
		return reportableTUIChild(code, nil, fmt.Errorf("MARSHAL TUI child exited with status %d; read failure reason: %w", code, err))
	}
	if detail := strings.TrimSpace(string(reason)); detail != "" {
		return reportableTUIChild(code, reason, fmt.Errorf("MARSHAL TUI child exited with status %d: %s", code, detail))
	}
	return reportableTUIChild(code, reason, fmt.Errorf("MARSHAL TUI child exited with status %d in %q; run `marshal doctor` for details", code, root))
}
