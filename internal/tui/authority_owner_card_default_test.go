//go:build linux && governed

package tui

import (
	"fmt"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

// Governed asks the owner at once. Waiting decides nothing: each request is
// one card until the owner answers it, and that answer applies once.
func TestGovernedRequestsWaitForTheOwner(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-governed-owner-cards", false)
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: "MEM-owner-card", ProjectID: w.projectID, Revision: 1, Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryCandidate, Authority: model.AuthorityAgent, Confidence: model.ConfidenceInferred, Title: "Build convention", Body: "Run the formatter before each commit.", Scope: string(model.ScopeProject), ScopeID: w.projectID, Source: model.MemorySource{Kind: "runtime_service", Reference: "synthetic fixture"}, ObservedAt: now, IngestedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now}
	if err := w.store.WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	read := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "this project, until revoked, read-only", Who: "worker-1", Reason: "compare a file"}
	network, _ := liveNetworkRequest(t, rt)
	requests := []permission.Request{
		network,
		{Kind: "memory", Object: rec.ID, Scope: "this project", Who: "worker-1", Reason: "keep the convention"},
		read,
		{Kind: "credential", Object: "claude", Scope: "this project, until revoked", Who: "MARSHAL", Reason: "worker sign-in"},
		{Kind: "credential-bound", Object: "codex", Scope: "one task", Who: "MARSHAL", Reason: "worker sign-in", ApprovalBinding: "CRED-BOUND-synthetic"},
	}
	w.permissions.running = true // The test drives the queue itself.
	for range 2 {
		for _, req := range requests {
			if err := w.queuePermissionChecked(req); err != nil {
				t.Fatal(err)
			}
		}
		w.runPermissionQueue(t.Context())
	}
	var made []string
	decisions := func() (n int) {
		made = nil
		events, err := rt.Store().ListEvents(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			if e.Type == "PERMISSION_DECIDED" {
				n++
				made = append(made, fmt.Sprintf("%v %v: allow=%v by %v", e.Data["kind"], e.Data["object"], e.Data["allow"], e.Data["source"]))
			}
		}
		return n
	}
	if cards, n := len(w.boardInbox()), decisions(); cards != len(requests) || n != 0 {
		t.Fatalf("want one card per request and no decision, got %d cards, %d decisions: %q", cards, n, made)
	}
	for _, card := range w.boardInbox() {
		if card.Request != read {
			continue
		}
		answer := inbox.Decision{RequestKey: read.Key(), Canonical: card.Canonical, Blast: inbox.Blast(card), Action: 'a', Allow: true}
		if err := w.decideInbox(t.Context(), answer); err != nil {
			t.Fatal(err)
		}
		if err := w.decideInbox(t.Context(), answer); err == nil {
			t.Fatal("the owner's answer applied twice")
		}
	}
	if decisions() != 1 || !rt.HasReadGrant(read.Object) || len(w.boardInbox()) != len(requests)-1 {
		t.Fatal("the owner's answer did not settle exactly its own card")
	}
}

// A memory review never waits on the Marshal here: with a chat that runs but
// stays silent it is one owner card at once, it is not granted by waiting, and
// the owner's answer applies once.
func TestGovernedMemoryReviewWithASilentChatIsOneCard(t *testing.T) {
	w, rt, tr := boardWithNativeChat(t)
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: "MEM-silent-chat", ProjectID: w.projectID, Revision: 1, Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryCandidate, Authority: model.AuthorityAgent, Confidence: model.ConfidenceInferred, Title: "Build convention", Body: "Run the formatter before each commit.", Scope: string(model.ScopeProject), ScopeID: w.projectID, Source: model.MemorySource{Kind: "runtime_service", Reference: "synthetic fixture"}, ObservedAt: now, IngestedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now}
	if err := rt.Store().WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	req := permission.Request{Kind: "memory", Object: rec.ID, Scope: "this project", Who: "worker-1", Reason: "keep the convention"}
	w.permissions.running = true // The test drives the queue itself.
	for range 2 {
		if err := w.queuePermissionChecked(req); err != nil {
			t.Fatal(err)
		}
		w.runPermissionQueue(t.Context())
		w.permissions.running = true
	}
	cards := w.boardInbox()
	if len(cards) != 1 || cards[0].Request != req || len(tr.sentTurns()) != 0 {
		t.Fatalf("want one owner card and no chat turn: %+v", cards)
	}
	if got, err := rt.Store().GetMemoryV2(t.Context(), w.projectID, rec.ID); err != nil || got.Lifecycle != model.MemoryCandidate {
		t.Fatalf("waiting decided the memory: %+v %v", got, err)
	}
	answer := inbox.Decision{RequestKey: req.Key(), Canonical: cards[0].Canonical, Blast: inbox.Blast(cards[0]), Action: 'a', Allow: true}
	if err := w.decideInbox(t.Context(), answer); err != nil {
		t.Fatal(err)
	}
	if err := w.decideInbox(t.Context(), answer); err == nil {
		t.Fatal("the owner's answer applied twice")
	}
	if got, err := rt.Store().GetMemoryV2(t.Context(), w.projectID, rec.ID); err != nil || got.Lifecycle != model.MemoryDurable || len(w.boardInbox()) != 0 {
		t.Fatalf("the owner's answer did not apply: %+v %v", got, err)
	}
}
