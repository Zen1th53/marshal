//go:build !governed && unix

package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

func settingProposalHost(t *testing.T, initial marshal.Settings) (*ExecutionHost, MCPLaunch, *LocalControl) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.Context(), filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := st.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{store: st}
	if err := st.InitProject(t.Context(), model.Project{ID: r.ProjectID(), Repository: dir, DefaultBranch: "main", PackVersion: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetMarshalSettingsAs(t.Context(), r.ProjectID(), initial, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	h := &ExecutionHost{ControlAdapter: NewControlAdapter(r), permissionDecisionSlot: make(chan struct{}, 1)}
	t.Cleanup(h.hub.Close)
	launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	transport := &receivingBrokerTransport{testBrokerTransport: testBrokerTransport{session: launch.Session}}
	if err := h.Brokers().BindBrokerTransport(launch.ID, launch.Owner, launch.Provider, transport); err != nil {
		t.Fatal(err)
	}
	principal, err := auth.LocalOwner(dir, r.ProjectIdentity())
	if err != nil {
		t.Fatal(err)
	}
	return h, launch, &LocalControl{runtime: r, principal: principal}
}

func TestSettingProposalRaiseRequiresOwner(t *testing.T) {
	initial := marshal.DefaultSettings()
	initial.WorkMode = marshal.WorkModeAuto
	initial.Budget.Tokens.Task = 100
	h, launch, local := settingProposalHost(t, initial)
	ctx := local.Context(t.Context())
	raw := json.RawMessage(`{"submission_id":"raise","proposal":{"action":"setting","key":"task-tokens","value":"0"}}`)
	for range 2 {
		out, err := h.SubmitProposal(ctx, launch, raw, nil)
		var receipt MCPProposalReceipt
		if err != nil || json.Unmarshal(out, &receipt) != nil || receipt.State != "admitted" {
			t.Fatalf("raise receipt: %s, %v", out, err)
		}
	}
	pending := h.PendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("expected one card, got %+v", pending)
	}
	req := pending[0]
	card := boardmodel.NewInboxItem(req)
	if !req.IsSettingRaise() || req.Reason != "The Marshal asks to raise task-tokens from 100 to 0 (unlimited)" || card.Gate != boardmodel.GateSingle {
		t.Fatalf("wrong card: %+v", card)
	}
	if err := h.DecideProposalPermission(ctx, req, true, "marshal"); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("automatic approval was accepted: %v", err)
	}
	before, err := h.runtime.store.GetMarshalSettings(ctx, h.runtime.ProjectID())
	if err != nil || before.Revision != 1 || before.Value != initial {
		t.Fatalf("automatic raise changed settings: %+v, %v", before, err)
	}
	if err := h.DecideProposalPermission(ctx, req, false, "operator inbox; action=d"); err != nil {
		t.Fatal(err)
	}
	after, err := h.runtime.store.GetMarshalSettings(ctx, h.runtime.ProjectID())
	if err != nil || after != before || len(h.PendingPermissions()) != 0 {
		t.Fatalf("keep changed settings or left a card: %+v, %v", after, err)
	}
	second := json.RawMessage(`{"submission_id":"second-raise","proposal":{"action":"setting","key":"task-tokens","value":"0"}}`)
	if _, err := h.SubmitProposal(ctx, launch, second, nil); err != nil {
		t.Fatal(err)
	}
	pending = h.PendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("expected one new card, got %+v", pending)
	}
	if err := h.DecideProposalPermission(ctx, pending[0], true, "operator inbox; action=a"); err != nil {
		t.Fatal(err)
	}
	after, err = h.runtime.store.GetMarshalSettings(ctx, h.runtime.ProjectID())
	if err != nil || after.Value.Budget.Tokens.Task != 0 || after.Revision != before.Revision+1 || len(h.PendingPermissions()) != 0 {
		t.Fatalf("explicit approval did not apply the raise once: %+v, %v", after, err)
	}
}

func TestSettingProposalTightensAutomatically(t *testing.T) {
	initial := marshal.DefaultSettings()
	initial.WorkMode = marshal.WorkModeManual
	h, launch, _ := settingProposalHost(t, initial)
	ctx := t.Context()
	sub, err := h.Subscribe(ctx, h.hub.Cursor())
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	raw := json.RawMessage(`{"submission_id":"tighten","proposal":{"action":"setting","key":"task-tokens","value":"100"}}`)
	for range 2 {
		out, err := h.SubmitProposal(ctx, launch, raw, nil)
		var receipt MCPProposalReceipt
		if err != nil || json.Unmarshal(out, &receipt) != nil || receipt.State != "applied" {
			t.Fatalf("tightening receipt: %s, %v", out, err)
		}
	}
	saved, err := h.runtime.store.GetMarshalSettings(ctx, h.runtime.ProjectID())
	if err != nil || saved.Value.Budget.Tokens.Task != 100 || saved.Revision != 2 || len(h.PendingPermissions()) != 0 {
		t.Fatalf("tightening did not apply once without a card: %+v, %v", saved, err)
	}
	select {
	case event := <-sub.Events():
		if event.TargetID != SettingProposalActivity || event.Revision != saved.Revision {
			t.Fatalf("wrong Activity event: %+v", event)
		}
	default:
		t.Fatal("missing Activity event")
	}
	select {
	case event := <-sub.Events():
		t.Fatalf("extra Activity event: %+v", event)
	default:
	}
}
