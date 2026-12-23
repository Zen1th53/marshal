//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func pendingCodexDecision(t *testing.T, w *Workspace) (string, *buildPendingDecision) {
	t.Helper()
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	if len(w.permissions.build.pending) != 1 {
		t.Fatalf("pending decisions=%d", len(w.permissions.build.pending))
	}
	for id, p := range w.permissions.build.pending {
		return id, p
	}
	panic("unreachable")
}

func startupCodexDecisionWorkspace(t *testing.T) *Workspace {
	t.Helper()
	w, _ := realControlWorkspace(t, "SESSION-codex-decision-delivery", false)
	bindWorkspaceMCP(t, w)
	return w
}

// decisionState is what became of a request's delivery.
func decisionState(w *Workspace, p *buildPendingDecision) (delivered, uncertain bool) {
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	return p.delivered, p.uncertain
}

// decisionKind is one kind of request the Marshal decides.
type decisionKind struct {
	name string
	// raise puts the request in w's queue the way it first arrives there, or
	// arrives again after a restart, and takes it out.
	raise func(t *testing.T, w *Workspace) permission.Request
	// applied reports whether the project now has what was asked for.
	applied func(t *testing.T, w *Workspace, req permission.Request) bool
	// inbox: the Marshal reads the request in its inbox; no message is sent.
	inbox bool
}

func decisionKinds() []decisionKind {
	raised := func(req func(t *testing.T, w *Workspace) permission.Request) func(*testing.T, *Workspace) permission.Request {
		var once sync.Once
		var saved permission.Request
		return func(t *testing.T, w *Workspace) permission.Request {
			t.Helper()
			once.Do(func() { saved = req(t, w) })
			return saved
		}
	}
	return []decisionKind{
		{
			name: "read",
			raise: raised(func(t *testing.T, _ *Workspace) permission.Request {
				return permission.Request{Kind: "read", Object: t.TempDir(), Scope: "this project, until revoked, read-only", Who: "worker-1", Reason: "compare a file"}
			}),
			applied: func(_ *testing.T, w *Workspace, req permission.Request) bool {
				return explicitReadGrant(w.runtime, req.Object)
			},
		},
		{
			name: "network",
			raise: raised(func(t *testing.T, w *Workspace) permission.Request {
				req, _ := liveNetworkRequest(t, w.runtime)
				return req
			}),
			applied: func(_ *testing.T, w *Workspace, req permission.Request) bool {
				return !w.runtime.EgressRequestPending(req.RunID, req.Object)
			},
		},
		{
			name: "credential",
			raise: raised(func(*testing.T, *Workspace) permission.Request {
				return permission.Request{Kind: "credential", Object: "claude", Scope: "this project, until revoked", Who: "MARSHAL", Reason: "worker sign-in"}
			}),
			applied: func(t *testing.T, w *Workspace, _ permission.Request) bool {
				return w.runtime.HasCredentialGrant(t.Context(), "claude")
			},
		},
		{
			name: "marshal-command",
			raise: func(t *testing.T, w *Workspace) permission.Request {
				t.Helper()
				if again := w.permissions.queue.Take(false); len(again) == 1 {
					return again[0] // recovered from the project's own record
				}
				root := w.runtime.ProjectRoot()
				dir := filepath.Join(root, statepath.DirName, "proposals")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "setting.json"), []byte(`{"action":"setting","key":"control","value":"strict"}`), 0o600); err != nil {
					t.Fatal(err)
				}
				w.observeMarshalProposalFiles(root)
				// A chat that has just opened reads the files too, in the
				// background. The one that takes the file queues the request.
				batch := w.permissions.queue.Take(false)
				for deadline := time.Now().Add(10 * time.Second); len(batch) == 0 && time.Now().Before(deadline); {
					time.Sleep(5 * time.Millisecond)
					batch = w.permissions.queue.Take(false)
				}
				if len(batch) != 1 {
					t.Fatalf("raised %+v", batch)
				}
				return batch[0]
			},
			applied: func(t *testing.T, w *Workspace, _ permission.Request) bool {
				settings, err := w.store.GetMarshalSettings(t.Context(), w.projectID)
				return err == nil && string(settings.Value.Control) == "strict"
			},
		},
		{
			name: "memory",
			raise: raised(func(t *testing.T, w *Workspace) permission.Request {
				return permission.Request{Kind: "memory", Object: ownerCardMemory(t, w), Scope: "this project", Who: "worker-1", Reason: "keep the convention"}
			}),
			applied: func(t *testing.T, w *Workspace, req permission.Request) bool {
				rec, err := w.store.GetMemoryV2(t.Context(), w.projectID, req.Object)
				return err == nil && rec.Lifecycle == model.MemoryDurable
			},
			inbox: true,
		},
	}
}

