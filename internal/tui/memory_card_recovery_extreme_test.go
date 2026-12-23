//go:build linux && !governed

package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// A review that waited for the owner when Marshal ended is a card again after
// the next start. Marshal's own recovery brings it back, no chat is asked, and
// the owner's answer applies.
func TestWaitingReviewComesBackThroughRecovery(t *testing.T) {
	for _, allow := range []bool{true, false} {
		w, rt := realControlWorkspace(t, "SESSION-review-before", false)
		object := ownerCardMemory(t, w)
		dir := filepath.Join(rt.ProjectRoot(), statepath.DirName, "proposals")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "keep.json"), []byte(`{"action":"memory","id":"`+object+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		w.observeMarshalProposalFiles(rt.ProjectRoot())
		asked := w.permissions.queue.Take(false)
		if len(asked) != 1 || asked[0].Kind != "memory" || asked[0].Object != object {
			t.Fatalf("the proposal asks %+v", asked)
		}
		if err := rt.HoldForOwner(t.Context(), asked[0], "decision-before", "codex", "decision timeout", 1); err != nil {
			t.Fatal(err)
		}

		next := NewWorkspace(rt.Store(), rt.ProjectID(), "SESSION-review-after")
		next.workDir = rt.ProjectRoot()
		next.permissions.running = true // the test runs the queue itself
		next.AttachRuntime(rt, w.projectIdentity)
		t.Cleanup(next.Close)
		chat := withDrawnChat(t, next)
		next.recoverMarshalProposals()
		pollQueue(t, next)
		cards := next.boardInbox()
		if len(cards) != 1 || cards[0].Request.Object != object || len(chat.sentTurns()) != 0 {
			t.Fatalf("after the restart: cards %+v, chat turns %q", cards, chat.sentTurns())
		}
		if err := next.decideInbox(t.Context(), ownerAnswer(cards[0], allow)); err != nil {
			t.Fatal(err)
		}
		want := model.MemoryRejected
		if allow {
			want = model.MemoryDurable
		}
		rec, err := rt.Store().GetMemoryV2(t.Context(), rt.ProjectID(), object)
		if err != nil || rec.Lifecycle != want || len(next.boardInbox()) != 0 {
			t.Fatalf("the answer %v gives %q, cards %+v, %v", allow, rec.Lifecycle, next.boardInbox(), err)
		}
		next.recoverMarshalProposals()
		pollQueue(t, next)
		pollQueue(t, next)
		if left := next.boardInbox(); len(left) != 0 || !next.permissions.queue.Empty() {
			t.Fatalf("an answered review is asked again: %+v", left)
		}
	}
}

// The chat ends while the card of its own memory proposal is open: the card goes
// away with it, or its answer still works. It is never a dead one.
func TestMemoryCardOfAChatThatEndedIsNotDead(t *testing.T) {
	for name, end := range map[string]func(*Workspace, *proposalMCPLease){
		"the owner closes the chat": func(w *Workspace, _ *proposalMCPLease) { w.stopNativeChat() },
		"the provider ended":        func(w *Workspace, l *proposalMCPLease) { w.retireProposalMCPForResume(l.dir) },
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := realControlWorkspace(t, "SESSION-chat-ends", false)
			withChatHost(t, w)
			cfg := bindWorkspaceMCP(t, w)
			l := w.proposalMCP.active
			object := ownerCardMemory(t, w)
			submitMCP(t, cfg, `{"submission_id":"keep-it","proposal":{"action":"memory","id":"`+object+`"}}`)
			batch := w.permissions.queue.Take(false)
			if len(batch) != 1 || !w.routeBuildPermission(t.Context(), batch[0]) {
				t.Fatalf("fixture: %+v", batch)
			}
			expireDelivery(t, w, batch[0])
			pollQueue(t, w)
			if len(w.boardInbox()) != 1 {
				t.Fatal("no owner card")
			}
			end(w, l)
			pollQueue(t, w)
			pollQueue(t, w)
			cards := w.boardInbox()
			if len(cards) == 0 {
				return
			}
			if err := w.decideInbox(t.Context(), ownerAnswer(cards[0], true)); err != nil {
				t.Fatalf("the card stays and cannot be answered: %v", err)
			}
			if rec, err := w.store.GetMemoryV2(t.Context(), w.projectID, object); err != nil || rec.Lifecycle != model.MemoryDurable {
				t.Fatalf("the answer did not apply: %q %v", rec.Lifecycle, err)
			}
		})
	}
}
