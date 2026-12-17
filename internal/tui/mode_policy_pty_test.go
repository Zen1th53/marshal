//go:build linux

package tui

import (
	"testing"
)

func TestPTYRejectsRemovedCommands(t *testing.T) {
	bin := buildMarshalBinary(t)
	sweepWorkEnvironment(t)
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	project := initProject(t, bin)
	t.Chdir(project)
	terminal := startFrozenTUIInProject(t, 40, 200, bin, project, "tui", "SESSION-pty-mode")
	terminal.mustSee("Marshal")
	for _, cmd := range []string{"/budget", "/sandbox", "/optimization", "/mode", "/ultra", "/fingerprint", "/runtime", "/reinjection", "/blind", "/termination", "/context"} {
		// Esc closes the completion menu first: with it open, Enter on "/mode"
		// takes the highlighted "/model" instead of running what was typed.
		terminal.send(cmd)
		terminal.send("\x1b")
		terminal.sendLine("")
		terminal.mustSee(`Unknown command "` + cmd + `"`)
	}
}
