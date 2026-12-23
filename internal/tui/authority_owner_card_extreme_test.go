//go:build linux && !governed

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

func ownerCardMemory(t *testing.T, w *Workspace) string {
	t.Helper()
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: "MEM-owner-card", ProjectID: w.projectID, Revision: 1, Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryCandidate, Authority: model.AuthorityAgent, Confidence: model.ConfidenceInferred, Title: "Build convention", Body: "Run the formatter before each commit.", Scope: string(model.ScopeProject), ScopeID: w.projectID, Source: model.MemorySource{Kind: "runtime_service", Reference: "synthetic fixture"}, ObservedAt: now, IngestedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now}
	if err := w.store.WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rec.ID
}

func recordedDecisions(t *testing.T, rt *app.Runtime, object string) (decided []model.Event, waits int) {
	t.Helper()
	history, err := rt.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range history {
		if e.Data["object"] != object {
			continue
		}
		switch e.Type {
		case "PERMISSION_DECIDED":
			decided = append(decided, e)
		case "PERMISSION_WAITING_FOR_OWNER":
			waits++
		}
	}
	return decided, waits
}

// expireDelivery lets the answer window of the delivered copy of req pass.
func expireDelivery(t *testing.T, w *Workspace, req permission.Request) (id string, window time.Duration) {
	t.Helper()
	endChatTurn(w) // The Marshal's turn ended without an answer.
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	if len(w.permissions.build.pending) != 1 {
		t.Fatalf("%d copies wait for the Marshal, want one", len(w.permissions.build.pending))
	}
	for key, p := range w.permissions.build.pending {
		if p.request != req {
			t.Fatalf("another request was delivered: %+v", p.request)
		}
		id, window = key, time.Until(p.deadline)
		p.deadline = time.Now().Add(-time.Second)
	}
	return id, window
}

// A request the Marshal never answers is delivered, sent again the bounded
// number of times and then waits for the owner as one card. Time grants
// nothing; the owner's one answer applies once.
func TestUnansweredRequestBecomesOneOwnerCard(t *testing.T) {
	marshalDecidesReads(t)
	marshalChatWorkingOverride = func() bool { return false }
	t.Cleanup(func() { marshalChatWorkingOverride = nil })
	for _, kind := range []string{"read", "network", "credential"} {
		t.Run(kind, func(t *testing.T) {
			w, rt, _ := boardWithNativeChat(t)
			var req permission.Request
			applied := func() bool { return false }
			switch kind {
			case "read":
				req = permission.Request{Kind: kind, Object: t.TempDir(), Scope: "this project, until revoked, read-only", Who: "worker-1", Reason: "compare a file"}
				applied = func() bool { return explicitReadGrant(rt, req.Object) }
			case "network":
				req, _ = liveNetworkRequest(t, rt)
				applied = func() bool { return !rt.EgressRequestPending(req.RunID, req.Object) }
			case "credential":
				req = permission.Request{Kind: kind, Object: "claude", Scope: "this project, until revoked", Who: "MARSHAL", Reason: "worker sign-in"}
				applied = func() bool { return rt.HasCredentialGrant(t.Context(), "claude") }
			}
			w.permissions.outstanding = map[string]bool{req.Key(): true}
			granted := applied()
			lastID := ""
			for delivery := 0; delivery <= extremeDecisionRedeliveries; delivery++ {
				if len(w.pendingInboxRequests()) != 0 {
					t.Fatalf("owner card after %d deliveries, before the re-deliveries were used up", delivery)
				}
				if !w.routeBuildPermission(t.Context(), req) {
					t.Fatal("not delivered to the Marshal")
				}
				id, window := expireDelivery(t, w, req)
				if window > time.Hour {
					t.Fatalf("delivery %d never comes due: %v", delivery, window)
				}
				lastID = id
				if !w.routeBuildPermission(t.Context(), req) {
					t.Fatal("unanswered request not handled")
				}
				w.permissions.queue.Take(false)
				w.permissions.mu.Lock()
				if r := w.permissions.build.redeliver[req.Key()]; r != nil {
					r.next = time.Now().Add(-time.Second)
				}
				w.permissions.mu.Unlock()
				if applied() != granted {
					t.Fatal("the request was applied without an answer")
				}
			}
			// The same request arriving again changes nothing.
			if err := w.queuePermissionChecked(req); err != nil {
				t.Fatal(err)
			}
			cards := w.boardInbox()
			if len(cards) != 1 || cards[0].Request != req || !w.permissions.queue.Empty() || !w.permissions.outstanding[req.Key()] {
				t.Fatalf("want one waiting owner card with the unchanged request, got %+v", cards)
			}
			if decided, waits := recordedDecisions(t, rt, req.Object); len(decided) != 0 || waits != 1 {
				t.Fatalf("%d decisions and %d waits recorded without an answer: %+v", len(decided), waits, decided)
			}
			w.permissions.mu.Lock()
			_, answerable := w.permissions.build.pending[lastID]
			w.permissions.mu.Unlock()
			if answerable {
				t.Fatal("a late answer from the chat could still decide the owner's card")
			}
			w.mu.RLock()
			activity := w.state.LastOutput
			w.mu.RUnlock()
			if strings.Count(activity, "It waits for your decision under From you.") != 1 {
				t.Fatalf("the wait is not explained once: %q", activity)
			}

			card := cards[0]
			answer := inbox.Decision{RequestKey: req.Key(), Canonical: card.Canonical, Blast: inbox.Blast(card), Action: 'a', Allow: true}
			if err := w.decideInbox(t.Context(), answer); err != nil {
				t.Fatal(err)
			}
			if !applied() {
				t.Fatal("the owner's answer did not apply")
			}
			if err := w.decideInbox(t.Context(), answer); err == nil {
				t.Fatal("the owner's answer applied twice")
			}
			decided, _ := recordedDecisions(t, rt, req.Object)
			if len(decided) != 1 || decided[0].Data["allow"] != true || decided[0].Data["decided_by"] == marshalRuntimeDecider || !strings.HasPrefix(decided[0].Data["source"].(string), "operator inbox;") {
				t.Fatalf("want the owner's one decision: %+v", decided)
			}
			if len(w.boardInbox()) != 0 || w.permissions.outstanding[req.Key()] {
				t.Fatal("the answered card is still waiting")
			}
		})
	}
}

