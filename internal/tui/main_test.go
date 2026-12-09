package tui

import (
	"fmt"
	"os"
	"testing"

	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/tmux/tmuxtest"
)

// TestMain keeps tests off the production Community Cloud. The PTY tests run
// the real binary in scratch projects and it inherits this environment; with
// the default endpoint each of them registered a new installation with the
// live service. A test that needs a Cloud sets its own endpoint.
func TestMain(m *testing.M) {
	// No automatic crash report question from the developer's own failure
	// records or preferences; crash_reports_test.go sets its own sender.
	crashAskParts.sender = func() *crashsend.Sender { return nil }
	if os.Getenv("MARSHAL_CLOUD_ENDPOINT") == "" {
		_ = os.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	}
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") == "" {
		// The Board lists agy's models in the background; tests that count
		// every provider call must not see it.
		_ = os.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	}
	// /report saves into a temporary folder, never the tester's
	// ~/Library/Logs/Marshal; the PTY binaries inherit it.
	if os.Getenv("MARSHAL_TEST_REPORT_DIR") == "" {
		reports, err := os.MkdirTemp("", "marshal-tui-reports-")
		if err != nil {
			fmt.Fprintln(os.Stderr, "TUI test report isolation failed:", err)
			os.Exit(1)
		}
		_ = os.Setenv("MARSHAL_TEST_REPORT_DIR", reports)
	}
	if os.Getenv("MARSHAL_NO_UPDATE_CHECK") == "" {
		_ = os.Setenv("MARSHAL_NO_UPDATE_CHECK", "1")
	}
	// The PTY tests drive the real binary with keys sent right after start;
	// the opening animation would consume the first one (as it must for a
	// person). Its own tests clear this with t.Setenv.
	if os.Getenv("MARSHAL_REDUCED_MOTION") == "" {
		_ = os.Setenv("MARSHAL_REDUCED_MOTION", "1")
	}
	// Never reach a person's tmux server. The PTY and tmux tests start real
	// sessions; a worker or developer running this suite inside Marshal (or
	// any tmux) would otherwise create and respawn panes in that live server.
	// Helper processes re-run this binary and inherit the parent's directory.
	_ = os.Unsetenv("TMUX")
	_ = os.Unsetenv("TMUX_PANE")
	tmuxCleanup := func() {}
	if os.Getenv("MARSHAL_TUI_TEST_TMUX") == "" {
		// Private TMUX_TMPDIR on a short base (Unix socket limit) plus a tmux
		// guard first on PATH that refuses server-wide commands without -S.
		cleanup, err := tmuxtest.Isolate()
		if err != nil {
			fmt.Fprintln(os.Stderr, "TUI test tmux isolation failed:", err)
			os.Exit(1)
		}
		tmuxCleanup = cleanup
		_ = os.Setenv("MARSHAL_TUI_TEST_TMUX", os.Getenv("TMUX_TMPDIR"))
	}
	cleanup, err := isolateOrdinaryTestProviderPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "TUI test provider isolation failed:", err)
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	tmuxCleanup()
	os.Exit(code)
}
