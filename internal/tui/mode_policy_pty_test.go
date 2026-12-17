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
		terminal.sendLine(cmd)
		terminal.mustSee(`Unknown command "` + cmd + `"`)
	}
}