func ownerAnswer(card boardmodel.InboxItem, allow bool) inbox.Decision {
	d := inbox.Decision{RequestKey: card.Request.Key(), Canonical: card.Canonical, Blast: inbox.Blast(card), Action: 'd'}
	if allow {
		d.Action, d.Allow = 'a', true
	}
	return d
}

// pollQueue routes what is queued once, as the permission loop does.
func pollQueue(t *testing.T, w *Workspace) {
	t.Helper()
	for _, queued := range w.permissions.queue.Take(false) {
		if !w.routeBuildPermission(t.Context(), queued) {
			t.Fatalf("%s fell through to a second card", queued.Object)
		}
	}
}

// The owner can also decide a memory in the memory review. A request about it
// then never becomes a card, and an open card goes away.
func TestMemoryDecidedElsewhereLeavesNoCard(t *testing.T) {
	for _, allow := range []bool{true, false} {
		for _, open := range []bool{false, true} {
			t.Run(fmt.Sprintf("allow=%v/card open=%v", allow, open), func(t *testing.T) {
				w, rt, _ := boardWithNativeChat(t)
				req := permission.Request{Kind: "memory", Object: ownerCardMemory(t, w), Scope: "this project", Who: "worker-1", Reason: "keep the convention"}
				if err := w.queuePermissionChecked(req); err != nil {
					t.Fatal(err)
				}
				pollQueue(t, w)
				if open {
					expireDelivery(t, w, req)
					pollQueue(t, w)
					if len(w.boardInbox()) != 1 {
						t.Fatal("no owner card")
					}
				}
				rec, err := rt.Store().GetMemoryV2(t.Context(), w.projectID, req.Object)
				if err != nil {
					t.Fatal(err)
				}
				if err := w.decidePermission(t.Context(), memoryPermission(rec), allow, "operator memory review"); err != nil {
					t.Fatal(err)
				}
				if !open {
					expireDelivery(t, w, req)
				}
				pollQueue(t, w)
				if len(w.boardInbox()) != 0 || !w.permissions.queue.Empty() || len(w.permissions.outstanding) != 0 || len(w.permissions.build.pending) != 0 {
					t.Fatalf("a decided memory still waits: %+v", w.boardInbox())
				}
				if decided, _ := recordedDecisions(t, rt, req.Object); len(decided) != 1 || decided[0].Data["allow"] != allow {
					t.Fatalf("want the owner's one decision: %+v", decided)
				}
				w.mu.RLock()
				defer w.mu.RUnlock()
				if strings.Contains(w.state.LastOutput, "Nothing was allowed") {
					t.Fatalf("a decided memory is reported as unanswered: %q", w.state.LastOutput)
				}
			})
		}
	}
}

