//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestHostPlanningReadSurvivesServiceReplacementWithoutTUI(t *testing.T) {
	r, binding, record, _ := requiredContextFixture(t, true)
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	launch := MCPLaunch{ID: "planning-launch", Owner: binding.Principal, Provider: "codex", Session: "native-session"}
	var read *NativePlanningLeaseRead
	service := r.MCPService(nil)
	service.LocalControl = local
	service.ConfigurePlanning(launch, binding.Session, &read)
	raw, err := service.ProjectContract(t.Context(), launch, "project_contract_context", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !read.Complete() || !strings.Contains(string(raw), record.Body) {
		t.Fatal("full context not delivered")
	}
	encoded, err := json.Marshal(read)
	if err != nil || string(encoded) != "{}" {
		t.Fatalf("serialized planning authority: %s %v", encoded, err)
	}
	replacement := r.MCPService(nil)
	replacement.LocalControl = local
	replacement.ConfigurePlanning(launch, binding.Session, &read)
	if _, err := replacement.ProjectContract(t.Context(), launch, "project_contract_context_abort", json.RawMessage(`{"read_id":"unrelated-read"}`)); err != nil {
		t.Fatal(err)
	}
	if read == nil {
		t.Fatal("unrelated abort consumed the retained read")
	}
	effects := 0
	effect := func(context.Context) error { effects++; return nil }
	foreign := launch
	foreign.Session = "replacement-session"
	if err = replacement.WithPlanningDraftRead(t.Context(), foreign, &read, binding.GoalID, binding.GoalRevision, effect); err == nil || effects != 0 || read == nil {
		t.Fatal("foreign launch consumed or applied the read")
	}
	if err = replacement.WithPlanningDraftRead(t.Context(), launch, &read, binding.GoalID, binding.GoalRevision, effect); err != nil || effects != 1 || read != nil {
		t.Fatalf("retained read did not apply once: %v", err)
	}
	if err = replacement.WithPlanningDraftRead(t.Context(), launch, &read, binding.GoalID, binding.GoalRevision, effect); err == nil || effects != 1 {
		t.Fatal("consumed read replayed")
	}
}

