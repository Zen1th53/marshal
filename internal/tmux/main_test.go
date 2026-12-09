package tmux

import (
	"os"
	"testing"

	"github.com/Zen1th53/marshal/internal/tmux/tmuxtest"
)

// TestMain keeps every test in this package off the caller's tmux server:
// TMUX is scrubbed, TMUX_TMPDIR is private, and a guard tmux on PATH refuses
// server-wide commands that carry no explicit socket.
func TestMain(m *testing.M) { os.Exit(tmuxtest.Main(m)) }
