package app

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

type conformanceOutcome struct {
	Policy    marshal.ConformancePolicy
	Findings  []string
	Omitted   bool
	Mandatory bool
	// RecordOnly is a Manual run: drift is recorded and flagged, never
	// returned. NoArchitecture is a project with no accepted architecture
	// yet, so there was nothing to check.
	RecordOnly     bool
	NoArchitecture bool
}

// EffectiveConformancePolicy returns the conformance policy in force for run
// and reports whether a mandatory architecture binding locks it to enforce.
func (s *MarshalService) EffectiveConformancePolicy(ctx context.Context, run marshal.Run) (marshal.ConformancePolicy, bool) {
	if s.hasMandatoryArchitectureObligation(ctx, run) {
		return marshal.ConformanceEnforce, true
	}
	return run.EffectiveReviewPolicy().Conformance, false
}

// architectureHandInForRun checks a hand-in against the accepted
// architecture under the run's edition, mode and policy.
func (s *MarshalService) architectureHandInForRun(ctx context.Context, run marshal.Run, t marshal.Task, h marshal.HandIn) (conformanceOutcome, error) {
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		return conformanceOutcome{Policy: run.EffectiveReviewPolicy().Conformance}, nil
	}
	return s.architectureHandInForRunEdition(ctx, run, t, h)
}

// architectureMergeGate checks a staged merge candidate against the
// accepted architecture over the whole run (its base to the candidate), so
// lanes that only together break the architecture are caught. refusal
// returns the task; err publishes nothing.
func (s *MarshalService) architectureMergeGate(ctx context.Context, run marshal.Run, t marshal.Task, in *marshal.MergeIntent) (refusal string, err error) {
	gate, refusal, err := s.architectureMergeGateEdition(ctx, run, t, in.Candidate)
	if err != nil || refusal != "" {
		return refusal, err
	}
	in.ArchitectureContract, in.ArchitectureReceipt = gate.Contract.Digest, gate.Receipt
	return "", nil
}

// architectureDeliveryGate checks the head about to be delivered the same
// way, before any verification turn and before the target branch moves.
func (s *MarshalService) architectureDeliveryGate(ctx context.Context, run marshal.Run, head string) error {
	_, err := s.architectureDeliveryGateEdition(ctx, run, head)
	return err
}

func deferArchitectureGate(run marshal.Run) bool {
	return isExtremeBuild && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto
}

type autoReviewPlanKey struct{}

type autoReviewPlan struct {
	id      string
	version int64
}

func architectureReviewContext(ctx context.Context, run marshal.Run) context.Context {
	if deferArchitectureGate(run) && run.Process05Bound {
		return context.WithValue(ctx, autoReviewPlanKey{}, autoReviewPlan{run.PlanID, run.PlanVersion})
	}
	return ctx
}

// reviewArchitecture is the architecture a review turn of run sees and
// whether a verdict on it is required. Manual mode stays as free as the
// provider's own CLI: its review turns carry no architecture obligation, so
// drift never returns a Manual task or reaches the chat as a return reason.
// The hand-in, merge and delivery checks still record Manual drift, and a
// mismatch a reviewer reports anyway is recorded as Manual drift too.
func (s *MarshalService) reviewArchitecture(ctx context.Context, run marshal.Run, t marshal.Task) (string, bool) {
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return "", false
	}
	architecture, required := s.taskArchitecture(ctx, t)
	if required && deferArchitectureGate(run) {
		architecture = advisoryTaskArchitecture(architecture)
	}
	return architecture, required && !deferArchitectureGate(run)
}

const advisoryArchitecturePrefix = "Architecture guidance for this Auto task. Delivery checks the integrated code.\n"

func advisoryTaskArchitecture(text string) string {
	return advisoryArchitecturePrefix + strings.NewReplacer(
		"Write only inside these parts; use other parts only through declared dependencies; if the architecture must change, stop and say so in the hand-in instead of working around it.",
		"Work within the approved task scope and report needed owners or dependencies with the hand-in.",
		"task maps to no part of the accepted contract; write no part's files.",
		"the accepted contract has no part for this task. Follow the approved task scope and report missing owners with the hand-in.",
	).Replace(text)
}

