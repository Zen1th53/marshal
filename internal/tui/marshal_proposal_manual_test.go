//go:build linux

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memory/importer"
)

// popupApprovalFixture is the proposal fixture for tests of the approval
// popup's text and its deferral. The shipped edition's Auto mode has the
// runtime approve imported plans itself, so a Marshal proposal never opens
// that popup there; Manual mode keeps it. The governed edition is unchanged.
func popupApprovalFixture(t *testing.T, standingDelivery, withPack bool) marshalPopupFixture {
	t.Helper()
	fixture := newMarshalPopupFixture(t, standingDelivery, withPack)
	if !editionExtreme {
		return fixture
	}
	rt := fixture.runtime
	m := fixture.w.marshalSession()
	m.mu.Lock()
	id := m.runID
	m.mu.Unlock()
	record, err := fixture.service.Store.GetMarshalRun(t.Context(), rt.ProjectID(), id)
	if err != nil {
		t.Fatal(err)
	}
	run := record.Value
	run.Settings.WorkMode = marshal.WorkModeManual
	if _, err := fixture.service.Store.SetMarshalRun(t.Context(), rt.ProjectID(), id, run, record.Revision); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// In the shipped edition's Auto mode an imported plan is approved by the
// runtime, so a Marshal "approve" proposal opens no popup.
func TestAutoImportedPlanOpensNoApprovalPopup(t *testing.T) {
	if !editionExtreme {
		t.Skip("the governed edition asks the owner in every mode")
	}
	fixture := newMarshalPopupFixture(t, false, false)
	w := fixture.w
	w.observeMarshalProposals(importer.SessionTranscript{SessionID: "chat", Messages: []importer.Message{{Role: "assistant", Content: `MARSHAL_PROPOSAL {"action":"approve"}`}}})
	if !w.permissions.queue.Empty() {
		t.Fatal("an Auto plan opened an approval popup")
	}
	if !strings.Contains(w.state.LastOutput, "the runtime approves imported Auto plans") {
		t.Fatalf("the refusal was not reported: %q", w.state.LastOutput)
	}
}

// proposeApprovalPopup opens the plan approval popup the way each edition
// can: the governed edition from the Marshal's approve proposal, the shipped
// edition from the owner's own approve (a governed task or a readiness
// confirmation), since the Marshal's proposal is refused in Auto.
func proposeApprovalPopup(t *testing.T, w *Workspace) {
	t.Helper()
	if editionExtreme {
		if err := w.queueMarshalRunProposal(marshalProposal{action: "approve"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	w.observeMarshalProposals(importer.SessionTranscript{SessionID: "chat", Messages: []importer.Message{{Role: "assistant", Content: `MARSHAL_PROPOSAL {"action":"approve"}`}}})
}