func TestHostPlanningPaginationRequiresEveryPage(t *testing.T) {
	r, binding, _, _ := requiredContextFixture(t, true)
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service := r.MCPService(nil)
	service.LocalControl = local
	launch := MCPLaunch{ID: "planning-launch", Owner: binding.Principal, Provider: "codex", Session: "native-session"}
	var read *NativePlanningLeaseRead
	goal, err := r.store.GetActiveGoalContract(t.Context(), binding.Session)
	if err != nil {
		t.Fatal(err)
	}
	goal.OriginalRequest = strings.Repeat("context \"世\"\n", 4000)
	if err = r.store.SaveGoalContract(t.Context(), goal, goal.Revision); err != nil {
		t.Fatal(err)
	}
	binding.GoalRevision = goal.Revision + 1
	service.ConfigurePlanning(launch, binding.Session, &read)
	if _, err = service.ProjectContract(t.Context(), launch, "project_contract_context", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if read.Complete() {
		t.Fatal("large context did not require pagination")
	}
	if err = service.WithPlanningDraftRead(t.Context(), launch, &read, binding.GoalID, binding.GoalRevision, func(context.Context) error { t.Fatal("partial context admitted"); return nil }); err == nil {
		t.Fatal("partial read accepted")
	}
	for !read.Complete() {
		raw, err := service.ProjectContract(t.Context(), launch, "project_contract_context", json.RawMessage(fmt.Sprintf(`{"read_id":%q,"page":%d}`, read.ID(), read.next+1)))
		if err != nil || len(raw) > nativePlanningPageBytes {
			t.Fatalf("page overflow: %d %v", len(raw), err)
		}
	}
	service.ConfigurePlanning(launch, binding.Session, &read)
	service.PlanningAbort("unrelated-read")
	if read == nil {
		t.Fatal("unrelated abort consumed the read")
	}
	if _, err = service.PlanningContinue(read.ID(), 1); !errors.Is(err, model.ErrInvalid) || read != nil {
		t.Fatal("completed read accepted a repeated page")
	}
}

func TestHostPlanningRequirementsRetainIntakeAndReadCurrentGoal(t *testing.T) {
	r, binding, _, _ := requiredContextFixture(t, true)
	service := r.MCPService(nil)
	confirmed := []string{"Reviewed intake requirement"}
	service.ConfigurePlanningRequirements(binding.Session, confirmed)
	// The client may discard or reuse its intake storage after configuring the
	// host adapter. It cannot rewrite the snapshot used for contract validation.
	confirmed[0] = "Changed client projection"
	goal, err := r.store.GetActiveGoalContract(t.Context(), binding.Session)
	if err != nil {
		t.Fatal(err)
	}
	goal.SuccessCriteria = []string{"Updated canonical success criterion"}
	if err := r.store.SaveGoalContract(t.Context(), goal, goal.Revision); err != nil {
		t.Fatal(err)
	}
	requirements, err := service.ContractRequirements(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(requirements, "\n")
	if !strings.Contains(joined, "Updated canonical success criterion") || !strings.Contains(joined, "Reviewed intake requirement") || strings.Contains(joined, "Changed client projection") {
		t.Fatalf("requirements: %v", requirements)
	}
}

func TestHostPlanningLaunchInspectionWithoutTerminal(t *testing.T) {
	r, binding, record, _ := requiredContextFixture(t, true)
	service := r.MCPService(nil)
	if _, err := service.PlanningLaunchContext(t.Context(), binding.Principal, binding.Session, true); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("unbound inspection: %v", err)
	}
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service.LocalControl = local
	for _, tools := range []bool{true, false} {
		owner := binding.Principal
		if !tools {
			owner = ""
		}
		text, err := service.PlanningLaunchContext(t.Context(), owner, binding.Session, tools)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, binding.GoalID) || !strings.Contains(text, "mandatory memories apply") || strings.Contains(text, record.Body) {
			t.Fatalf("launch context did not preserve the bounded pointer: %s", text)
		}
		if tools != strings.Contains(text, "Read the complete current context with marshal_project_contract_context") {
			t.Fatalf("incorrect context reader instruction: %s", text)
		}
	}
	// Launch inspection cannot replace the explicit authenticated context read.
	launch := MCPLaunch{ID: "inspection", Owner: binding.Principal, Provider: "codex", Session: "native-session"}
	var read *NativePlanningLeaseRead
	if err := service.WithPlanningDraftRead(t.Context(), launch, &read, binding.GoalID, binding.GoalRevision, func(context.Context) error {
		t.Fatal("inspection admitted a draft")
		return nil
	}); err == nil {
		t.Fatal("launch inspection supplied a draft proof")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := service.PlanningLaunchContext(ctx, binding.Principal, binding.Session, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled inspection: %v", err)
	}
}

func TestHostPlanningAdaptersWithoutTerminal(t *testing.T) {
	r, binding, record, _ := requiredContextFixture(t, true)
	host, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	launch := MCPLaunch{ID: "planning", Owner: binding.Principal, Provider: "codex", Session: "native"}
	var read *NativePlanningLeaseRead
	refusals := map[string]bool{"proposal": true, "other": true}
	service := r.MCPService(host.QueuePermission)
	service.LocalControl = local
	host.ConfigurePlanningService(service, launch, binding.Session, nil, &read, refusals)
	raw, err := service.ProjectContract(t.Context(), launch, "project_contract_context", json.RawMessage(`{}`))
	if err != nil || !read.Complete() || !strings.Contains(string(raw), record.Body) {
		t.Fatalf("planning context: %s %v", raw, err)
	}
	// No client is subscribed when the contract changes.
	service.ClearRecoveryRefusal("proposal")
	service.RefreshGates()
	if refusals["proposal"] || !refusals["other"] {
		t.Fatalf("recovery journal: %v", refusals)
	}
	// Reattachment requests a fresh snapshot even though it missed the notification.
	sub, err := host.Subscribe(t.Context(), control.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	select {
	case event := <-sub.Events():
		if event.Kind != control.ResyncRequired {
			t.Fatalf("reattach event: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("reattachment did not request resync")
	}
	service.RefreshGates()
	select {
	case event := <-sub.Events():
		if event.TargetID != "gates" {
			t.Fatalf("gate notification: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("missing gate notification")
	}
}
