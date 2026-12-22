package tui

import (
	"testing"

	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestWebArchitectureNoteRevisionAndReceipt(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "notes")
	project := w.webSettingsStateContext(t.Context()).ProjectID
	_, err := w.store.SeedArchitectureWorkspace(t.Context(), project, projectcontext.Contract{Components: []projectcontext.Component{{ID: "api", Paths: []string{"src/api"}}}})
	if err != nil {
		t.Fatal(err)
	}
	caps := w.webArchitectureCapabilities(t.Context())
	if len(caps) == 0 {
		t.Fatal("note capabilities missing")
	}
	a := workTestAction(t, w, caps[0], webboard.SettingPayload{Text: "Review this boundary"})
	if result := w.webArchitectureNote(a); result.Status != "done" {
		t.Fatal(result)
	}
	records, err := w.store.ReadArchitectureWorkspace(t.Context(), project)
	if err != nil || len(records.Notes) != 1 {
		t.Fatal(records, err)
	}
	receipt, err := w.store.WebReceipt(t.Context(), project, a.Command.Owner, a.Command.RequestID, a.Command.Digest)
	if err != nil || receipt.Status != "applied" {
		t.Fatal(receipt, err)
	}
	// A separate request carrying the old revision cannot append another note.
	stale := *a.Command
	stale.RequestID = "11112233445566778899aabbccddeeff"
	if _, err := w.store.AdmitWebSetting(t.Context(), stale); err == nil {
		t.Fatal("stale revision admitted")
	}
}

func TestWebArchitectureFindingStatusReceipt(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "finding-status")
	project := w.webSettingsStateContext(t.Context()).ProjectID
	c := projectcontext.Contract{Components: []projectcontext.Component{{ID: "api"}}}
	records, err := w.store.ObserveArchitectureWorkspace(t.Context(), project, c, []aw.Finding{{Kind: "mismatch", Title: "Boundary", Part: "api", Status: "open", Severity: "warning", Source: "reviewer"}})
	if err != nil {
		t.Fatal(err)
	}
	var cap webboard.SettingCapability
	for _, c := range w.webArchitectureCapabilities(t.Context()) {
		if c.Op == "architecture/finding.status" {
			cap = c
		}
	}
	if cap.Target.ID == "" || cap.Revision != records.Revision {
		t.Fatal("status capability unavailable")
	}
	a := workTestAction(t, w, cap, webboard.SettingPayload{Value: "planned"})
	if result := w.webArchitectureNote(a); result.Status != "done" {
		t.Fatal(result)
	}
	records, err = w.store.ReadArchitectureWorkspace(t.Context(), project)
	if err != nil || records.Findings[cap.Target.ID].Status != "planned" {
		t.Fatal(records, err)
	}
	receipt, err := w.store.WebReceipt(t.Context(), project, a.Command.Owner, a.Command.RequestID, a.Command.Digest)
	if err != nil || receipt.Status != "applied" {
		t.Fatal(receipt, err)
	}
}
