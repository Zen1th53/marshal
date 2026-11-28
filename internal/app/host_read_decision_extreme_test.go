//go:build !governed && unix

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

func TestHostQueuedProposalDecisionHonorsCancellation(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	host, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	tr := &blockedBrokerTransport{entered: make(chan struct{}), closed: make(chan struct{})}
	if err := host.Brokers().BindBrokerTransport(launch.ID, launch.Owner, launch.Provider, tr); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		raw, _ := json.Marshal(map[string]any{"submission_id": id, "proposal": map[string]string{"action": "read", "path": t.TempDir()}})
		if _, err := host.SubmitProposal(t.Context(), launch, raw, nil); err != nil {
			t.Fatal(err)
		}
	}
	pending := host.PendingPermissions()
	if len(pending) != 2 {
		t.Fatalf("pending: %+v", pending)
	}
	first := make(chan error, 1)
	go func() { first <- host.DecideProposalPermission(local.Context(t.Context()), pending[0], false, "owner") }()
	select {
	case <-tr.entered:
	case <-time.After(time.Second):
		t.Fatal("first decision did not reach receiver")
	}
	observed := make(chan bool, 1)
	go func() { observed <- host.ProposalDecisionDelivered(pending[0]) }()
	select {
	case delivered := <-observed:
		if delivered {
			t.Fatal("blocked delivery reported as delivered")
		}
	case <-time.After(time.Second):
		t.Fatal("delivery observation waited for the provider")
	}
	// The provider remains blocked throughout this call. Its timeout must
	// cancel the waiting decision before either admission or delivery.
	ctx, cancel := context.WithTimeout(local.Context(t.Context()), 20*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() { second <- host.DecideProposalPermission(ctx, pending[1], false, "owner") }()
	select {
	case err := <-second:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting decision: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiting decision ignored cancellation")
	}
	record, err := r.store.MCPProposal(t.Context(), r.ProjectID(), pending[1].ProposalID)
	if err != nil || record.State != "admitted" || len(host.PendingPermissions()) != 2 {
		t.Fatalf("cancelled decision changed authority: %+v %v", record, err)
	}
	shutdown, cancelShutdown := context.WithTimeout(t.Context(), time.Second)
	defer cancelShutdown()
	if err := host.Shutdown(shutdown); err != nil {
		t.Fatal(err)
	}
	if err := <-first; err == nil {
		t.Fatal("shutdown delivery succeeded")
	}
}