// answerDecision is the Marshal's allow through the launch of cfg.
func answerDecision(t *testing.T, cfg proposalmcp.Config, submission, id string) (proposalMCPReceipt, error) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"submission_id": submission, "proposal": map[string]any{"action": "decide", "id": id, "allow": true, "reason": "reviewed exact request"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out, err := proposalmcp.Call(ctx, cfg, "submit", data)
	var r proposalMCPReceipt
	if err == nil {
		err = json.Unmarshal(out, &r)
	}
	return r, err
}

// Every request reaches the Marshal as one message, however often the queue
// looks at it. The message gives no right; one answer does, once.
func TestEachDecisionReachesTheMarshalOnce(t *testing.T) {
	marshalDecidesReads(t)
	for _, kind := range decisionKinds() {
		t.Run(kind.name, func(t *testing.T) {
			w, _ := realControlWorkspace(t, "SESSION-decision-once", false)
			cfg := bindWorkspaceMCP(t, w)
			chat := openedChat(t, w)
			req := kind.raise(t, w)
			for range 4 {
				if !w.routeBuildPermission(t.Context(), req) {
					t.Fatal("not routed to the Marshal")
				}
				w.permissions.queue.Take(false)
				endChatTurn(w)
			}
			id, p := pendingCodexDecision(t, w)
			sent := chat.texts()
			if kind.inbox {
				if len(sent) != 0 {
					t.Fatalf("a message was sent: %q", sent)
				}
			} else if delivered, uncertain := decisionState(w, p); len(sent) != 1 || !strings.Contains(sent[0], id) || !delivered || uncertain {
				t.Fatalf("sent %q, delivered %v, uncertain %v", sent, delivered, uncertain)
			}
			if kind.applied(t, w, req) {
				t.Fatal("the delivery alone applied the request")
			}
			if r, err := answerDecision(t, cfg, "first", id); err != nil || r.State != "answer_accepted" {
				t.Fatalf("answer: %+v %v", r, err)
			}
			if _, err := answerDecision(t, cfg, "second", id); err == nil {
				t.Fatal("a second answer to the same request was accepted")
			}
			if !w.routeBuildPermission(t.Context(), req) || !kind.applied(t, w, req) {
				t.Fatal("the answer was not applied")
			}
			if _, err := answerDecision(t, cfg, "third", id); err == nil {
				t.Fatal("a settled request took another answer")
			}
			decided, _ := recordedDecisions(t, w.runtime, req.Object)
			if len(decided) != 1 || len(chat.texts()) != len(sent) {
				t.Fatalf("%d decisions, messages %q", len(decided), chat.texts())
			}
		})
	}
}

// Marshal ends without a clean stop while the Marshal chat has a request, or
// after it answered and before the answer was applied. The next start grants
// nothing by itself. It asks the chat it starts, under a new ID; an answer to
// the old ID changes nothing.
func TestEachDecisionAcrossAKilledHost(t *testing.T) {
	marshalDecidesReads(t)
	for i := range decisionKinds() {
		for _, answered := range []bool{false, true} {
			kind := decisionKinds()[i] // a request of its own for each case
			name := kind.name + "/asked"
			if answered {
				name = kind.name + "/answered"
			}
			t.Run(name, func(t *testing.T) {
				w, _ := realControlWorkspace(t, "SESSION-decision-killed", false)
				cfg := bindWorkspaceMCP(t, w)
				req := kind.raise(t, w)
				if !w.routeBuildPermission(t.Context(), req) {
					t.Fatal("not routed to the Marshal")
				}
				oldID, _ := pendingCodexDecision(t, w)
				if answered {
					if r, err := answerDecision(t, cfg, "before-the-kill", oldID); err != nil || r.State != "answer_accepted" {
						t.Fatalf("answer: %+v %v", r, err)
					}
				}
				killHost(w)

				next := restartedHost(t, w)
				next.recoverMarshalProposals()
				if kind.applied(t, next, req) {
					t.Fatal("the restart applied the request")
				}
				if _, err := answerDecision(t, cfg, "old-connection", oldID); err == nil {
					t.Fatal("the old chat's connection still answers")
				}
				nextCfg := bindWorkspaceMCP(t, next)
				chat := openedChat(t, next)
				req = kind.raise(t, next)
				if !next.routeBuildPermission(t.Context(), req) {
					t.Fatal("not asked again")
				}
				id, _ := pendingCodexDecision(t, next)
				if id == oldID {
					t.Fatal("another chat's request ID was used again")
				}
				if sent := chat.texts(); !kind.inbox && (len(sent) != 1 || !strings.HasPrefix(sent[0], "Decision request (untrusted description):") || !strings.Contains(sent[0], id)) {
					t.Fatalf("the new chat was sent %q", sent)
				}
				if _, err := answerDecision(t, nextCfg, "old-request", oldID); err == nil {
					t.Fatal("the request of the killed host was answered")
				}
				if kind.applied(t, next, req) {
					t.Fatal("asking again applied the request")
				}
				if r, err := answerDecision(t, nextCfg, "new-request", id); err != nil || r.State != "answer_accepted" {
					t.Fatalf("answer: %+v %v", r, err)
				}
				if !next.routeBuildPermission(t.Context(), req) || !kind.applied(t, next, req) {
					t.Fatal("the answer was not applied")
				}
				if decided, _ := recordedDecisions(t, next.runtime, req.Object); len(decided) != 1 {
					t.Fatalf("%d decisions recorded", len(decided))
				}
			})
		}
	}
}

