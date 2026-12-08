//go:build linux

package tui

import (
	"testing"
)

// The legacy commands print the retirement note in the interactive terminal.
func TestPTYModeIsAPreferenceNotAnAuthority(t *testing.T) {
	bin := buildMarshalBinary(t)
	sweepWorkEnvironment(t)
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	project := initProject(t, bin)
	t.Chdir(project)
	terminal := startFrozenTUIInProject(t, 40, 200, bin, project, "tui", "SESSION-pty-mode")
	terminal.mustSee("Marshal")
	terminal.sendLine("/mode auto")
	terminal.mustSee("grants no authority")
	terminal.sendLine("/mode ultra")
	terminal.mustSee(retiredUltraNote)
	terminal.sendLine("/ultra stop")
	terminal.mustSee(retiredUltraNote)
}
