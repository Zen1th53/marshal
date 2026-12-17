//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"testing"
)

// The real binary selects a Codex model through the operator boundary,
// validated against a catalog from a provider double, and reads it back.
func TestPTYModelAndEffortApplyToFutureRuns(t *testing.T) {
	bin := buildMarshalBinary(t)
	sweepWorkEnvironment(t)
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	doubles := t.TempDir()
	script := roleCLI("codex-cli 0.169.0") + "exit 1\n"
	if err := os.WriteFile(filepath.Join(doubles, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", doubles+string(os.PathListSeparator)+os.Getenv("PATH"))
	project := initProject(t, bin)
	t.Chdir(project)

	terminal := startFrozenTUIInProject(t, 40, 200, bin, project, "tui", "SESSION-pty-model")
	terminal.mustSee("Marshal")
	terminal.sendLine("/model select codex gpt-unknown")
	terminal.mustSee("NOT applied")
	terminal.sendLine("/model select codex gpt-6.2-sol")
	terminal.mustSee("Future governed codex runs will use gpt-6.2-sol (preference revision 1)")
	// Since v0.9.0 /model show lists the governed preference as
	// "<model> · effort <effort>" (v0.9.3: one model-and-effort choice).
	terminal.sendLine("/model show")
	terminal.mustSee("gpt-6.2-sol · effort provider default")
	terminal.sendLine("/model select gemini some-model")
	terminal.mustSee("gemini runs do not read a model preference")
	// Since v0.9.3 /effort is one model-and-effort choice: the worker
	// choice check refuses an effort the model does not list, and names
	// the ones it does.
	terminal.sendLine("/effort xhigh")
	terminal.mustSee(`codex gpt-6.2-sol does not know effort "xhigh"; it knows: low, high`)
	terminal.sendLine("/effort high")
	terminal.mustSee("Future governed Codex runs of gpt-6.2-sol will request high (preference revision 2)")
	// Bare /effort shows the one choice (v0.9.3).
	terminal.sendLine("/effort")
	terminal.mustSee("gpt-6.2-sol · effort high")
}
