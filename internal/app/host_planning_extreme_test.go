//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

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
