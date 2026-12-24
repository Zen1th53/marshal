package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/store"
)

func (s *MarshalService) reviewRequirements(ctx context.Context, run marshal.Run, task marshal.Task) ([]string, error) {
	requirements := slices.Clone(task.OwnerReworkRequirements)
	if run.Pack != nil && run.State != marshal.Drafting {
		pack, err := s.refreshPlanPack("", run)
		if err != nil {
			return nil, err
		}
		requirements = append(requirements, planPackReviewRequirements(pack.Requirements)...)
	}
	if s.ProjectID != "" {
		records, err := s.Store.ListMemoryV2(ctx, store.MemoryQueryFilter{
			ProjectID: s.ProjectID, Scope: model.ScopeProject, OwnerConfirmed: true,
		})
		if err != nil {
			return nil, fmt.Errorf("load binding project memory for review: %w", err)
		}
		for _, record := range workerMandatoryMemoryRecords(records, s.clock()) {
			for _, text := range []string{record.DisplayTitle(), record.Body} {
				if text = strings.TrimSpace(text); text != "" && !containsBriefProtocol(text) {
					requirements = append(requirements, text)
				}
			}
		}
	}
	if run.PlanID == "" || run.PlanVersion == 0 {
		return requirements, nil
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if errors.Is(err, plan.ErrPlanNotFound) && !run.Process05Bound {
		return requirements, nil // Legacy runs may have no canonical plan.
	}
	if err != nil {
		return nil, err
	}
	if p.Goal.GoalID == "" {
		return requirements, nil
	}
	goal, err := s.Store.GetGoalContract(ctx, p.Goal.GoalID, p.Goal.Revision)
	if errors.Is(err, model.ErrGoalNotFound) && !run.Process05Bound {
		return requirements, nil
	}
	if err != nil {
		return nil, err
	}
	if !goal.Confirmation.Settled() || !p.Goal.Matches(goal) {
		return requirements, nil
	}
	requirements = append(requirements, goal.DesiredOutcome, goal.ExpectedArtifact)
	requirements = append(requirements, goal.SuccessCriteria...)
	requirements = append(requirements, goal.Scope...)
	requirements = append(requirements, goal.DoNotDo...)
	for _, constraint := range goal.Constraints {
		requirements = append(requirements, constraint.Text)
	}
	return slices.DeleteFunc(requirements, func(requirement string) bool {
		return strings.TrimSpace(requirement) == ""
	}), nil
}

var planPackRequirementItem = regexp.MustCompile(`^(?:[-+*]|[0-9]+[.)])[ \t]+`)

// Read the requirement text without the Markdown markers, preserving wrapped
// entries as a single quote.
func planPackReviewRequirements(markdown string) []string {
	var requirements, entry []string
	for _, line := range strings.Split(markdown+"\n", "\n") {
		line = strings.TrimSpace(line)
		item := planPackRequirementItem.FindStringIndex(line)
		heading := strings.HasPrefix(line, "#")
		if (line == "" || heading || item != nil) && len(entry) > 0 {
			requirements = append(requirements, strings.Join(entry, "\n"))
			entry = entry[:0]
		}
		if line == "" || heading {
			continue
		}
		if item != nil {
			line = line[item[1]:]
		}
		entry = append(entry, line)
	}
	return requirements
}

func reviewCheckFailed(task marshal.Task, handIn marshal.HandIn, command string, allowUnavailable bool) bool {
	start := len(handIn.RuntimeObserved) - len(handIn.CheckResults)
	for i, result := range handIn.CheckResults {
		if result.Passed || result.Command != command ||
			!slices.ContainsFunc(task.Checks, func(check marshal.Check) bool { return result.MatchesCheck(check, handIn) }) {
			continue
		}
		if handIn.CheckDidNotRun(i) && !marshal.NotRunCheckBlocks {
			continue
		}
		if !allowUnavailable && start >= 0 {
			record := handIn.RuntimeObserved[start+i]
			if record.Command == command && (record.Cut != "" || record.CheckCouldNotRun()) {
				continue
			}
		}
		return true
	}
	return false
}

func reviewBlockerAllowed(blocker marshal.ReviewBlocker, task marshal.Task, handIn marshal.HandIn, requirements []string, brokenCheck string) bool {
	if strings.TrimSpace(blocker.Reason) == "" || strings.TrimSpace(blocker.Subject) == "" {
		return false
	}
	if _, err := resolveReviewReferences(marshal.Review{EvidenceRefs: []string{blocker.EvidenceRef}}, handIn); err != nil {
		return false
	}
	switch blocker.Kind {
	case "criterion":
		return slices.Contains(task.Criteria, blocker.Subject)
	case "check":
		return reviewCheckFailed(task, handIn, blocker.Subject, blocker.Subject == brokenCheck)
	case "requirement":
		return slices.Contains(requirements, blocker.Subject)
	case "safety":
		return blocker.Subject == "data loss" || blocker.Subject == "normal-path crash" || blocker.Subject == "security"
	default:
		return false
	}
}

// A prerequisite cannot wait for a task that depends on it. Defer only
// a single, evidenced requirement or criterion naming a queued downstream
// task and a file explicitly assigned to it, outside this task's scope.
func downstreamFinding(run marshal.Run, review marshal.Review, task marshal.Task, h marshal.HandIn, source reviewSource) bool {
	if source.Conflict || review.Verdict != marshal.VerdictReturn || len(review.Blockers) != 1 ||
		len(review.ArchitectureMismatches) != 0 || review.BrokenCheck != "" ||
		!marshal.ValidScopePath(review.MissingPath) || marshal.InScope(task, review.MissingPath) {
		return false
	}
	b := review.Blockers[0]
	if (b.Kind != "requirement" && b.Kind != "criterion") || !reviewBlockerAllowed(b, task, h, source.Requirements, "") {
		return false
	}
	i := taskIndex(run, review.MissingTask)
	if i < 0 {
		return false
	}
	other := run.Tasks[i]
	return other.State == marshal.Queued && other.EffectiveType() == marshal.TaskChange && !other.OpenScope &&
		marshal.InScope(other, review.MissingPath) && taskNeeds(run, other, task.PlanTaskID, map[string]bool{})
}

func scopeRunReview(run marshal.Run, review *marshal.Review, task marshal.Task, h marshal.HandIn, source reviewSource) {
	if downstreamFinding(run, *review, task, h, source) {
		review.Notes = append(review.Notes, fmt.Sprintf("Pending in %s (%s): %s", review.MissingTask, review.MissingPath, review.Blockers[0].Reason))
		review.Blockers = nil
	}
	scopeReview(review, task, h, source.Requirements)
}

// scopeReview applies the same return rule to both review roles before any
// verdict can reach dependency routing, the completion gate or rework.
func scopeReview(review *marshal.Review, task marshal.Task, handIn marshal.HandIn, requirements []string) {
	var blockers []marshal.ReviewBlocker
	notes := append(slices.Clone(review.Notes), review.ArchitectureMismatches...)
	brokenCheck := ""
	for _, blocker := range review.Blockers {
		if !reviewBlockerAllowed(blocker, task, handIn, requirements, review.BrokenCheck) {
			notes = append(notes, blocker.Reason)
			continue
		}
		blockers = append(blockers, blocker)
		if blocker.Kind == "check" && blocker.Subject == review.BrokenCheck {
			brokenCheck = review.BrokenCheck
		}
	}
	if len(blockers) == 0 && review.Verdict != marshal.VerdictAccept {
		notes = append(notes, review.Reasons...)
		review.Reasons = nil
		applyCheckEvidenceRule(review, task, handIn)
	}
	if len(blockers) == 0 {
		review.MissingTask, review.MissingPath = "", ""
		for _, check := range task.Checks {
			if reviewCheckFailed(task, handIn, check.Command, false) {
				blockers = append(blockers, marshal.ReviewBlocker{
					Kind: "check", Subject: check.Command, Reason: "The runtime check failed on the hand-in.",
					EvidenceRef: "check:" + check.Command,
				})
			}
		}
	}
	if len(blockers) == 0 {
		review.Verdict = marshal.VerdictAccept
	} else {
		review.Verdict = marshal.VerdictReturn
		review.Reasons = nil
		for _, blocker := range blockers {
			reason := blocker.Reason
			if (blocker.Kind == "requirement" || blocker.Kind == "check") && !strings.Contains(reason, fmt.Sprintf("%q", blocker.Subject)) {
				reason = fmt.Sprintf("%s %q: %s", blocker.Kind, blocker.Subject, reason)
			}
			review.Reasons = append(review.Reasons, reason)
		}
	}
	review.BrokenCheck, review.Blockers, review.Notes = brokenCheck, blockers, notes
}

const acceptedReviewNotesKey = "accepted_review_notes"

func acceptedReviewNotes(review marshal.Review) []string {
	notes := slices.Clone(review.Notes)
	if review.Independent != nil {
		notes = append(notes, review.Independent.Notes...)
	}
	var visible []string
	for _, note := range notes {
		note = reviewNoteText(note)
		if note != "" && !slices.Contains(visible, note) {
			visible = append(visible, note)
		}
	}
	return visible
}

const sameReviewModelStart = "Both reviews ran on the same engine and model ("

// sameReviewModelNote tells the owner that the second review did not come from
// another engine or model. It is "" when they differ or one is not known.
func sameReviewModelNote(first, second marshal.Review) string {
	_, one, _ := strings.Cut(first.Reviewer, ":")
	_, two, _ := strings.Cut(second.Reviewer, ":")
	if one == "" || one != two || first.Model == "" || first.Model != second.Model {
		return ""
	}
	return sameReviewModelStart + ProviderDisplayName(one) + ", " + ModelDisplayName(first.Model) + "), each in a new session."
}

// storedSameReviewModelNote is that sentence on a review already recorded.
func storedSameReviewModelNote(review marshal.Review) string {
	if review.Independent == nil {
		return ""
	}
	for _, note := range review.Independent.Notes {
		if strings.HasPrefix(note, sameReviewModelStart) {
			return reviewNoteText(note)
		}
	}
	return ""
}

func reviewNoteText(note string) string {
	if before, rest, ok := strings.Cut(note, "HandIn.Model is empty"); ok {
		_, after, _ := strings.Cut(rest, ". ")
		note = before + "The worker did not report which model it used. The requested model alone cannot confirm that. " + after
	}
	return boundedRedacted(strings.Join(strings.Fields(note), " "), 1200)
}

// acceptedReviewNotesBesideDrift is acceptedReviewNotes without the
// reviewers' architecture mismatches, which scopeReview also keeps as notes.
// A Manual review's mismatches are recorded as Manual drift on the Web Board
// and never added to the chat reply.
func acceptedReviewNotesBesideDrift(review marshal.Review) []string {
	mismatches := slices.Clone(review.ArchitectureMismatches)
	if review.Independent != nil {
		mismatches = append(mismatches, review.Independent.ArchitectureMismatches...)
	}
	drift := map[string]bool{}
	for _, m := range mismatches {
		drift[reviewNoteText(m)] = true
	}
	var notes []string
	for _, note := range acceptedReviewNotes(review) {
		if !drift[note] {
			notes = append(notes, note)
		}
	}
	return notes
}

// AcceptedReviewNotes projects the decision's notes for the shared Board feed.
func AcceptedReviewNotes(event events.Event) []string {
	if event.Type != events.EventTypeMarshalTaskAccepted && event.Type != events.EventTypeMarshalTaskMerged && event.Type != events.EventTypeMarshalReviewAdvisedChanges {
		return nil
	}
	switch notes := event.Data[acceptedReviewNotesKey].(type) {
	case []string:
		lines := slices.Clone(notes)
		for i, n := range lines {
			lines[i] = reviewNoteText(n)
		}
		return lines
	case []any:
		var lines []string
		for _, note := range notes {
			if line, ok := note.(string); ok {
				lines = append(lines, reviewNoteText(line))
			}
		}
		return lines
	}
	return nil
}