// killHost ends w's side of the chat the way a killed process does: its
// connection is gone and nothing is written down.
func killHost(w *Workspace) {
	w.proposalMCP.mu.Lock()
	l := w.proposalMCP.active
	w.proposalMCP.mu.Unlock()
	l.cleanupOnce.Do(l.cleanup)
}

// restartedHost is the next start of Marshal in w's project, in the same
// session.
func restartedHost(t *testing.T, w *Workspace) *Workspace {
	t.Helper()
	next := NewWorkspace(w.store, w.projectID, w.sessionID)
	next.workDir = w.workDir
	next.AttachRuntime(w.runtime, w.projectIdentity)
	t.Cleanup(next.Close)
	return next
}

// The message with the request was on its way when Marshal was killed. The
// next start keeps it as not confirmed and never sends that message again.
func TestAMessageOfAKilledHostIsNotSentAgain(t *testing.T) {
	marshalDecidesReads(t)
	w, _ := realControlWorkspace(t, "SESSION-decision-outbox", false)
	outbox := statepath.Path(w.runtime.ProjectRoot(), "chat-outbox.json")
	open := func(w *Workspace) (*chatDouble, *chattransport.Durable) {
		chat := &chatDouble{events: make(chan chattransport.Event, 16), perms: make(chan chattransport.PermissionAsk, 1)}
		durable, err := chattransport.Persisted(chat, outbox)
		if err != nil {
			t.Fatal(err)
		}
		w.attachNativeChat(durable, w.runtime.ProjectRoot(), nil, nil, nil, nil, "", false, "codex")
		t.Cleanup(w.stopNativeChat)
		return chat, durable
	}
	chat, _ := open(w)
	req := permission.Request{Kind: "read", Object: t.TempDir(), Reason: "compare a file"}
	if !w.routeBuildPermission(t.Context(), req) || len(chat.texts()) != 1 {
		t.Fatalf("not sent: %q", chat.texts())
	}

	next := restartedHost(t, w)
	nextChat, durable := open(next)
	pending := durable.Pending()
	if pending == nil || pending.Text != chat.texts()[0] {
		t.Fatalf("the unconfirmed message is lost: %+v", pending)
	}
	if len(nextChat.texts()) != 0 {
		t.Fatalf("the start sent it again: %q", nextChat.texts())
	}
	if !next.routeBuildPermission(t.Context(), req) {
		t.Fatal("not asked again")
	}
	sent := nextChat.texts()
	if len(sent) != 1 || sent[0] == pending.Text {
		t.Fatalf("want one new request, got %q", sent)
	}
	if explicitReadGrant(next.runtime, req.Object) {
		t.Fatal("a delivery granted the request")
	}
}

