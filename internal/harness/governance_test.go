package harness_test

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/harness"
	"github.com/Zen1th53/marshal/internal/model"
)

var probeTime = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func governedProfile() model.HarnessProfile {
	return model.HarnessProfile{
		Harness:          "codex",
		InstalledVersion: "1.4.2",
		BinaryPath:       "/usr/bin/codex",
		SupportedModels:  []string{"gpt-5-codex"},
		DefaultModel:     "gpt-5-codex",
		FeatureSupport:   map[string]model.FeatureStatus{"sandbox": model.StatusNative},
		ProbeEvidenceID:  "ev-probe-1",
		ProbedAt:         probeTime.Add(-time.Hour),
		ExpiresAt:        probeTime.Add(time.Hour),
	}
}

func TestVerifiedGovernanceRequiresCurrentEvidencedProbe(t *testing.T) {
	assessment := harness.AssessGovernance(governedProfile(), "1.4.2", probeTime)
	if assessment.State != constitution.GovernanceVerified {
		t.Fatalf("a current evidenced probe produced %s: %v", assessment.State, assessment.Reasons)
	}
	if !assessment.Governed() {
		t.Fatal("a verified assessment did not report as governed")
	}
}

// Every honest alternative must be reachable, and none may report as governed.
func TestUnprovenGovernanceIsReportedHonestly(t *testing.T) {
	cases := map[string]struct {
		profile   model.HarnessProfile
		installed string
		want      constitution.GovernanceState
	}{
		"tool not installed": {governedProfile(), "", constitution.GovernanceUnavailable},
		"no profile": {
			model.HarnessProfile{}, "1.4.2", constitution.GovernanceUnverified,
		},
		"no probe evidence": func() struct {
			profile   model.HarnessProfile
			installed string
			want      constitution.GovernanceState
		} {
			p := governedProfile()
			p.ProbeEvidenceID = ""
			return struct {
				profile   model.HarnessProfile
				installed string
				want      constitution.GovernanceState
			}{p, "1.4.2", constitution.GovernanceUnverified}
		}(),
		"version drift": {governedProfile(), "1.5.0", constitution.GovernanceDegraded},
		"expired probe": func() struct {
			profile   model.HarnessProfile
			installed string
			want      constitution.GovernanceState
		} {
			p := governedProfile()
			p.ExpiresAt = probeTime.Add(-time.Minute)
			return struct {
				profile   model.HarnessProfile
				installed string
				want      constitution.GovernanceState
			}{p, "1.4.2", constitution.GovernanceDegraded}
		}(),
		"unresolved capability": func() struct {
			profile   model.HarnessProfile
			installed string
			want      constitution.GovernanceState
		} {
			p := governedProfile()
			p.FeatureSupport = map[string]model.FeatureStatus{"sandbox": model.StatusProbeRequired}
			return struct {
				profile   model.HarnessProfile
				installed string
				want      constitution.GovernanceState
			}{p, "1.4.2", constitution.GovernanceDegraded}
		}(),
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assessment := harness.AssessGovernance(tc.profile, tc.installed, probeTime)
			if assessment.State != tc.want {
				t.Fatalf("%s produced %s, want %s (%v)", name, assessment.State, tc.want, assessment.Reasons)
			}
			if assessment.Governed() {
				t.Fatalf("%s reported as governed", name)
			}
			if len(assessment.Reasons) == 0 {
				t.Fatalf("%s gave no reason for the unproven state", name)
			}
		})
	}
}

// The existing knob audit must keep refusing bypass-shaped configuration, and
// must not invent flags it has not seen.
func TestKnobAuditRefusesBypassAndDoesNotInventFlags(t *testing.T) {
	intelligence := harness.NewIntelligence()
	profile := governedProfile()
	for _, knob := range []string{"bypass-approvals", "dangerously-skip", "no-confirm"} {
		if status := intelligence.AuditKnob(profile, knob); status != model.StatusUnsupported {
			t.Fatalf("knob %q was reported as %s rather than unsupported", knob, status)
		}
	}
	if status := intelligence.AuditKnob(profile, "some-invented-flag"); status != model.StatusProbeRequired {
		t.Fatalf("an unknown flag was reported as %s rather than requiring a probe", status)
	}
}
