//go:build linux && !governed

package tui

import (
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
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

// liveNetworkRequest publishes a live run that waits for one destination.
func liveNetworkRequest(t *testing.T, rt *app.Runtime) (permission.Request, net.Listener) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "p.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	req := permission.Request{Kind: "network", RunID: "RUN-owner-card", TaskID: "TASK-owner-card", Object: "packages.example:443", Scope: "this worker run only", Who: "worker-1", Reason: "download a package"}
	for _, e := range []struct {
		id   string
		kind events.EventType
		data map[string]any
	}{
		{"owner-card-scope", events.EventTypeNetworkEgressRequested, map[string]any{"source": "run scope", "allowed_endpoints": []string{}}},
		{"owner-card-refusal", events.EventTypeNetworkEgressNotification, map[string]any{"endpoint": req.Object, "requestable": true}},
	} {
		e.data["scope_socket"], e.data["provider"] = socket, "codex"
		if _, err := rt.Store().Append(t.Context(), events.Event{ID: e.id, Type: e.kind, Subject: "worker-1", RunID: req.RunID, TaskID: req.TaskID, At: time.Now().UTC(), Data: e.data}); err != nil {
			t.Fatal(err)
		}
	}
	return req, listener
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
	for _, kind := range []string{"memory", "read", "network", "credential"} {
		t.Run(kind, func(t *testing.T) {
			w, rt, _ := boardWithNativeChat(t)
			var req permission.Request
			applied := func() bool { return false }
			switch kind {
			case "memory":
				req = permission.Request{Kind: kind, Object: ownerCardMemory(t, w), Scope: "this project", Who: "worker-1", Reason: "keep the convention"}
				applied = func() bool {
					rec, err := rt.Store().GetMemoryV2(t.Context(), w.projectID, req.Object)
					return err == nil && rec.Lifecycle == model.MemoryDurable
				}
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
				if kind != "memory" && window > time.Hour {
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
