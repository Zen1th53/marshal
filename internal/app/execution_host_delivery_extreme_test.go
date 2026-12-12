//go:build !governed

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestExecutionHostRefusesAutoDeliveryAndClose(t *testing.T) {
	ctx := t.Context()
	r := openNetpolRuntime(t)
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	host, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	const runID = "RUN-host-auto-delivery"
	service := r.Marshal()
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	settings.AcceptanceMode = marshal.AcceptMarshal
	run := marshal.Run{PlanID: "PLAN-host-auto-delivery", PlanVersion: 1, State: marshal.Verifying,
		Settings: settings, ApprovalScopeDigest: "approved-plan"}
	revision, err := service.Store.SetMarshalRun(ctx, service.ProjectID, runID, run, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.BindMarshal(runID, service); err != nil {
		t.Fatal(err)
	}
	for _, op := range []control.Operation{control.MarshalAuthorizeDelivery{Digest: run.ApprovalScopeDigest}, control.MarshalClose{}} {
		command := control.Command{RequestID: op.Name(), IdempotencyKey: op.Name(), ProjectID: r.ProjectIdentity(),
			TargetID: runID, ExpectedRevision: revision, Operation: op}
		if _, err := host.Submit(ctx, command); !errors.Is(err, authz.ErrDenied) {
			t.Errorf("model submission of %s: %v, want authorization denial", op.Name(), err)
		}
		// The Auto guard must also hold when a local proposal router supplies owner context.
		if _, err := host.Submit(local.Context(ctx), command); !errors.Is(err, ErrOwnerDeliveryRequired) {
			t.Errorf("local submission of %s: %v, want owner-card refusal", op.Name(), err)
		}
		if _, err := host.Receipt(ctx, command.RequestID); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("refused %s was admitted: receipt lookup error = %v", op.Name(), err)
		}
	}
	record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, runID)
	if err != nil || record.Revision != revision || record.Value.State != marshal.Verifying {
		t.Fatalf("refused commands changed the run: %+v, %v", record, err)
	}
}
