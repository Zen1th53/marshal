package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/opencodecli"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// StartWithNativeOpenCode opens OpenCode after MARSHAL owns the terminal.
func (w *Workspace) StartWithNativeOpenCode(args []string) {
	w.StartWithNativeCodex(args)
	w.nativeStartupProvider = "opencode"
}

func openCodeUsesModelPreference(args []string) bool {
	for _, arg := range args {
		if arg == "-m" || arg == "--model" || strings.HasPrefix(arg, "--model=") {
			return false
		}
	}
	return len(args) == 0 || args[0] == "--continue" || args[0] == "--session" || args[0] == "--fork"
}

// openCodeOffersStandalone reports whether the installed OpenCode runs a
// private server with --standalone; tests replace it.
var openCodeOffersStandalone = func(ctx context.Context, binary string) bool {
	path, err := exec.LookPath(binary)
	if err != nil {
		return false
	}
	c, err := opencodecli.ProbeContract(ctx, path)
	return err == nil && c.Standalone
}

// openCodeOwnServerArgs starts an interactive OpenCode on a private server
// (--standalone) when the CLI offers one. Without it a 2.x TUI joins the
// shared background service, which never reads this launch's
// OPENCODE_CONFIG_CONTENT: the chat then ran the service's model instead of
// the one chosen, and had no Marshal MCP tools or instructions. A launch
// that names its own server or starts a subcommand is left as it is.
func openCodeOwnServerArgs(ctx context.Context, binary string, args []string) []string {
	for _, a := range args {
		if a == "--standalone" || a == "--server" || strings.HasPrefix(a, "--server=") {
			return args
		}
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args
	}
	if !openCodeOffersStandalone(ctx, binary) {
		return args
	}
	return append([]string{"--standalone"}, args...)
}

type openCodeSession struct {
	ID        string `json:"id"`
	Updated   int64  `json:"updated"`
	Directory string `json:"directory"`
}

func newOpenCodeHistoryWatch(binary, root string) *nativeHistoryWatch {
	watch := newNativeHistoryWatch("", root)
	watch.captureTools = true
	// The store is read while the session runs; the export below is the
	// fallback for a store whose shape has moved. Both are set, and sync picks
	// between them.
	if dbPath, err := openCodeDBPath(); err == nil {
		watch.openCodeDB = dbPath
	}
	watch.openCodeRun = func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.WaitDelay = 100 * time.Millisecond
		cmd.Dir = root
		cleanup, err := workerlaunch.Prepare(cmd)
		if err != nil {
			return nil, err
		}
		defer cleanup()
		out, err := cmd.Output()
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return nil, fmt.Errorf("opencode %v: %s", args, exitErr.Stderr)
			}
			return nil, err
		}
		return out, nil
	}
	return watch
}

func (w *nativeHistoryWatch) primeOpenCode() error {
	capture, err := w.sharedCapture()
	if err != nil {
		return err
	}
	err = capture.Baseline(context.Background())
	w.seen = capture.SeenIndex()
	w.indexSaved, w.indexDirty = capture.IndexState()
	return err
}
