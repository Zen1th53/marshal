package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

type reviewSourceKey struct{}
type reviewCheckoutKey struct{}

type reviewSibling struct {
	ID    string
	Title string
	State marshal.TaskState
	Files []string
}

type reviewSource struct {
	service       *MarshalService
	Head          string
	Commit        string
	Conflict      bool
	Siblings      []reviewSibling
	Requirements  []string
	DesignRecords map[string]string
}

func (s *MarshalService) currentReviewHead(ctx context.Context, runID string, run marshal.Run) (string, error) {
	head, exists, err := s.observeIntegrationHead(ctx, runID, run)
	if err != nil {
		return "", err
	}
	if exists {
		return head, nil
	}
	if slices.ContainsFunc(run.Tasks, func(t marshal.Task) bool { return t.State == marshal.Merged }) {
		return "", errors.New("review: private integration head is missing after a task merged")
	}
	return run.BaseCommit, nil
}

func (s *MarshalService) prepareReviewSource(ctx context.Context, runID string, run marshal.Run, task marshal.Task, h marshal.HandIn) (reviewSource, error) {
	head, err := s.currentReviewHead(ctx, runID, run)
	if err != nil {
		return reviewSource{}, err
	}
	source := reviewSource{service: s, Head: head, Commit: h.ResultCommit}
	if task.Title == "Final check fix" && strings.HasPrefix(task.PlanTaskID, "final-fix-") {
		source.DesignRecords = archivedDesignRecords(s.Repository, runID, run.Pack)
	}
	for _, other := range run.Tasks {
		if other.PlanTaskID != task.PlanTaskID && other.State != marshal.Cancelled && other.EffectiveType() == marshal.TaskChange {
			source.Siblings = append(source.Siblings, reviewSibling{other.PlanTaskID, other.Title, other.State, other.Files})
		}
	}
	if head == "" || head == h.BaseCommit || gitIsAncestor(ctx, s.Repository, head, h.ResultCommit) {
		return source, nil
	}
	tree, err := gitMarshalStdout(ctx, s.Repository, "merge-tree", "--write-tree", head, h.ResultCommit)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			source.Commit, source.Conflict = head, true
			return source, nil
		}
		return reviewSource{}, fmt.Errorf("prepare hand-in on integration head: %w", err)
	}
	source.Commit, err = gitMarshal(ctx, s.Repository, "commit-tree", strings.TrimSpace(strings.SplitN(tree, "\n", 2)[0]),
		"-p", head, "-p", h.ResultCommit, "-m", "marshal: review "+task.PlanTaskID)
	return source, err
}

// reviewDependency accepts a typed sole-cause return from either reviewer.
// Git must corroborate a merged supplier, and an open supplier must own the
// named source path and be able to progress independently of this task.
func (s *MarshalService) reviewDependency(ctx context.Context, run marshal.Run, task marshal.Task, h marshal.HandIn, source reviewSource, primary, cross marshal.Review, crossRequired bool) (string, string) {
	var supplier, path string
	reviews := []marshal.Review{primary}
	if crossRequired {
		reviews = append(reviews, cross)
	}
	for _, review := range reviews {
		if len(review.ArchitectureMismatches) != 0 {
			return "", ""
		}
		if review.Verdict == marshal.VerdictAccept {
			continue
		}
		if review.Verdict != marshal.VerdictReturn || len(review.Reasons) != 1 || !marshal.ValidScopePath(review.MissingPath) ||
			(review.MissingTask != supplier || review.MissingPath != path) && supplier != "" {
			return "", ""
		}
		supplier, path = review.MissingTask, review.MissingPath
		if supplier == "" {
			return "", ""
		}
	}
	if supplier == "" || supplier == task.PlanTaskID || source.Conflict {
		return "", ""
	}
	i := taskIndex(run, supplier)
	if i < 0 {
		return "", ""
	}
	dep := run.Tasks[i]
	if dep.State == marshal.Cancelled || dep.EffectiveType() != marshal.TaskChange || !marshal.InScope(dep, path) {
		return "", ""
	}
	if dep.State == marshal.Merged {
		if dep.ResultCommit == "" || !gitIsAncestor(ctx, s.Repository, dep.ResultCommit, source.Head) ||
			gitIsAncestor(ctx, s.Repository, dep.ResultCommit, h.BaseCommit) {
			return "", ""
		}
		// A file may already exist on the attempt base. Check that the
		// supplier changed it and that the integrated content differs.
		if !s.reviewPathChanged(ctx, dep.BaseCommit, dep.ResultCommit, path) || !s.reviewPathChanged(ctx, h.BaseCommit, source.Head, path) {
			return "", ""
		}
	} else if taskNeeds(run, dep, task.PlanTaskID, map[string]bool{}) {
		return "", ""
	}
	return supplier, path
}

func (s *MarshalService) reviewPathChanged(ctx context.Context, base, head, path string) bool {
	if base == "" || head == "" {
		return false
	}
	names, err := gitMarshalStdout(ctx, s.Repository, "diff", "--name-only", "-z", base, head, "--", ":(literal)"+path)
	return err == nil && slices.Contains(strings.Split(names, "\x00"), path)
}