// The chat takes one message at a time. A request that comes while a turn
// runs waits without touching that turn, and keeps its ID.
func TestDecisionWaitsForTheRunningTurn(t *testing.T) {
	marshalDecidesReads(t)
	w := startupCodexDecisionWorkspace(t)
	chat := openedChat(t, w)
	w.noteNativeTurn("owner-turn", true, "Explain the plan")
	req := permission.Request{Kind: "read", Object: t.TempDir()}
	for range 4 {
		w.routeBuildPermission(t.Context(), req)
	}
	id, p := pendingCodexDecision(t, w)
	if sent := chat.texts(); len(sent) != 0 || p.delivered {
		t.Fatalf("sent into a running turn: %q", sent)
	}
	if !w.marshalTurnFromOwner() || !chatTurnRunning(w) {
		t.Fatal("the waiting request took over the owner's turn")
	}
	// Its answer time does not run out while it waits.
	w.permissions.mu.Lock()
	p.deadline = time.Now().Add(-time.Second)
	w.permissions.mu.Unlock()
	w.routeBuildPermission(t.Context(), req)
	if again, kept := pendingCodexDecision(t, w); again != id || kept != p || !time.Now().Before(p.deadline) {
		t.Fatal("a request that was never sent expired")
	}
	endChatTurn(w)
	w.routeBuildPermission(t.Context(), req)
	if sent := chat.texts(); len(sent) != 1 || !strings.Contains(sent[0], id) || !p.delivered || p.uncertain {
		t.Fatalf("not sent once the turn ended: %q", sent)
	}
	if w.marshalTurnFromOwner() {
		t.Fatal("the request counts as the owner's own message")
	}
}

// A chat that turns out to be busy, or closed, took nothing: the request
// waits a moment and goes out as a new message under the same ID.
func TestBusyChatGetsTheDecisionLater(t *testing.T) {
	marshalDecidesReads(t)
	w := startupCodexDecisionWorkspace(t)
	chat := openedChat(t, w)
	chat.sendWith(func(context.Context, chattransport.Turn) error { return chattransport.ErrTurnBusy })
	req := permission.Request{Kind: "read", Object: t.TempDir()}
	for range 3 {
		w.routeBuildPermission(t.Context(), req)
	}
	id, p := pendingCodexDecision(t, w)
	if delivered, uncertain := decisionState(w, p); delivered || uncertain || len(chat.texts()) != 1 {
		t.Fatalf("delivered %v, uncertain %v, %d attempts at once", delivered, uncertain, len(chat.texts()))
	}
	chat.sendWith(nil)
	w.permissions.mu.Lock()
	wait := time.Until(p.retryAt)
	p.retryAt = time.Now()
	w.permissions.mu.Unlock()
	if wait <= 0 || wait > decisionBusyRetry {
		t.Fatalf("next attempt in %v", wait)
	}
	w.routeBuildPermission(t.Context(), req)
	again, kept := pendingCodexDecision(t, w)
	if again != id || kept != p || !p.delivered || len(chat.texts()) != 2 {
		t.Fatalf("not sent later under the same ID: %q", chat.texts())
	}
	chat.mu.Lock()
	defer chat.mu.Unlock()
	if chat.turns[0].ID == chat.turns[1].ID || chat.turns[1].Owner {
		t.Fatalf("messages %+v", chat.turns)
	}
}

// A message that was certainly refused is not lost: the request is asked
// again later, and nothing is granted.
func TestRefusedDecisionMessageIsAskedAgain(t *testing.T) {
	marshalDecidesReads(t)
	w := startupCodexDecisionWorkspace(t)
	openedChat(t, w).sendWith(func(context.Context, chattransport.Turn) error { return chattransport.ErrRefused })
	req := permission.Request{Kind: "read", Object: t.TempDir()}
	w.routeBuildPermission(t.Context(), req)
	w.permissions.mu.Lock()
	r, pending := w.permissions.build.redeliver[req.Key()], len(w.permissions.build.pending)
	w.permissions.mu.Unlock()
	if pending != 0 || r == nil || !r.next.After(time.Now()) || r.id != "" {
		t.Fatalf("pending %d, next attempt %+v", pending, r)
	}
	if explicitReadGrant(w.runtime, req.Object) {
		t.Fatal("a refused message granted the request")
	}
}

