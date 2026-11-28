package tui

import (
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/webboard"
	"testing"
)

func TestWebArchitectureNoteRevisionAndReceipt(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "notes")
	project := w.webSettingsState().ProjectID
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
