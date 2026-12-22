package marshal

import (
	"fmt"
	"strings"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/sessionmcp"
)

// ProviderReadiness contains observed facts, not assumptions from installation.
// A provider whose sign-in is not known yet is not a failure: MARSHAL checks
// it by itself the first time a plan routes work to it, so an installed one
// the owner has not switched off counts as runnable.
type ProviderReadiness struct {
	Disabled    bool
	Installed   bool
	SignedIn    bool
	AuthUnknown bool
	Unavailable string
}

func (p ProviderReadiness) Runnable() bool {
	if !p.Installed || p.Unavailable != "" {
		return false
	}
	if p.AuthUnknown {
		return !p.Disabled
	}
	return p.SignedIn
}

// FinalCheckerGaps is the shared readiness and runtime eligibility predicate.
func FinalCheckerGaps(provider string, installed, disabled bool, unavailable string, policy ReviewPolicy) []string {
	var reasons []string
	policy = policy.Effective()
	if disabled || (policy.FinalProvider != "any" && policy.FinalProvider != provider) {
		reasons = append(reasons, "excluded by final-check policy; enable the provider or change final-provider")
	}
	if !installed {
		reasons = append(reasons, "not installed; install the provider")
	}
	if !sessionmcp.MarshalProvider(provider) {
		reasons = append(reasons, "Marshal MCP unavailable; choose a provider with Marshal MCP support")
	}
	if unavailable != "" {
		reasons = append(reasons, unavailable)
	}
	if gap := VerifierAttributionGap(provider); gap != "" {
		reasons = append(reasons, gap)
	}
	return reasons
}

// Readiness is the shared execution verdict. Blocker always names the first
// prerequisite to fix, with the planner taking priority over workers and closure.
type Readiness struct {
	PlannerRunnable    bool
	Workers            []string
	FinalCheckEligible bool
	ChecksOnly         bool
	ReviewPolicy       ReviewPolicy
	Blocker            string
	Guarantee          string
	NeedsConfirmation  bool
	// SetupPending marks a blocker that is a setup step not taken yet (no
	// planner chosen) rather than an observed failure.
	SetupPending bool
	// ProgramMissing marks the blocker that no installed program can be the
	// Marshal. It names nothing that the list of missing programs does not.
	ProgramMissing bool
}

// NoProviderBlocker is the blocker while no coding CLI is installed.
const NoProviderBlocker = "No coding CLI is installed: install claude, codex or agy (OpenCode is worker only), then press r."
const OpenCodeOnlyBlocker = "OpenCode is worker only. Install claude, codex or agy for the Marshal, then press r."

func SignInCommand(provider string) string {
	switch provider {
	case "codex":
		return "codex login"
	case "opencode":
		return "opencode auth login"
	default:
		return provider
	}
}

// ComputeReadiness resolves the effective policy supplied by the caller. For
// an existing run this must be its pinned EffectiveReviewPolicy, not settings.
func ComputeReadiness(planner string, providers map[string]ProviderReadiness, policy ReviewPolicy) Readiness {
	r := Readiness{ReviewPolicy: policy.Effective()}
	if !providerspec.CanBeMarshal(planner) {
		planner = ""
	}
	p := providers[planner]
	// The worker switch does not apply to the planner.
	p.Disabled = false
	r.PlannerRunnable = planner != "" && p.Runnable()
	r.SetupPending = planner == ""
	noneInstalled := len(providers) > 0
	hasPlanner := false
	for id, f := range providers {
		if f.Installed {
			noneInstalled = false
			hasPlanner = hasPlanner || providerspec.CanBeMarshal(id)
		}
	}
	switch {
	case noneInstalled:
		// Nothing to choose or sign in to yet: a setup step not taken, with
		// one thing to do, whichever planner was saved or assumed.
		r.SetupPending, r.ProgramMissing = true, true
		r.Blocker = NoProviderBlocker
	case !hasPlanner && providers["opencode"].Installed:
		r.SetupPending, r.ProgramMissing = true, true
		r.Blocker = OpenCodeOnlyBlocker
	case planner == "":
		r.Blocker = "Choose your planner: run `/provider use <name>`."
	case !p.Installed:
		r.Blocker = fmt.Sprintf("Your planner %s can't run: install `%s` on PATH.", planner, planner)
	case !p.SignedIn && !p.AuthUnknown:
		// (An unknown sign-in is no blocker: the planner is checked the first
		// time a plan uses it.)
		r.Blocker = fmt.Sprintf("Your planner %s can't run: run `%s` and sign in.", planner, SignInCommand(planner))
	case p.Unavailable != "":
		r.Blocker = fmt.Sprintf("Your planner %s can't run: %s. Choose another planner with `/provider use <name>`.", planner, p.Unavailable)
	}
	for _, name := range providerspec.WorkerIDs() {
		if providers[name].Runnable() {
			r.Workers = append(r.Workers, name)
		}
	}
	// final-model is not a setting: ReviewPolicy.Effective ignores any stored
	// finalModel and reads it as required, so it never makes delivery
	// checks-only.
	var exclusions []string
	for _, name := range r.Workers {
		p := providers[name]
		gaps := FinalCheckerGaps(name, p.Installed, p.Disabled, p.Unavailable, r.ReviewPolicy)
		if len(gaps) != 0 {
			exclusions = append(exclusions, name+": "+strings.Join(gaps, ", "))
		}
		if len(gaps) == 0 {
			r.FinalCheckEligible = true
		}
	}
	if r.Blocker == "" && len(r.Workers) == 0 {
		r.Blocker = "No worker can run: run `claude` and sign in."
	}
	if r.Blocker == "" && !r.FinalCheckEligible {
		r.Blocker = "Final check needs a qualified provider allowed by final-provider: sign in to one."
		if len(exclusions) > 0 {
			r.Blocker += " " + strings.Join(exclusions, "; ")
		}
	}
	r.Guarantee = "Independent hand-in review is required."
	if r.ReviewPolicy.CrossReview == CrossReviewOff {
		r.Guarantee = "Review is Off: hand-ins will not get independent review."
	}
	if r.ReviewPolicy.Design == DesignReviewOff {
		r.Guarantee += " Design review is Off."
	}
	switch {
	case r.ChecksOnly:
		r.Guarantee += " Checks-only delivery: executable checks run; no independent final model check or verified-delivery receipt."
	case !r.FinalCheckEligible:
		r.Guarantee += " Final check is unavailable; closure will wait for a qualified provider. Sign in to one before dispatch."
	default:
		r.Guarantee += " A qualified provider independently checks the integrated result in a fresh session; native model identity and commit binding are required."
	}
	r.NeedsConfirmation = !r.FinalCheckEligible || r.ChecksOnly || r.ReviewPolicy.CrossReview == CrossReviewOff || r.ReviewPolicy.Design == DesignReviewOff
	return r
}
