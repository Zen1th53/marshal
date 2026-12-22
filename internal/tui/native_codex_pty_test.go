//go:build linux

package tui

import (
	"os/exec"
	"testing"
)

func TestPTYInstalledNativeCodexHelp(t *testing.T) {
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("Codex CLI not installed")
	}
	// Verify the actual installed CLI without touching account history or
	// sending a prompt to a paid model.
	t.Setenv("CODEX_HOME", t.TempDir())
	s := startTUI(t, 40, 160)
	s.sendLine("/codex cli --help")
	s.mustSee("Codex CLI")
	s.mustSee("Codex exited.")
	s.sendLine("/status")
	s.mustSee("Run:")
}
