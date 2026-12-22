//go:build linux

package tui

import (
	"os/exec"
	"testing"
)

func TestPTYInstalledNativeClaudeHelp(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("Claude CLI not installed")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	s := startFrozenTUICommand(t, 40, 160, "claude", "--help")
	s.mustSee("--permission-mode")
	s.mustSee("Claude exited.")
	s.sendLine("/status")
	s.mustSee("Run:")
}
