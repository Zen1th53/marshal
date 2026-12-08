//go:build !governed

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestAutoImportSubmitsExactPlanWithoutWakingMarshal(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	w, rt := receiptTestWorkspace(t, "auto-plan-import")
	ctx := t.Context()
	s := rt.Marshal()
	draft, err := s.DraftFromProposal([]byte(`{"tasks":[{"id":"fix","title":"Fix a typo","worker":"codex","mode":"governed","depends_on":[],"paths":["README.md"],"criteria":["The typo is fixed"],"checks":[{"command":"true","criteria":["The typo is fixed"]}],"instructions":"Fix the typo","expected_output":"README.md corrected"}]}`), "codex")
	if err != nil {
		t.Fatal(err)
	}
	const id = "auto-import"
	imported, err := s.StartPlanningFromDraft(ctx, id, "Fix a typo", draft, marshal.Budget{})
	if err != nil {
		t.Fatal(err)
	}
	client := &mutationClient{}
	w.executionClient = client
	w.draftTell = func(text string) { t.Errorf("approval asked for a model reply: %s", text) }
	if result := w.finishPlanImport(ctx, s, id, imported); !strings.Contains(result, "submitted for automatic approval") {
		t.Fatal(result)
	}
	first := client.command
	op, ok := first.Operation.(control.MarshalApprove)
	if !ok || !op.Imported || first.TargetID != id || first.ExpectedRevision != 1 || op.Reviewed.PlanID != imported.PlanID || op.Reviewed.PlanVersion != imported.PlanVersion {
		t.Fatalf("import approval did not name the exact plan: %+v", first)
	}
	w.finishPlanImport(ctx, s, id, imported)
	if client.command != first {
		t.Fatalf("duplicate import changed the command: %+v vs %+v", client.command, first)
	}
	if _, err := s.Store.SetMarshalRun(ctx, s.ProjectID, id, imported, first.ExpectedRevision); err != nil {
		t.Fatal(err)
	}
	client.command = control.Command{}
	if result := w.finishPlanImport(ctx, s, id, imported); !strings.Contains(result, "approval skipped") || client.command.Operation != nil {
		t.Fatalf("changed run approved: %q %+v", result, client.command)
	}
}

func TestAutoHostedDeliveryStopKeepsTheArchitectureAction(t *testing.T) {
	state := control.MarshalExecutionState{
		RunID: "auto-architecture-review", Run: marshal.Run{State: marshal.Verifying},
		Error:        "Delivery needs an accepted architecture.",
		DeliveryStop: &control.MarshalDeliveryStop{Reason: "Delivery needs an accepted architecture.", Next: "Review and accept the architecture in the Web Board, then retry delivery.", RetryClose: true},
	}
	panel := hostMarshalPanel(state, "codex")
	reason, next, cmd, ok := parseKnownStopNote(panel.Note)
	if !panel.Stopped || !ok || reason != state.DeliveryStop.Reason || next != state.DeliveryStop.Next || cmd != "/marshal close" {
		t.Fatalf("delivery stop lost its action: %+v", panel)
	}
}