func TestHostReadProposalBoardDecisionWithoutTUI(t *testing.T) {
	for _, allow := range []bool{true, false} {
		t.Run(fmt.Sprint(allow), func(t *testing.T) {
			r := architectureServerRuntime(t)
			if err := r.store.InitMCPProposals(t.Context()); err != nil {
				t.Fatal(err)
			}
			host, err := NewExecutionHost(r)
			if err != nil {
				t.Fatal(err)
			}
			defer host.Shutdown(context.Background())
			local, err := r.OpenLocalControl(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			ctx := local.Context(t.Context())
			launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "session"}
			transport := &receivingBrokerTransport{testBrokerTransport: testBrokerTransport{session: launch.Session}}
			if err := host.Brokers().BindBrokerTransport(launch.ID, launch.Owner, launch.Provider, transport); err != nil {
				t.Fatal(err)
			}
			// A running host listener receives a new proposal with no Workspace,
			// terminal initialization, subscription or terminal input loop.
			cfg, closeListener, err := host.Brokers().Listen(func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
				if method == "submit" {
					return host.SubmitProposal(ctx, launch, raw, nil)
				}
				return r.MCPService(nil).ReadProposalReceipt(ctx, launch, raw)
			}, proposalmcp.Options{}, func() { host.Brokers().ReleaseBrokerTransport(launch.ID) })
			if err != nil {
				t.Fatal(err)
			}
			defer closeListener()
			path := t.TempDir()
			raw, _ := json.Marshal(map[string]any{"submission_id": "read", "proposal": map[string]string{"action": "read", "path": path}})
			if _, err := proposalmcp.Call(t.Context(), cfg, "submit", raw); err != nil {
				t.Fatal(err)
			}
			pending := host.PendingPermissions()
			if len(pending) != 1 {
				t.Fatalf("pending requests: %+v", pending)
			}
			req := pending[0]
			var board inbox.View
			board.Update([]boardmodel.InboxItem{boardmodel.NewInboxItem(req)})
			action := 'd'
			if allow {
				action = 'a'
			}
			if !board.Begin(action) {
				t.Fatal("Board refused to begin confirmation")
			}
			decision, ok := board.Confirm()
			if !ok || decision.Allow != allow || decision.RequestKey != req.Key() {
				t.Fatalf("Board confirmation: %+v %v", decision, ok)
			}
			source := fmt.Sprintf("operator inbox; id=%s; blast=%s; action=%c; result=%t", decision.Canonical, decision.Blast, decision.Action, decision.Allow)
			if err := host.DecideReadProposal(t.Context(), req, allow, source); !errors.Is(err, authz.ErrDenied) {
				t.Fatalf("unauthenticated decision: %v", err)
			}
			changed := req
			changed.Object = t.TempDir()
			if err := host.DecideReadProposal(ctx, changed, allow, source); err == nil {
				t.Fatal("changed request applied")
			}
			transport.err = errors.New("receiver unavailable")
			if err := host.DecideReadProposal(ctx, req, allow, source); !errors.Is(err, transport.err) {
				t.Fatalf("delivery error lost: %v", err)
			}
			if len(host.PendingPermissions()) != 1 {
				t.Fatal("failed delivery dropped the decision")
			}
			transport.err = nil
			for range 2 {
				if err := host.DecideReadProposal(ctx, req, allow, source); err != nil {
					t.Fatal(err)
				}
			}
			outcome := "declined"
			if allow {
				outcome = "applied"
			}
			if len(transport.turns) != 1 || transport.turns[0].ID != "decision:"+req.ProposalID || !strings.Contains(transport.turns[0].Text, outcome+": "+path) {
				t.Fatalf("Marshal delivery: %+v", transport.turns)
			}
			if len(host.PendingPermissions()) != 0 {
				t.Fatal("delivered decision remained pending")
			}
			grants, err := r.OperatorReadGrants(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			canonical, err := filepath.EvalSymlinks(path)
			if err != nil || len(grants) != 1 || grants[0].Folder != canonical || grants[0].Allowed != allow {
				t.Fatalf("canonical read grant: %+v %v", grants, err)
			}
			if err := host.DecideReadProposal(ctx, req, !allow, source); !errors.Is(err, model.ErrConflict) {
				t.Fatalf("changed decision replay: %v", err)
			}
			out, err := proposalmcp.Call(t.Context(), cfg, "receipt", json.RawMessage(`{"submission_id":"read"}`))
			if err != nil {
				t.Fatal(err)
			}
			var receipt MCPProposalReceipt
			if err := json.Unmarshal(out, &receipt); err != nil || receipt.State != map[bool]string{true: "applied", false: "denied"}[allow] {
				t.Fatalf("receipt: %s %v", out, err)
			}
			events, err := r.store.ListEvents(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, event := range events {
				if event.Type == "PERMISSION_DECIDED" && event.Data["source_occurrence"] == req.ProposalID {
					count++
					if event.Data["allow"] != allow || event.Data["source"] != source {
						t.Fatalf("decision audit changed: %+v", event)
					}
				}
			}
			if count != 1 {
				t.Fatalf("decision applied %d times", count)
			}
			raw, _ = json.Marshal(map[string]any{"submission_id": "revoked", "proposal": map[string]string{"action": "read", "path": t.TempDir()}})
			if _, err := proposalmcp.Call(t.Context(), cfg, "submit", raw); err != nil {
				t.Fatal(err)
			}
			revoked := host.PendingPermissions()[0]
			host.Brokers().ReleaseBrokerTransport(launch.ID)
			closeListener()
			if err := host.DecideReadProposal(ctx, revoked, true, source); err == nil {
				t.Fatal("revoked launch applied a grant")
			}
			saved, err := r.store.MCPProposal(t.Context(), r.ProjectID(), revoked.ProposalID)
			if err != nil || saved.State != "admitted" || len(transport.turns) != 1 {
				t.Fatalf("revoked launch changed authority: %+v %v", saved, err)
			}
		})
	}
}