// A memory review waits in the Marshal's inbox. A chat that runs but never
// answers leaves it to the owner as one card after one finite window, with
// one notice in the inbox. Time grants nothing.
func TestSilentChatLeavesMemoryReviewToTheOwner(t *testing.T) {
	for _, tc := range []struct {
		name            string
		allow, chatGone bool
	}{{name: "owner keeps it", allow: true}, {name: "owner refuses it"}, {name: "chat stopped meanwhile", allow: true, chatGone: true}} {
		t.Run(tc.name, func(t *testing.T) {
			w, rt, tr := boardWithNativeChat(t)
			// A chat busy with other work does not prolong the review.
			marshalChatWorkingOverride = func() bool { return true }
			t.Cleanup(func() { marshalChatWorkingOverride = nil })
			req := permission.Request{Kind: "memory", Object: ownerCardMemory(t, w), Scope: "this project", Who: "worker-1", Reason: "keep the convention"}
			w.permissions.outstanding = map[string]bool{req.Key(): true}
			for range 3 {
				if !w.routeBuildPermission(t.Context(), req) {
					t.Fatal("not handled")
				}
			}
			if len(w.boardInbox()) != 0 {
				t.Fatal("owner card before the Marshal had its time to answer")
			}
			if tc.chatGone {
				w.stopNativeChat()
			}
			id, window := expireDelivery(t, w, req)
			if window <= 0 || window > extremeMemoryReviewWindow {
				t.Fatalf("the review comes due in %v", window)
			}
			if !w.routeBuildPermission(t.Context(), req) {
				t.Fatal("unanswered review not handled")
			}
			// The same request arriving again adds nothing.
			if err := w.queuePermissionChecked(req); err != nil {
				t.Fatal(err)
			}
			pollQueue(t, w)
			cards := w.boardInbox()
			if len(cards) != 1 || cards[0].Request != req || len(w.permissions.build.pending) != 0 || !w.permissions.outstanding[req.Key()] {
				t.Fatalf("want one owner card and nothing left with the Marshal: %+v", cards)
			}
			data, err := os.ReadFile(inboxPath(rt.ProjectRoot(), marshalInboxReader))
			if err != nil || strings.Count(string(data), req.Object) != 1 || !strings.Contains(string(data), id) || len(tr.sentTurns()) != 0 {
				t.Fatalf("want one inbox notice and no chat turn: %q %v", data, err)
			}
			rec, err := rt.Store().GetMemoryV2(t.Context(), w.projectID, req.Object)
			if decided, waits := recordedDecisions(t, rt, req.Object); err != nil || rec.Lifecycle != model.MemoryCandidate || len(decided) != 0 || waits != 1 {
				t.Fatalf("time decided the memory: %+v, %d decisions, %d waits, %v", rec, len(decided), waits, err)
			}
			w.mu.RLock()
			activity := w.state.LastOutput
			w.mu.RUnlock()
			if strings.Count(activity, "The Marshal did not answer a request to keep a memory. It waits for your decision under From you.") != 1 {
				t.Fatalf("the wait is not explained once: %q", activity)
			}
			answer := ownerAnswer(cards[0], tc.allow)
			if err := w.decideInbox(t.Context(), answer); err != nil {
				t.Fatal(err)
			}
			if err := w.decideInbox(t.Context(), answer); err == nil {
				t.Fatal("the owner's answer applied twice")
			}
			want := model.MemoryRejected
			if tc.allow {
				want = model.MemoryDurable
			}
			pollQueue(t, w)
			if len(w.boardInbox()) != 0 || !w.permissions.queue.Empty() || len(w.permissions.outstanding) != 0 {
				t.Fatal("the answered card is still waiting")
			}
			rec, err = rt.Store().GetMemoryV2(t.Context(), w.projectID, req.Object)
			if decided, _ := recordedDecisions(t, rt, req.Object); err != nil || rec.Lifecycle != want || len(decided) != 1 || decided[0].Data["allow"] != tc.allow {
				t.Fatalf("owner's answer: %+v, %+v, %v", rec, decided, err)
			}
		})
	}
}