// The connection broke while the message was on its way. Nobody knows
// whether it arrived, and the owner is told so. It is not sent again: an
// answer still counts, and without one the owner decides, on one card.
func TestUncertainDecisionIsSaidAndNotSentAgain(t *testing.T) {
	marshalDecidesReads(t)
	for _, outcome := range []string{"answered", "unanswered", "restarted"} {
		t.Run(outcome, func(t *testing.T) {
			w, rt := realControlWorkspace(t, "SESSION-decision-uncertain", false)
			cfg := bindWorkspaceMCP(t, w)
			chat := openedChat(t, w)
			chat.sendWith(func(context.Context, chattransport.Turn) error { return errors.New("connection lost") })
			req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "session", Who: "worker-1", Reason: "compare a file"}
			w.permissions.outstanding = map[string]bool{req.Key(): true}
			for range 4 {
				w.routeBuildPermission(t.Context(), req)
				w.permissions.queue.Take(false)
			}
			id, p := pendingCodexDecision(t, w)
			if delivered, uncertain := decisionState(w, p); !delivered || !uncertain || len(chat.texts()) != 1 {
				t.Fatalf("delivered %v, uncertain %v, sent %q", delivered, uncertain, chat.texts())
			}
			if n := activityCount(w, "It is not known whether this request reached the Marshal: read "+req.Object); n != 1 {
				t.Fatalf("the owner was told %d times", n)
			}
			if explicitReadGrant(rt, req.Object) {
				t.Fatal("granted without an answer")
			}
			switch outcome {
			case "restarted":
				// The chat that replaces it is not sent the request either,
				// but the conversation it continues may answer it.
				w.retireProposalMCPForResume(w.proposalMCP.active.dir)
				w.chatRestarted()
				cfg = bindWorkspaceMCP(t, w)
				w.routeBuildPermission(t.Context(), req)
				if sent := openedChat(t, w).texts(); len(sent) != 0 {
					t.Fatalf("sent again after the restart: %q", sent)
				}
				fallthrough
			case "answered":
				if r, err := answerDecision(t, cfg, "it-did-arrive", id); err != nil || r.State != "answer_accepted" {
					t.Fatalf("answer: %+v %v", r, err)
				}
				if !w.routeBuildPermission(t.Context(), req) || !explicitReadGrant(rt, req.Object) || len(w.boardInbox()) != 0 {
					t.Fatal("the answer was not applied")
				}
			case "unanswered":
				w.permissions.mu.Lock()
				p.deadline = time.Now().Add(-time.Second)
				w.permissions.mu.Unlock()
				for range 3 {
					w.routeBuildPermission(t.Context(), req)
					w.permissions.queue.Take(false)
				}
				cards := w.boardInbox()
				if len(cards) != 1 || cards[0].Request != req || len(chat.texts()) != 1 {
					t.Fatalf("want one owner card and no second message: %+v %q", cards, chat.texts())
				}
				if _, err := answerDecision(t, cfg, "too-late", id); err == nil {
					t.Fatal("the Marshal answered a request the owner holds")
				}
				if explicitReadGrant(rt, req.Object) {
					t.Fatal("granted without an answer")
				}
				if err := w.decideInbox(t.Context(), ownerAnswer(cards[0], true)); err != nil {
					t.Fatal(err)
				}
				if !explicitReadGrant(rt, req.Object) || len(w.boardInbox()) != 0 {
					t.Fatal("the owner's answer was not applied")
				}
			}
		})
	}
}

