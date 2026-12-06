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
}

// EffectiveConformancePolicy returns the conformance policy in force for run
// and reports whether a mandatory architecture binding locks it to enforce.
func (s *MarshalService) EffectiveConformancePolicy(ctx context.Context, run marshal.Run) (marshal.ConformancePolicy, bool) {
	if s.hasMandatoryArchitectureObligation(ctx, run) {
		return marshal.ConformanceEnforce, true
	}
	return run.EffectiveReviewPolicy().Conformance, false
}

// architectureHandIn returns a hand-in whose code disagrees with the
// accepted architecture (see architectureHandInEdition).
func (s *MarshalService) architectureHandIn(ctx context.Context, t marshal.Task, h marshal.HandIn) error {
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		return nil
	}
	return s.architectureHandInEdition(ctx, t, h)
}

func (s *MarshalService) architectureHandInForRun(ctx context.Context, run marshal.Run, t marshal.Task, h marshal.HandIn) (conformanceOutcome, error) {
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		return conformanceOutcome{Policy: run.EffectiveReviewPolicy().Conformance}, nil
	}
	return s.architectureHandInForRunEdition(ctx, run, t, h)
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