// The Marshal can answer until the review becomes a card, and not afterwards.
func TestMemoryReviewAnswerOfTheChat(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "in time", true: "late"}[late], func(t *testing.T) {
			w, _, cfg := liveMCPFixture(t)
			req := permission.Request{Kind: "memory", Object: ownerCardMemory(t, w), Scope: "this project", Who: "worker-1", Reason: "keep the convention"}
			w.permissions.outstanding = map[string]bool{req.Key(): true}
			if !w.routeBuildPermission(t.Context(), req) {
				t.Fatal("not handled")
			}
			id := ""
			for key := range w.permissions.build.pending {
				id = key
			}
			if late {
				expireDelivery(t, w, req)
				if !w.routeBuildPermission(t.Context(), req) || len(w.boardInbox()) != 1 {
					t.Fatal("no owner card")
				}
			}
			receipt, err := decideMCP(cfg, "answer", id)
			if late {
				rec, readErr := w.store.GetMemoryV2(t.Context(), w.projectID, req.Object)
				if err == nil || readErr != nil || rec.Lifecycle != model.MemoryCandidate || len(w.boardInbox()) != 1 {
					t.Fatalf("a late answer reached the owner's card: %+v %v, %+v %v", receipt, err, rec, readErr)
				}
				return
			}
			if err != nil || receipt.State != "answer_accepted" {
				t.Fatalf("answer refused: %+v %v", receipt, err)
			}
			w.routeBuildPermission(t.Context(), req)
			rec, err := w.store.GetMemoryV2(t.Context(), w.projectID, req.Object)
			if err != nil || rec.Lifecycle != model.MemoryDurable || len(w.boardInbox()) != 0 {
				t.Fatalf("the Marshal's answer did not apply: %+v %v", rec, err)
			}
		})
	}
}

// A memory the chat itself proposed ends with that chat. Its card works while
// the chat lives and is closed afterwards, never left without an answer that
// applies.
func TestMemoryCardOfAChatEndsWithTheChat(t *testing.T) {
	for _, ending := range []string{"answered", "stopped", "restarted"} {
		t.Run(ending, func(t *testing.T) {
			w, l, cfg := liveMCPFixture(t)
			object := ownerCardMemory(t, w)
			receipt := submitMCP(t, cfg, `{"submission_id":"keep-it","proposal":{"action":"memory","id":"`+object+`"}}`)
			batch := w.permissions.queue.Take(false)
			if receipt.State != "admitted" || len(batch) != 1 || batch[0].SourceLaunch != l.id {
				t.Fatalf("fixture: %+v %+v", receipt, batch)
			}
			req := batch[0]
			if !w.routeBuildPermission(t.Context(), req) {
				t.Fatal("not handled")
			}
			expireDelivery(t, w, req)
			pollQueue(t, w)
			pollQueue(t, w)
			w.requeueBoardInbox() // The owner hides the Board; the card must survive.
			pollQueue(t, w)
			cards := w.boardInbox()
			if len(cards) != 1 || cards[0].Request != req || len(w.permissions.build.pending) != 0 {
				t.Fatalf("want one owner card: %+v", cards)
			}
			lifecycle, decisions := model.MemoryCandidate, 0
			switch ending {
			case "answered":
				if err := w.decideInbox(t.Context(), ownerAnswer(cards[0], true)); err != nil {
					t.Fatal(err)
				}
				lifecycle, decisions = model.MemoryDurable, 1
			case "stopped":
				w.revokeProposalLease(l)
			case "restarted":
				w.retireProposalMCPForResume(l.dir)
				w.chatRestarted()
				bindWorkspaceMCP(t, w)
			}
			pollQueue(t, w)
			pollQueue(t, w)
			if len(w.boardInbox()) != 0 || !w.permissions.queue.Empty() || len(w.permissions.outstanding) != 0 || len(w.permissions.build.pending) != 0 || len(w.permissions.build.memoryCards) != 0 {
				t.Fatalf("left behind: cards %+v, outstanding %v", w.boardInbox(), w.permissions.outstanding)
			}
			rec, err := w.store.GetMemoryV2(t.Context(), w.projectID, object)
			if decided, _ := recordedDecisions(t, w.runtime, object); err != nil || rec.Lifecycle != lifecycle || len(decided) != decisions {
				t.Fatalf("%+v, decisions %+v, %v", rec, decided, err)
			}
		})
	}
}

