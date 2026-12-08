package app

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestTerminalFindingCheckCouldNotRun(t *testing.T) {
	for _, code := range []int{127, 126, -1} {
		command := "python -m pytest"
		h := marshal.HandIn{
			CheckResults:    []marshal.CheckResult{{Command: command}},
			RuntimeObserved: []marshal.CommandRecord{{Command: command, ExitCode: code}},
		}
		if got := observedCheckExits(h); !strings.Contains(got, "check could not run") || !strings.Contains(got, command) {
			t.Errorf("exit %d check launch report = %q", code, got)
		}
	}
}

func TestTerminalFindingPythonDraftPreference(t *testing.T) {
	needsDefault := "python -m pytest -q"
	ownerCommand := "python -m unittest tests"
	proposal := marshalTaskProposal{Tasks: []marshalProposedTask{{Checks: []marshalProposedCheck{
		{Command: needsDefault}, {Command: ownerCommand},
	}}}}
	lookPath := func(command string) (string, error) {
		if command == "python3" {
			return "/usr/bin/python3", nil
		}
		return "", exec.ErrNotFound
	}
	preferPython3ForDraft(&proposal, "Run "+ownerCommand, lookPath)
	checks := proposal.Tasks[0].Checks
	if checks[0].Command != "python3 -m pytest -q" || checks[1].Command != ownerCommand {
		t.Fatalf("draft checks = %+v", checks)
	}
}
