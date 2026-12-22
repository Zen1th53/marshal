package app

import (
	"os"
	"testing"

	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

// TestMain keeps tests away from tmux: TMUX is removed, TMUX_TMPDIR is
// private, and the tmux on PATH is a stand-in that fails the package when
// anything calls it.
func TestMain(m *testing.M) {
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") == "" {
		// A runtime that holds the owner lock starts the provider metadata
		// check, which runs every provider CLI on PATH (--version, codex
		// login status). Tests that count every provider call, or that run
		// on a machine with real CLIs, must not see it. Tests of the check
		// itself build it directly or clear this variable.
		_ = os.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	}
	os.Exit(tmuxshim.Main(m))
}