func taskNeeds(run marshal.Run, task marshal.Task, target string, seen map[string]bool) bool {
	if seen[task.PlanTaskID] {
		return false
	}
	seen[task.PlanTaskID] = true
	for _, id := range taskPrerequisites(task) {
		if id == target {
			return true
		}
		if i := taskIndex(run, id); i >= 0 && taskNeeds(run, run.Tasks[i], target, seen) {
			return true
		}
	}
	return false
}

func taskPrerequisites(t marshal.Task) []string {
	if t.WaitForTask == "" || slices.Contains(t.DependsOn, t.WaitForTask) {
		return t.DependsOn
	}
	return append(slices.Clone(t.DependsOn), t.WaitForTask)
}

func (s *MarshalService) returnForDependency(ctx context.Context, runID string, run marshal.Run, rev int64, t *marshal.Task, attempt int, review marshal.Review, supplier, path string, data map[string]any) (marshal.Verdict, error) {
	if err := pinPriorResult(ctx, s.Repository, runID, t.PlanTaskID, t.ResultCommit); err != nil {
		return "", err
	}
	if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
		return "", err
	}
	t.WaitForTask = supplier
	t.DependencyReturns++ // Preserve evidence and lane numbering without charging the worker's return limit.
	t.ReviewDisagreement = nil
	review.Verdict = marshal.VerdictReturn
	review.MissingTask, review.MissingPath = supplier, path
	label := fmt.Sprintf("Waits for %s to merge the change in %s before rebuilding", supplier, path)
	if run.Tasks[taskIndex(run, supplier)].State == marshal.Merged {
		label = fmt.Sprintf("Rebuild on the merged change from %s in %s", supplier, path)
	}
	setReviewReturn(data, t.PlanTaskID, attempt, review.Reviewer, []string{label}, false)
	data["counted"], data["waiting_for_task"] = false, supplier
	event, err := s.decisionEvent(runID, t.PlanTaskID, events.EventTypeMarshalTaskReturned, data)
	if err != nil {
		return "", err
	}
	if err := s.saveCommandResult(ctx, runID, run, rev, &event, nil, attempt, &review); err != nil {
		return "", err
	}
	return marshal.VerdictReturn, nil
}

// A serial Process 05 run keeps its original approved binding. Only a
// dependency return recorded for the previous hand-in can open its replacement
// attempt here, after launch admission proves the supplier is in the new base.
func (s *MarshalService) requeueSerialDependencyReturn(ctx context.Context, run marshal.Run, req driver.Request, engine *execution.Engine, executionID string) error {
	task := req.Task
	i := taskIndex(run, task.WaitForTask)
	if i < 0 || run.Tasks[i].State != marshal.Merged || !marshalDepsMerged(run, task) {
		return fmt.Errorf("%w: %s still waits for %s", ErrProcess05Admission, task.PlanTaskID, task.WaitForTask)
	}
	attempt := MarshalReviewAttempt(task) - 1
	review, err := s.Store.GetMarshalReview(ctx, req.RunID, task.PlanTaskID, attempt)
	if err != nil {
		return err
	}
	if review.Value.Verdict != marshal.VerdictReturn || review.Value.MissingTask != task.WaitForTask {
		return fmt.Errorf("%w: dependency return does not match task %s", ErrProcess05Admission, task.PlanTaskID)
	}
	handIn, err := s.Store.GetMarshalHandIn(ctx, req.RunID, task.PlanTaskID, attempt)
	if err != nil {
		return err
	}
	return engine.RequeueDependencyReturn(ctx, executionID, task.PlanTaskID, handIn.Value.ResultCommit, task.BaseCommit)
}

func (s *MarshalService) chargeHandInReview(ctx context.Context, runID, taskID string, run marshal.Run, reviewer string, charge marshal.Charge) error {
	ctx = context.WithValue(ctx, reviewChargeProviderKey{}, reviewer)
	if marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return s.recordMarshalCharge(ctx, runID, taskID, "review", charge)
	}
	return s.Charge(ctx, runID, taskID, "review", charge)
}

var errReviewHeadMoved = fmt.Errorf("%w: the integration head moved during review", model.ErrConflict)

// The planner's working directory is moved at import. Only include named
// design records alongside the checked requirements, never as authority
// for an approval or as a provider observation.
func archivedDesignRecords(root, runID string, pack *marshal.PlanPack) map[string]string {
	if pack == nil || !marshalIdentifier(runID) || pack.Digest == "" || pack.Digest != planPackDigest(*pack) {
		return nil
	}
	dir := MarshalRunPackPath(root, runID)
	if resolved, err := filepath.EvalSymlinks(dir); err != nil || resolved != dir {
		return nil
	}
	var records map[string]string
	for _, name := range []string{"review_findings.md", "resolution.md", "reviewed_design.md"} {
		if !strings.Contains(pack.Requirements, name) {
			continue
		}
		data, err := readArchitecturePrivateFile(dir, name, marshalPackFileLimit)
		if err != nil || len(data) == 0 {
			continue
		}
		if records == nil {
			records = make(map[string]string)
		}
		records[name] = string(data)
	}
	return records
}