// A project saved before this change: its kept memory stays kept, and a
// memory review that was already waiting for the owner comes back as its card.
func TestSavedMemoryAndWaitingReviewSurvive(t *testing.T) {
	w, rt, tr := boardWithNativeChat(t)
	object := ownerCardMemory(t, w)
	kept, err := rt.Store().GetMemoryV2(t.Context(), w.projectID, object)
	if err != nil {
		t.Fatal(err)
	}
	kept.ID, kept.Title, kept.Lifecycle = "MEM-kept-earlier", "Kept earlier", model.MemoryDurable
	kept.ContentDigest = ""
	if err := rt.Store().WriteMemoryV2(t.Context(), kept); err != nil {
		t.Fatal(err)
	}
	req := permission.Request{Kind: "memory", Object: object, Scope: "this project", Who: "worker-1", Reason: "keep the convention"}
	if err := rt.HoldForOwner(t.Context(), req, "decision-before", "claude", "decision timeout", 1); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if !w.routeBuildPermission(t.Context(), req) {
			t.Fatal("not handled")
		}
	}
	if cards := w.boardInbox(); len(cards) != 1 || cards[0].Request != req || len(w.permissions.build.pending) != 0 || len(tr.sentTurns()) != 0 {
		t.Fatalf("the waiting review did not come back as its card: %+v", cards)
	}
	if rec, err := rt.Store().GetMemoryV2(t.Context(), w.projectID, kept.ID); err != nil || rec.Lifecycle != model.MemoryDurable {
		t.Fatalf("kept memory changed: %+v %v", rec, err)
	}
}

// A restarted Marshal shows a waiting card again instead of asking its chat
// once more. After the owner's answer a new request starts over.
func TestOwnerCardReturnsAfterRestart(t *testing.T) {
	marshalDecidesReads(t)
	w, rt, tr := boardWithNativeChat(t)
	req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "this project, until revoked, read-only", Who: "worker-1", Reason: "compare a file"}
	if err := rt.HoldForOwner(t.Context(), req, "decision-before", "claude", "decision timeout", extremeDecisionRedeliveries+1); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if !w.routeBuildPermission(t.Context(), req) {
			t.Fatal("not handled")
		}
	}
	cards := w.boardInbox()
	if len(cards) != 1 || cards[0].Request != req || len(tr.sentTurns()) != 0 || len(w.permissions.build.pending) != 0 {
		t.Fatalf("cards %+v, chat turns %q", cards, tr.sentTurns())
	}
	if err := w.decideInbox(t.Context(), inbox.Decision{RequestKey: req.Key(), Canonical: cards[0].Canonical, Blast: inbox.Blast(cards[0]), Action: 'd'}); err != nil {
		t.Fatal(err)
	}
	if explicitReadGrant(rt, req.Object) || len(w.boardInbox()) != 0 {
		t.Fatal("the owner's refusal did not settle the card")
	}
	if !w.routeBuildPermission(t.Context(), req) || len(tr.sentTurns()) != 1 {
		t.Fatal("a new request after the answer did not start with the Marshal")
	}
}

// The chat relaunching used to retain another author's memory without any
// review. It is now asked again and stays a candidate.
func TestMemoryIsNotRetainedByAChatRelaunch(t *testing.T) {
	w := startupCodexDecisionWorkspace(t)
	req := permission.Request{Kind: "memory", Object: ownerCardMemory(t, w), Scope: "this project", Who: "worker-1", Reason: "keep the convention"}
	w.permissions.build.pending = map[string]*buildPendingDecision{"earlier": {request: req, provider: "codex", launchID: "an-earlier-launch", deadline: time.Now().Add(extremeAwaitForever)}}
	if !w.routeBuildPermission(t.Context(), req) {
		t.Fatal("not handled")
	}
	rec, err := w.store.GetMemoryV2(t.Context(), w.projectID, req.Object)
	if err != nil || rec.Lifecycle != model.MemoryCandidate {
		t.Fatalf("a relaunch retained the memory: %+v %v", rec, err)
	}
	if r := w.permissions.build.redeliver[req.Key()]; r == nil || r.attempts != 1 || w.permissions.queue.Empty() {
		t.Fatal("the review is not asked again")
	}
}

