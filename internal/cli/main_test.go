package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/tmux/tmuxtest"
)

// TestMain keeps tests off the production Community Cloud: commands that open
// a session would otherwise register a new installation with the live service
// from every scratch project. A test that needs a Cloud sets its own endpoint.
func TestMain(m *testing.M) {
	// Failure records, the crash file and reports never go to the real
	// home folder from a test.
	reports, err := os.MkdirTemp("", "marshal-cli-reports-")
	if err != nil {
		panic(err)
	}
	bugReportDir = func() (string, error) { return reports, nil }
	// The crash report choice is read from a temporary preferences file:
	// on macOS the user config folder ignores XDG_CONFIG_HOME, and a
	// developer's own "always" must not make tests send crash reports.
	crashPrefs := filepath.Join(reports, "preferences.json")
	crashSenderFor = func(dir string) *crashsend.Sender {
		s := crashsend.New(dir, cloudClientVersion(Version))
		s.PreferencesPath = func() (string, error) { return crashPrefs, nil }
		return s
	}
	// This binary is also the host that a test starts.
	if os.Getenv("MARSHAL_TEST_TUI_PROCESS") == "1" {
		os.Exit(Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	// Only a test that wants a real host starts one; see realHost.
	connectHost = func(context.Context, string, hostRequest) (hostAttachment, error) { return hostAttachment{}, nil }
	if os.Getenv("MARSHAL_CLOUD_ENDPOINT") == "" {
		_ = os.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	}
	config, err := os.MkdirTemp("", "marshal-cli-config-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("XDG_CONFIG_HOME", config)
	tmuxCleanup, err := tmuxtest.Isolate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "CLI test tmux isolation failed:", err)
		os.Exit(1)
	}
	cleanup, err := isolateOrdinaryTestProviderPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "CLI test provider isolation failed:", err)
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	tmuxCleanup()
	_ = os.RemoveAll(config)
	_ = os.RemoveAll(reports)
	os.Exit(code)
}
