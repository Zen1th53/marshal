//go:build linux && governed

package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

// Chat proposals wait for the owner on a From-you card.
func TestMarshalProposalWaitsInInboxWithoutPopup(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-surfaces", false)
	openChat(t, w, "claude", "chat", nil)
	w.observeMarshalProposals(importer.SessionTranscript{SessionID: "chat", Messages: []importer.Message{{Role: "assistant", Content: `MARSHAL_PROPOSAL {"action":"setting","key":"control","value":"strict"}`}}})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	w.runPermissionQueue(ctx)
	pending := w.pendingInboxRequests()
	if len(pending) != 1 || pending[0].Object != "/marshal settings control strict" {
		t.Fatalf("expected one setting proposal in the inbox: %+v", pending)
	}
	events, err := rt.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" {
			t.Fatalf("decided without the owner: %v", event.Data)
		}
	}
	req := pending[0]
	item := model.NewInboxItem(req)
	if err := w.decideInbox(t.Context(), inbox.Decision{RequestKey: req.Key(), Canonical: item.Canonical, Blast: inbox.Blast(item), Action: 'A', Allow: true}); err != nil {
		t.Fatal(err)
	}
	settings, err := rt.Marshal().Store.GetMarshalSettings(t.Context(), rt.ProjectID())
	if err != nil || string(settings.Value.Control) != "strict" {
		t.Fatalf("approved setting was not applied: %+v, %v", settings, err)
	}
	events, err = rt.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" {
			count++
			if event.Data["allow"] != true {
				t.Fatalf("unexpected denial: %v", event.Data)
			}
		}
	}
	if count != 1 || len(w.pendingInboxRequests()) != 0 {
		t.Fatalf("decisions=%d pending=%+v", count, w.pendingInboxRequests())
	}
}