// A memory proposal ends with the chat that submitted it. It is closed
// without a grant, not turned into a card no answer could settle.
func TestMemoryProposalOfAnEndedChatIsClosed(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	w.runtime.SetPermissionSink(nil)
	records, _, err := w.runtime.ProposeContinuation(t.Context(), importer.SessionTranscript{SessionID: "ordinary-history", Provider: "claude", CWD: w.runtime.ProjectRoot(), Messages: []importer.Message{{Role: "assistant", Content: "Convention: keep source provenance when summarising historical facts."}}})
	w.runtime.SetPermissionSink(w.queuePermission)
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	c := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	c.call(t, "marshal_proposal_submit", map[string]any{"submission_id": "ended-chat", "proposal": map[string]string{"action": "memory", "id": records[0].ID}}, true)
	batch := w.permissions.queue.Take(false)
	if len(batch) != 1 || batch[0].SourceLaunch == "" {
		t.Fatalf("fixture has no chat proposal: %+v", batch)
	}
	req := batch[0]
	if err := w.store.ExpireMCPLaunch(t.Context(), w.projectID, req.SourceLaunch); err != nil {
		t.Fatal(err)
	}
	// Only the general path is under test, so the object is not an import.
	req.Object = "MEM-ended-chat"
	w.permissions.outstanding = map[string]bool{req.Key(): true}
	w.settleUnansweredDecision(t.Context(), req, "ended", &buildPendingDecision{provider: "codex"}, "decision timeout")
	if w.permissions.outstanding[req.Key()] || len(w.boardInbox()) != 0 || !w.permissions.queue.Empty() {
		t.Fatal("an ended chat's proposal still waits")
	}
	if decided, _ := recordedDecisions(t, w.runtime, req.Object); len(decided) != 0 {
		t.Fatalf("an ended chat's proposal was decided: %+v", decided)
	}
}

// Once the run is over there is nothing left to ask the owner about.
func TestUnansweredNetworkRequestOfAnEndedRunIsClosed(t *testing.T) {
	marshalDecidesReads(t)
	w, rt := realControlWorkspace(t, "SESSION-ended-network", false)
	req, listener := liveNetworkRequest(t, rt)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	w.settleUnansweredDecision(t.Context(), req, "ended", &buildPendingDecision{provider: "claude"}, "decision timeout")
	decided, waits := recordedDecisions(t, rt, req.Object)
	if len(decided) != 1 || decided[0].Data["allow"] != false || waits != 0 || len(w.boardInbox()) != 0 {
		t.Fatalf("ended run: %+v, %d waits", decided, waits)
	}
}

// The refusal of an unanswered read of a sign-in file is unchanged.
func TestUnansweredCredentialReadIsStillRefused(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-credential-read", false)
	home := t.TempDir()
	t.Setenv("HOME", home)
	req := permission.Request{Kind: "read", Object: filepath.Join(home, ".ssh"), Scope: "this project", Who: "worker-1", Reason: "test"}
	if !app.CredentialReadPath(req.Object) {
		t.Fatal("fixture is not a protected path")
	}
	w.settleUnansweredDecision(t.Context(), req, "protected", &buildPendingDecision{provider: "claude"}, "decision timeout")
	if explicitReadGrant(rt, req.Object) || len(w.boardInbox()) != 0 || w.permissions.build.redeliver[req.Key()] != nil {
		t.Fatal("an unanswered protected read was granted or kept")
	}
}

// After a restart the owner's memory card needs no Marshal chat. A review that
// was not the owner's yet waits for the chat as before.
func TestHeldMemoryShowsItsCardWithoutAChat(t *testing.T) {
	for _, held := range []bool{true, false} {
		w, rt, _ := boardWithNativeChat(t)
		w.stopNativeChat()
		req := permission.Request{Kind: "memory", Object: ownerCardMemory(t, w), Scope: "this project", Who: "worker-1", Reason: "keep the convention"}
		if held {
			if err := rt.HoldForOwner(t.Context(), req, "decision-before", "claude", "decision timeout", 1); err != nil {
				t.Fatal(err)
			}
		}
		w.permissions.queue.Add(req)
		pollQueue(t, w)
		pollQueue(t, w)
		cards := w.boardInbox()
		if held != (len(cards) == 1) {
			t.Fatalf("held %v: cards %+v", held, cards)
		}
		rec, err := w.store.GetMemoryV2(t.Context(), w.projectID, req.Object)
		if err != nil || rec.Lifecycle != model.MemoryCandidate {
			t.Fatalf("decided without an answer: %+v, %v", rec, err)
		}
		if !held {
			continue
		}
		if err := w.decideInbox(t.Context(), ownerAnswer(cards[0], true)); err != nil {
			t.Fatal(err)
		}
		pollQueue(t, w)
		rec, err = w.store.GetMemoryV2(t.Context(), w.projectID, req.Object)
		if err != nil || rec.Lifecycle != model.MemoryDurable || len(w.boardInbox()) != 0 {
			t.Fatalf("the owner's answer: %+v, %v", rec, err)
		}
	}
}
