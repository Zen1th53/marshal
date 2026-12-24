package mcp

import (
	"os"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/scriptadapters"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

// TestMain keeps tests away from tmux: TMUX is removed, TMUX_TMPDIR is
// private, and the tmux on PATH is a stand-in that fails the package when
// anything calls it.
func TestMain(m *testing.M) {
	scriptadapters.Use()
	os.Exit(tmuxshim.Main(m))
}
