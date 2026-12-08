package budget

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

func TestLegacyTokenAndCostLimitsDoNotBlockDispatch(t *testing.T) {
	tokens, cost := int64(1), 0.1
	limits := model.BudgetLimit{MaxTotalTokens: &tokens, MaxCostUSD: &cost}
	if err := CheckDispatch(limits, model.ConsumedBudget{}, CallRequest{Key: "x", Process: ProcessBuild}); err != nil {
		t.Fatal(err)
	}
	if exhausted, _, _ := NewTracker().CheckExhaustion(limits); exhausted {
		t.Fatal("legacy limits reported exhaustion without usage")
	}
}

func TestVerificationReserveProtectsProcess06Calls(t *testing.T) {
	limits := model.BudgetLimit{MaxModelCalls: 3, VerificationReserveCalls: 1}
	used := model.ConsumedBudget{ModelCalls: 2}
	if err := CheckDispatch(limits, used, CallRequest{Key: "build", Process: ProcessBuild}); err == nil {
		t.Fatal("build consumed reserve")
	}
	if err := CheckDispatch(limits, used, CallRequest{Key: "verify", Process: ProcessVerification}); err != nil {
		t.Fatal(err)
	}
	used.ModelCalls = 3
	used.VerificationCalls = 1
	if err := CheckDispatch(limits, used, CallRequest{Key: "verify2", Process: ProcessVerification}); err == nil {
		t.Fatal("verification exceeded ceiling")
	}
}
