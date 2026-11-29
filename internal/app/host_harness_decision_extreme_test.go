//go:build !governed && unix

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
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

func TestHostHarnessProposalBoardDecisionWithoutTUI(t *testing.T) {
	for _, mode := range []string{"allow", "deny", "failure"} {
		allow := mode != "deny"
		t.Run(mode, func(t *testing.T) {
			bin := t.TempDir()
			stub := `#!/bin/sh
if [ "$1" = "--version" ]; then printf '1.18.16\n'; exit 0; fi
if [ "$1" = "run" ] && [ "$2" = "--help" ]; then printf 'opencode run --format json --model MODEL\n'; exit 0; fi
printf '%s\n' '{"type":"text","part":{"text":"MARSHAL_PROBE_OK"}}'
`
			if mode == "failure" {
				stub = "#!/bin/sh\nexit 1\n"
			}
			if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(stub), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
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
			raw := json.RawMessage(`{"submission_id":"harness","proposal":{"action":"harness-verify","provider":"opencode","model":"opencode/test"}}`)
			if _, err := proposalmcp.Call(t.Context(), cfg, "submit", raw); err != nil {
				t.Fatal(err)
			}
			pending := host.PendingPermissions()
			if len(pending) != 1 {
				t.Fatalf("pending requests: %+v", pending)
			}
			req := pending[0]
			object := req.Object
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
				t.Fatal("harness decision bypassed the Board's typed confirmation")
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
			changed.Object = "/harness verify codex other"
			if err := host.DecideProposalPermission(ctx, changed, allow, source); err == nil {
				t.Fatal("changed request applied")
			}
			transport.err = errors.New("receiver unavailable")
			if err := host.DecideProposalPermission(ctx, req, allow, source); !errors.Is(err, transport.err) {
				t.Fatalf("delivery error lost: %v", err)
			}
			if len(host.PendingPermissions()) != 1 || host.ProposalDecisionDelivered(req) {
				t.Fatal("failed delivery dropped the decision")
			}
			transport.err = nil
			for range 2 {
				if err := host.DecideProposalPermission(ctx, req, allow, source); (err != nil) != (mode == "failure") {
					t.Fatalf("application outcome: %v", err)
				}
			}
			outcome := "declined"
			if allow {
				outcome = "applied"
			}
			if mode == "failure" {
				outcome = "failed"
			}
			if len(transport.turns) != 1 || transport.turns[0].ID != "decision:"+req.ProposalID || !strings.Contains(transport.turns[0].Text, outcome+": "+object) {
				t.Fatalf("Marshal delivery: %+v", transport.turns)
			}
			if len(host.PendingPermissions()) != 0 || !host.ProposalDecisionDelivered(req) {
				t.Fatal("delivered decision remained pending")
			}
			profile, profileErr := r.store.GetHarnessProfile(ctx, "opencode")
			if mode == "allow" {
				if profileErr != nil || profile == nil || profile.ProbeEvidenceID == "" {
					t.Fatalf("verification missing: %+v %v", profile, profileErr)
				}
			} else if profileErr == nil && profile != nil && profile.ProbeEvidenceID != "" {
				t.Fatal("unapproved or failed verification minted evidence")
			}

			if err := host.DecideProposalPermission(ctx, req, !allow, source); !errors.Is(err, model.ErrConflict) {
				t.Fatalf("changed decision replay: %v", err)
			}
			out, err := proposalmcp.Call(t.Context(), cfg, "receipt", json.RawMessage(`{"submission_id":"harness"}`))
			if err != nil {
				t.Fatal(err)
			}
			var receipt MCPProposalReceipt
			if err := json.Unmarshal(out, &receipt); err != nil || receipt.State != map[string]string{"allow": "applied", "deny": "denied", "failure": "rejected"}[mode] {
				t.Fatalf("receipt: %s %v", out, err)
			}
			events, err := r.store.ListEvents(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			count, verified, failed, qualified := 0, 0, 0, 0
			for _, event := range events {
				switch event.Type {
				case "HARNESS_VERIFIED":
					verified++
				case "HARNESS_VERIFY_FAILED":
					failed++
				case "CHAT_TRANSPORT_QUALIFIED":
					qualified++
				}

				if event.Type == "PERMISSION_DECIDED" && event.Data["source_occurrence"] == req.ProposalID {
					count++
					if event.Data["allow"] != allow || event.Data["source"] != source {
						t.Fatalf("decision audit changed: %+v", event)
					}
				}
			}
			if mode == "allow" && (verified != 1 || qualified != 1 || failed != 0) {
				t.Fatalf("verification repeated or lost: verified=%d qualified=%d failed=%d", verified, qualified, failed)
			}
			if mode == "failure" && (verified != 0 || qualified != 0 || failed != 1) {
				t.Fatalf("failure repeated or lost: verified=%d qualified=%d failed=%d", verified, qualified, failed)
			}
			if mode == "deny" && (verified != 0 || qualified != 0 || failed != 0) {
				t.Fatal("denial executed a probe")
			}
			if count != 1 {
				t.Fatalf("decision applied %d times", count)
			}
			raw = json.RawMessage(`{"submission_id":"revoked","proposal":{"action":"harness-verify","provider":"opencode","model":"opencode/test"}}`)
			if _, err := proposalmcp.Call(t.Context(), cfg, "submit", raw); err != nil {
				t.Fatal(err)
			}
			revoked := host.PendingPermissions()[0]
			host.Brokers().ReleaseBrokerTransport(launch.ID)
			closeListener()
			if err := host.DecideProposalPermission(ctx, revoked, true, source); err == nil {
				t.Fatal("revoked launch applied a harness decision")
			}
			saved, err := r.store.MCPProposal(t.Context(), r.ProjectID(), revoked.ProposalID)
			if err != nil || saved.State != "admitted" || len(transport.turns) != 1 {
				t.Fatalf("revoked launch changed authority: %+v %v", saved, err)
			}
		})
	}
}

func TestHostHarnessProposalShutdownCancelsProbe(t *testing.T) {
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
	transport := &receivingBrokerTransport{testBrokerTransport: testBrokerTransport{session: launch.Session}}
	if err := host.Brokers().BindBrokerTransport(launch.ID, launch.Owner, launch.Provider, transport); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	marker := filepath.Join(bin, "started")
	stub := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then printf '1.18.16\n'; exit 0; fi
if [ "$1" = "run" ] && [ "$2" = "--help" ]; then printf 'opencode run --format json --model MODEL\n'; exit 0; fi
printf started > %q
exec sleep 30
`, marker)
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	raw := json.RawMessage(`{"submission_id":"harness","proposal":{"action":"harness-verify","provider":"opencode","model":"opencode/test"}}`)
	if _, err := host.SubmitProposal(t.Context(), launch, raw, nil); err != nil {
		t.Fatal(err)
	}
	pending := host.PendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("pending requests: %+v", pending)
	}
	done := make(chan error, 1)
	go func() {
		done <- host.DecideProposalPermission(local.Context(t.Context()), pending[0], true, "operator inbox")
	}()
	deadline := time.After(10 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("probe finished before shutdown: %v", err)
		case <-deadline:
			t.Fatal("probe did not start")
		case <-tick.C:
			continue
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := host.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown waited for probe timeout: %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled probe succeeded")
		}
	case <-ctx.Done():
		t.Fatal("decision outlived host shutdown")
	}
}
