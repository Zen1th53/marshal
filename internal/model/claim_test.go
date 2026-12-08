package model_test

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

func TestClaimCriticality(t *testing.T) {
	crits := []struct {
		crit       model.ClaimCriticality
		isCritical bool
	}{
		{model.CriticalityBlocker, true},
		{model.CriticalityFeature, true},
		{model.CriticalityStandard, false},
		{model.CriticalityInformational, false},
	}

	for _, c := range crits {
		if !c.crit.IsValid() {
			t.Errorf("criticality %q should be valid", c.crit)
		}
		if c.crit.IsCritical() != c.isCritical {
			t.Errorf("criticality %q IsCritical = %v, want %v", c.crit, c.crit.IsCritical(), c.isCritical)
		}
	}
}

func TestClaimValidate(t *testing.T) {
	valid := model.Claim{
		ID:             "CLAIM-001",
		GoalID:         "GOAL-100",
		GoalRevision:   1,
		Subject:        "auth.token.verification",
		NormalizedText: "Token signature verified using Ed25519",
		Scope:          "auth",
		Criticality:    model.CriticalityBlocker,
		State:          model.ClaimStateUnsupported,
		Author: model.AuthorProvenance{
			AgentID: "codex-1",
			Harness: "codex-cli",
		},
		CreatedAt: time.Now().UTC(),
	}

	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid claim, got: %v", err)
	}

	invalid := valid
	invalid.ID = ""
	if err := invalid.Validate(); err == nil {
		t.Errorf("expected error on empty ID")
	}

	invalid = valid
	invalid.Criticality = "UNKNOWN"
	if err := invalid.Validate(); err == nil {
		t.Errorf("expected error on invalid criticality")
	}

	invalid = valid
	invalid.State = "PROVEN"
	if err := invalid.Validate(); err == nil {
		t.Errorf("expected error on banned state PROVEN")
	}
}