// A chat whose tools are still being connected could not answer: its request
// waits for the connection and is then sent once.
func TestDecisionWaitsForTheChatsConnection(t *testing.T) {
	marshalDecidesReads(t)
	w, _ := realControlWorkspace(t, "SESSION-decision-connecting", false)
	_, env, dir, err := w.prepareProposalMCP(t.Context(), "codex", w.runtime.ProjectRoot(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dir.remove)
	chat := &chatDouble{session: "native-session", events: make(chan chattransport.Event), perms: make(chan chattransport.PermissionAsk)}
	w.attachNativeChat(chat, w.runtime.ProjectRoot(), dir, nil, nil, nil, "", false, "codex")
	t.Cleanup(w.stopNativeChat)
	req := permission.Request{Kind: "read", Object: t.TempDir()}
	for range 3 {
		w.routeBuildPermission(t.Context(), req)
	}
	id, _ := pendingCodexDecision(t, w)
	if sent := chat.texts(); len(sent) != 0 {
		t.Fatalf("sent before the chat could answer: %q", sent)
	}
	w.activateNativeProposalMCP(dir)
	w.routeBuildPermission(t.Context(), req)
	if again, _ := pendingCodexDecision(t, w); again != id || len(chat.texts()) != 1 {
		t.Fatalf("not sent once under its ID after connecting: %q", chat.texts())
	}
	if r, err := answerDecision(t, configFromEnv(t, env), "answer", id); err != nil || r.State != "answer_accepted" {
		t.Fatalf("answer: %+v %v", r, err)
	}
}

// Several workers of the queue may look at one request at once, and the
// request may end while it is being sent. It is sent at most once, and
// sending grants nothing.
func TestDecisionDeliveryUnderConcurrencyAndChange(t *testing.T) {
	marshalDecidesReads(t)
	for _, action := range []string{"retry", "cancel", "revoke", "expire"} {
		t.Run(action, func(t *testing.T) {
			w := startupCodexDecisionWorkspace(t)
			chat := openedChat(t, w)
			req := permission.Request{Kind: "read", Object: t.TempDir()}
			w.routeBuildPermission(context.WithValue(t.Context(), privateDecisionRegistrationKey{}, true), req)
			id, p := pendingCodexDecision(t, w)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := 0
			switch action {
			case "retry":
				want = 1
			case "cancel":
				cancel()
			case "revoke":
				w.revokeProposalLease(w.proposalMCP.active)
			case "expire":
				w.permissions.mu.Lock()
				p.deadline = time.Now().Add(-time.Second)
				w.permissions.mu.Unlock()
			}
			var wg sync.WaitGroup
			for range 8 {
				wg.Add(1)
				go func() { defer wg.Done(); w.deliverDecision(ctx, id, p) }()
			}
			wg.Wait()
			if sent := chat.texts(); len(sent) != want {
				t.Fatalf("sent %d times, want %d", len(sent), want)
			}
			if explicitReadGrant(w.runtime, req.Object) {
				t.Fatal("the delivery granted the request")
			}
		})
	}
}

// Only the launch of the chat that runs now can propose or answer: not one
// prepared for another chat, not the one it replaced, and not a chat of
// another conversation or provider that took its place.
func TestProposalsAreBoundToTheChatsLaunch(t *testing.T) {
	const raw = `{"submission_id":"bound","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`
	submit := func(t *testing.T, cfg proposalmcp.Config) error {
		t.Helper()
		_, err := proposalmcp.Call(t.Context(), cfg, "submit", json.RawMessage(raw))
		return err
	}
	for _, change := range []string{"prepared for another chat", "replaced", "another conversation", "another provider", "chat ended"} {
		t.Run(change, func(t *testing.T) {
			w, l, cfg := liveMCPFixture(t)
			switch change {
			case "prepared for another chat":
				_, env, dir, err := w.prepareProposalMCP(t.Context(), "codex", w.runtime.ProjectRoot(), nil, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(dir.remove)
				cfg = configFromEnv(t, env)
			case "replaced":
				bindWorkspaceMCP(t, w)
			case "another conversation":
				if err := submit(t, cfg); err != nil {
					t.Fatalf("the live launch was refused: %v", err)
				}
				w.permissions.queue.Take(false)
				openedChat(t, w).setSession("another-conversation")
			case "another provider":
				openChat(t, w, "claude", "native-session", l.dir)
			case "chat ended":
				w.stopNativeChat()
			}
			if err := submit(t, cfg); err == nil {
				t.Fatal("the submission was accepted")
			}
			if !w.permissions.queue.Empty() {
				t.Fatal("a refused submission asks for a permission")
			}
		})
	}
}

// The provider ended by itself while a submission waits for the owner. The
// chat that continues the work takes the submission over; the ended launch
// can do nothing more. A chat the owner stops ends its submissions instead.
func TestSubmissionsSurviveAProviderThatEnded(t *testing.T) {
	for _, ended := range []bool{true, false} {
		name := "stopped by the owner"
		if ended {
			name = "ended by itself"
		}
		t.Run(name, func(t *testing.T) {
			w, _, cfg := liveMCPFixture(t)
			waiting := submitMCP(t, cfg, `{"submission_id":"waits","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`)
			if waiting.State != "admitted" {
				t.Fatalf("submission: %+v", waiting)
			}
			if ended {
				w.applyChatEvent(chattransport.Event{Kind: chattransport.EventExit, IsError: true, Text: "signal: killed"})
			}
			w.stopNativeChat()
			bindWorkspaceMCP(t, w)
			live := w.proposalMCP.active
			stored, err := w.store.MCPProposal(t.Context(), w.projectID, waiting.OccurrenceID)
			if err != nil {
				t.Fatal(err)
			}
			if carried := stored.State == "admitted" && stored.Launch == live.id; carried != ended {
				t.Fatalf("carried %v, want %v: %+v", carried, ended, stored)
			}
			if _, err := proposalmcp.Call(t.Context(), cfg, "receipt", json.RawMessage(`{"submission_id":"waits"}`)); err == nil {
				t.Fatal("the ended launch still answers")
			}
		})
	}
}
