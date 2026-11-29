//go:build !governed && unix

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

func TestHostSettingProposalBoardDecisionWithoutTUI(t *testing.T) {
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
			raw := json.RawMessage(`{"submission_id":"setting","proposal":{"action":"setting","key":"control","value":"strict"}}`)
			if _, err := proposalmcp.Call(t.Context(), cfg, "submit", raw); err != nil {
				t.Fatal(err)
			}
			pending := host.PendingPermissions()
			if len(pending) != 1 {
				t.Fatalf("pending requests: %+v", pending)
			}
			req := pending[0]
			object := req.Object
			before, err := r.store.GetMarshalSettings(ctx, r.ProjectID())
			if err != nil {
				t.Fatal(err)
			}
			var board inbox.View
			board.Update([]boardmodel.InboxItem{boardmodel.NewInboxItem(req)})
			action := 'd'
			if allow {
				action = 'a'
			}
			if !board.Begin(action) {
				t.Fatal("Board refused to begin confirmation")
			}
			if _, ok := board.Confirm(); ok {
				t.Fatal("setting decision bypassed the Board's typed confirmation")
			}
			item, ok := board.Current()
			if !ok {
				t.Fatal("missing Board item")
			}
			board.Input(item.Canonical)
			decision, ok := board.Confirm()
			if !ok || decision.Allow != allow || decision.RequestKey != req.Key() {
				t.Fatalf("Board confirmation: %+v %v", decision, ok)
			}
			source := fmt.Sprintf("operator inbox; id=%s; blast=%s; action=%c; result=%t", decision.Canonical, decision.Blast, decision.Action, decision.Allow)
			if err := host.DecideProposalPermission(t.Context(), req, allow, source); !errors.Is(err, authz.ErrDenied) {
				t.Fatalf("unauthenticated decision: %v", err)
			}
			changed := req
			changed.Object = "/marshal settings execution-rights small-tasks"
			if err := host.DecideProposalPermission(ctx, changed, allow, source); err == nil {
				t.Fatal("changed request applied")
			}
			transport.err = errors.New("receiver unavailable")
			if err := host.DecideProposalPermission(ctx, req, allow, source); !errors.Is(err, transport.err) {
				t.Fatalf("delivery error lost: %v", err)
			}
			if len(host.PendingPermissions()) != 1 {
				t.Fatal("failed delivery dropped the decision")
			}
			transport.err = nil
			for range 2 {
				if err := host.DecideProposalPermission(ctx, req, allow, source); err != nil {
					t.Fatal(err)
				}
			}
			outcome := "declined"
			if allow {
				outcome = "applied"
			}
			if len(transport.turns) != 1 || transport.turns[0].ID != "decision:"+req.ProposalID || !strings.Contains(transport.turns[0].Text, outcome+": "+object) {
				t.Fatalf("Marshal delivery: %+v", transport.turns)
			}
			if len(host.PendingPermissions()) != 0 {
				t.Fatal("delivered decision remained pending")
			}
			after, err := r.store.GetMarshalSettings(ctx, r.ProjectID())
			if err != nil {
				t.Fatal(err)
			}
			if allow {
				if string(after.Value.Control) != "strict" || after.Revision != before.Revision+1 {
					t.Fatalf("setting not applied once: %+v", after)
				}
			} else if after.Revision != before.Revision || after.Value != before.Value {
				t.Fatal("denied setting changed")
			}
			if err := host.DecideProposalPermission(ctx, req, !allow, source); !errors.Is(err, model.ErrConflict) {
				t.Fatalf("changed decision replay: %v", err)
			}
			out, err := proposalmcp.Call(t.Context(), cfg, "receipt", json.RawMessage(`{"submission_id":"setting"}`))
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
			raw = json.RawMessage(`{"submission_id":"revoked","proposal":{"action":"setting","key":"control","value":"free"}}`)
			if _, err := proposalmcp.Call(t.Context(), cfg, "submit", raw); err != nil {
				t.Fatal(err)
			}
			revoked := host.PendingPermissions()[0]
			host.Brokers().ReleaseBrokerTransport(launch.ID)
			closeListener()
			if err := host.DecideProposalPermission(ctx, revoked, true, source); err == nil {
				t.Fatal("revoked launch applied a setting decision")
			}
			saved, err := r.store.MCPProposal(t.Context(), r.ProjectID(), revoked.ProposalID)
			if err != nil || saved.State != "admitted" || len(transport.turns) != 1 {
				t.Fatalf("revoked launch changed authority: %+v %v", saved, err)
			}
		})
	}
}