// The return reason of the architecture check at hand-in is one sentence
// with fixed parts, so the pause that follows repeated returns can name the
// same finding: architectureMismatch, the findings joined by "; ",
// architectureWhatNext, then what to do.
const (
	architectureMismatch = "architecture: the code does not match the accepted architecture: "
	architectureWhatNext = ". What to do: "
	// architectureMissingLinkAdvice is for a use the architecture has no
	// link for.
	architectureMissingLinkAdvice = "A use of another part is allowed only where the accepted architecture links the two parts. If the task can be done without the use named above, remove it. If the task needs it, rewriting the code cannot fix this, because the architecture itself lacks the link: stop, keep the code, and say in the hand-in which link is missing instead of handing the same use in again."
)

// architectureReturnFindings are the findings named by a return reason of
// the architecture check, and whether one of them is a use the architecture
// has no link for; ok is false for any other reason.
func architectureReturnFindings(reasons []string) (findings string, missingLink, ok bool) {
	for _, reason := range reasons {
		// Several refusals of one hand-in are joined line by line.
		for _, line := range strings.Split(reason, "\n") {
			rest, found := strings.CutPrefix(strings.TrimSpace(line), architectureMismatch)
			if !found {
				continue
			}
			findings, advice, _ := strings.Cut(rest, architectureWhatNext)
			return findings, strings.Contains(advice, architectureMissingLinkAdvice), true
		}
	}
	return "", false, false
}

// explainArchitectureReturnPause rewrites the rework-limit stop of task t
// when what returned it last was the architecture check. "Reached its
// rework limit" hides the cause: the worker did not fail a test or a
// review, the same use or file was refused every time, and no rewrite gets
// past a link the architecture does not have. The stop then says which use
// it is and that the architecture, not the code, has to change. Its code
// and action stay, so the keys and commands that continue the run are the
// same.
func explainArchitectureReturnPause(run *marshal.Run, t marshal.Task, reasons []string) {
	p := run.Pause
	if p == nil || p.TaskID != t.PlanTaskID || p.Code != marshal.CodeGovernedRework && p.Code != marshal.CodeReworkLimit {
		return
	}
	findings, missingLink, ok := architectureReturnFindings(reasons)
	if !ok {
		return
	}
	if r := []rune(findings); len(r) > architecturePauseFindingLimit {
		findings = strings.TrimSpace(string(r[:architecturePauseFindingLimit])) + "… (the task's return reason has the rest)"
	}
	returns := "again"
	if n := taskReturns(t); n > 1 {
		returns = strconv.Itoa(n) + " times"
	}
	p.Reason = "the architecture check returned task " + t.PlanTaskID + " " + returns + ", not a failed test or review: " + findings
	way := "Tell the Marshal what to change (y): the task is done without that change, or the Marshal revises the architecture and you accept the revision."
	if missingLink {
		p.Reason += ". Rewriting the code cannot fix this if the task needs that use: the architecture lacks the link"
		way = "Tell the Marshal what to change (y): either the task is done without that use, or the Marshal adds the missing link in a revised architecture and you accept the revision. Another attempt before that is returned the same way."
	}
	p.Resolutions = append([]string{way}, p.Resolutions...)
}

// architecturePauseFindingLimit bounds the findings a pause line repeats;
// the return reason on the task has them all.
const architecturePauseFindingLimit = 320

// checkArchitectureReview refuses incomplete reviews and converts mismatches to returns.
func checkArchitectureReview(r *marshal.Review, required bool) error {
	if !required {
		return nil
	}
	if len(r.ArchitectureMismatches) > 0 {
		for _, mismatch := range r.ArchitectureMismatches {
			if !strings.Contains(mismatch, ":") {
				return errors.New("architecture review incomplete: mismatches require file:part")
			}
		}
		r.ArchitectureVerdict = "mismatches"
		r.Verdict = marshal.VerdictReturn
		r.Reasons = append(r.Reasons, r.ArchitectureMismatches...)
		return nil
	}
	if r.ArchitectureVerdict != "conforms" {
		return errors.New("architecture review incomplete: state conforms or list ArchitectureMismatches with file:part")
	}
	return nil
}
