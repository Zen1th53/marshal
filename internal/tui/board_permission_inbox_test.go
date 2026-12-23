//go:build linux

package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/permission"
)

// A permission request goes to the attention inbox and is never decided without
// the owner. These tests drive the real permission queue. They run in both
// editions: one applies reads automatically, so the request that reaches the
// inbox there is an owner-only kind.

// boardPermissionRequests are the requests the test raises. Extreme applies
// reads on its own and leaves a worker's command proposal waiting for the
// Marshal; a request that asks the owner's confirmation is the owner's. The
// project contract is the owner's too, but in extreme it waits for the
// owner's Accept on the architecture card, not in the inbox.
func boardPermissionRequests(t *testing.T) (inbox []permission.Request, other []permission.Request) {
	contract := permission.Request{Kind: "project-contract", Object: "project contract revision 2", Scope: "this project", Who: "Marshal", Reason: "Adopt the reviewed contract"}
	read := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "one run", Who: "Marshal", Reason: "Continue earlier work"}
	command := permission.Request{Kind: "marshal-command", Object: "/marshal settings control strict", Scope: "this project, next Marshal run", Who: "worker-1", Reason: "Apply the exact proposed setting"}
	if Edition() == "Marshal" {
		approve := permission.Request{Kind: "marshal-command", Object: "/marshal approve", Scope: "this project", Who: "Marshal", Reason: "Approve the drafted plan", ProposalID: "runtime:approve", OwnerConfirmation: true}
		return []permission.Request{approve}, []permission.Request{read, command, contract}
	}
	return []permission.Request{contract, read, command}, nil
}

func TestBoardPermissionRequestWaitsInTheInbox(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-board-no-popup", false)
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	if !w.boardVisible() {
		t.Fatal("the Board is not on screen")
	}
	inboxReqs, otherReqs := boardPermissionRequests(t)
	for _, req := range append(append([]permission.Request(nil), inboxReqs...), otherReqs...) {
		w.permissions.queue.Add(req)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	w.runPermissionQueue(ctx)

	got := map[string]bool{}
	for _, item := range w.boardInbox() {
		got[item.Request.Key()] = true
	}
	for _, req := range inboxReqs {
		if !got[req.Key()] {
			t.Fatalf("%s request %q did not reach the Board inbox (%s)", req.Kind, req.Object, Edition())
		}
	}
	events, err := runtime.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type != "PERMISSION_DECIDED" {
			continue
		}
		for _, req := range inboxReqs {
			if event.Data["object"] == req.Object {
				t.Fatalf("Board inbox request %q was decided without the operator: %v", req.Object, event.Data)
			}
		}
	}
}

// Classic view also leaves owner requests in the Inbox.
func TestClassicViewPermissionRequestWaitsInTheInbox(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-board-popup-control", false)
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "run"}
	w.boardClassic = true
	w.mu.Unlock()
	if w.boardVisible() {
		t.Fatal("classic view still reports the Board")
	}
	inboxReqs, _ := boardPermissionRequests(t)
	w.permissions.queue.Add(inboxReqs[0])
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	w.runPermissionQueue(ctx)
	if items := w.boardInbox(); len(items) != 1 || items[0].Request.Key() != inboxReqs[0].Key() {
		t.Fatalf("classic view lost the owner request: %+v", items)
	}
}
