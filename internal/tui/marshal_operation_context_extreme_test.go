//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/auth"
)

// A second goal must leave the active owner contract intact.
func TestMarshalGoalKeepsActualOwnerContextForOwnedModelTurn(t *testing.T) {
	w, _, _, _, goal := nativePlanningFixture(t)
	_, err := (&CommandHandler{ws: w}).handleMarshal(t.Context(), []string{"Preserve", "accepted", "planning", "policy"})
	if err == nil || err.Error() != "there is already an active goal. Use /goal edit to revise it, or /marshal plan to continue it" {
		t.Fatalf("conflicting goal: %v", err)
	}
	current, err := w.store.GetActiveGoalContract(t.Context(), w.sessionID)
	if err != nil || current.ID != goal.ID || current.Revision != goal.Revision || current.DesiredOutcome != goal.DesiredOutcome {
		t.Fatalf("active goal changed: %+v %v", current, err)
	}
}

func strconvQuoteForMarshalFixture(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func waitMarshalOperationStopped(t *testing.T, w *Workspace) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m := w.marshalSession()
		m.mu.Lock()
		busy := m.busy
		m.mu.Unlock()
		if !busy {
			return
		}
		if time.Now().After(deadline) {
			w.marshalStop()
			t.Fatal("owned Marshal operation did not settle")
		}
		time.Sleep(time.Millisecond)
	}
}

// Without an interactive terminal a new goal must never launch codex exec.
func TestMarshalGoalMissingCanonicalGoalCannotInvokeModel(t *testing.T) {
	bin := t.TempDir()
	capture := filepath.Join(bin, "called")
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/usr/bin/python3 -I\nimport sys\nsys.dont_write_bytecode=True\nimport pathlib\nif sys.argv[1:] == ['--version']:\n print('codex-cli 0.160.1'); sys.exit(0)\nif len(sys.argv) < 2 or sys.argv[1] != 'exec': sys.exit(98)\npathlib.Path("+strconvQuoteForMarshalFixture(capture)+").write_text('called')\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	w, _ := realControlWorkspace(t, "SESSION-missing-marshal-goal", false)
	w.marshalSession().provider = "codex"
	if _, err := (&CommandHandler{ws: w}).handleMarshal(context.Background(), []string{"Preserve", "planning", "policy"}); err == nil || !strings.Contains(err.Error(), "native Codex requires an interactive terminal") {
		t.Fatalf("native planning: %v", err)
	}
	waitMarshalOperationStopped(t, w)
	if _, err := os.Stat(capture); !os.IsNotExist(err) {
		t.Fatal("missing canonical Goal reached provider", err)
	}
	if panel := w.marshalPanel(); panel != nil {
		t.Fatalf("native refusal left a panel: %+v", panel)
	}
}

func TestMarshalOperationUsesOnlyActualWorkspaceOwner(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-operation-owner", false)
	ownerCtx, err := w.nativePlanningOwnerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	owner, ok := auth.LocalFromContext(ownerCtx)
	if !ok {
		t.Fatal("fixture lacks trusted owner")
	}
	userCtx, stopUser := context.WithCancel(context.WithValue(ownerCtx, marshalOperationFixtureKey{}, "user-context"))
	stopUser()
	reserved, cancel, err := w.reserveMarshalOperation(userCtx)
	if err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	defer m.finish(cancel)
	actual, ok := auth.LocalFromContext(reserved)
	if !ok || actual.ID() != owner.ID() || actual.ProjectID() != w.runtime.ProjectIdentity() || reserved.Value(marshalOperationFixtureKey{}) != "user-context" || reserved.Err() != nil {
		t.Fatal("reserved operation lost actual owner/user context or inherited user cancellation")
	}
	m.finish(cancel)

	// Even a caller carrying a real foreign LocalControl context cannot confer
	// workspace ownership on an unattached Workspace or a substituted authority.
	unattached := NewWorkspace(nil, "foreign-project", "foreign-session")
	if _, _, err := unattached.reserveMarshalOperation(ownerCtx); err == nil {
		t.Fatal("caller context authorized an unattached workspace")
	}
	foreign, _ := realControlWorkspace(t, "SESSION-foreign-operation-owner", false)
	foreignControl := foreign.controlSource()
	w.mu.Lock()
	w.controlOverride = foreignControl
	w.mu.Unlock()
	if _, _, err := w.reserveMarshalOperation(ownerCtx); err == nil {
		t.Fatal("substituted foreign runtime authority accepted the real owner label")
	}
	m.mu.Lock()
	busy := m.busy
	m.mu.Unlock()
	if busy {
		t.Fatal("foreign owner refusal acquired an operation reservation")
	}
}
