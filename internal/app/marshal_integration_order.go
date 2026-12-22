package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// mergeBlocked reports why accepted task i may not merge yet, or "". Runs
// that merge in plan order wait for every earlier task. Other runs merge a
// task once its dependencies are merged and no earlier unmerged task shares
// its file scope.
func mergeBlocked(run marshal.Run, i int) string {
	t := run.Tasks[i]
	if !marshalDepsMerged(run, t) {
		return "merge order violation: task " + t.PlanTaskID + " waits for its dependencies"
	}
	if mergeInPlanOrder(run) {
		for _, j := range integrationTaskOrder(run) {
			if j == i {
				return ""
			}
			if run.Tasks[j].State != marshal.Merged && !marshal.TaskDropped(run, run.Tasks[j]) {
				return "merge order violation"
			}
		}
		return ""
	}
	for j := 0; j < i; j++ {
		other := run.Tasks[j]
		if other.State == marshal.Merged || other.State == marshal.Cancelled {
			continue
		}
		if standaloneManualRun(run) {
			// The owner orders the merges: no other task holds one back,
			// whether it is a hand-in, returned, queued or being built by a
			// worker now. Tasks with overlapping files build together, and
			// the one merged later is revalidated against what merged first
			// (mergeBaseStale), so nothing is lost by merging in any order.
			continue
		}
		if taskScopeConflict(t.Files, other.Files) != "" && !taskNeeds(run, other, t.PlanTaskID, map[string]bool{}) {
			return "merge order violation: task " + t.PlanTaskID + " waits for overlapping task " + other.PlanTaskID
		}
	}
	return ""
}

// integrationTaskOrder preserves plan order except for prerequisites of an
// earlier task, which must be allowed to merge before that task can rebuild.
func integrationTaskOrder(run marshal.Run) []int {
	var order []int
	seen := make([]bool, len(run.Tasks))
	var visit func(int)
	visit = func(i int) {
		if seen[i] {
			return
		}
		seen[i] = true
		task := run.Tasks[i]
		if task.State != marshal.Merged && task.State != marshal.Cancelled {
			for _, id := range taskPrerequisites(task) {
				if j := taskIndex(run, id); j >= 0 {
					visit(j)
				}
			}
		}
		order = append(order, i)
	}
	for i := range run.Tasks {
		visit(i)
	}
	return order
}

func earlierUnmergedTasks(run marshal.Run, taskIdx int) []string {
	var earlier []string
	for _, j := range integrationTaskOrder(run) {
		if j == taskIdx {
			break
		}
		if t := run.Tasks[j]; t.State != marshal.Merged && !marshal.TaskDropped(run, t) {
			earlier = append(earlier, t.PlanTaskID)
		}
	}
	return earlier
}

// mergeReady merges, by plan index, every accepted task whose dependencies
// are merged, so independent work never waits behind a slower task.
func (s *MarshalService) mergeReady(ctx context.Context, runID string, run marshal.Run) (bool, error) {
	progressed := false
	for {
		picked := ""
		for i, t := range run.Tasks {
			if t.State == marshal.Accepted && mergeBlocked(run, i) == "" {
				picked = t.PlanTaskID
				break
			}
		}
		if picked == "" {
			return progressed, nil
		}
		if err := s.Merge(ctx, runID, picked); err != nil {
			return progressed, err
		}
		progressed = true
		next, _, err := s.load(ctx, runID)
		if err != nil {
			return progressed, err
		}
		if next.State == marshal.AwaitingUser || next.Operation != nil {
			return progressed, nil
		}
		run = next
	}
}

// returnUnmergeable returns task i for rework at the integration head
// without touching the integration source.
func (s *MarshalService) returnUnmergeable(ctx context.Context, runID string, run marshal.Run, rev int64, i int, head, reason string, data map[string]any) error {
	run.Tasks[i].BaseCommit = head
	run.State = marshal.Reviewing
	attempt := 1 + run.Tasks[i].EvidenceAttemptBase + taskReturns(run.Tasks[i])
	var review marshal.Review
	stored, err := s.Store.GetMarshalReview(ctx, runID, run.Tasks[i].PlanTaskID, attempt)
	switch {
	case err == nil:
		review = stored.Value
	case errors.Is(err, model.ErrNotFound):
		// A hand-in the owner's merge order accepted has no review (default
		// edition Manual): the refusal itself is the return's record.
		review = marshal.Review{Verdict: marshal.VerdictReturn}
	default:
		return err
	}
	review.Reasons = append(review.Reasons, reason)
	if data == nil {
		data = map[string]any{}
	}
	data["base_commit"] = head
	// The refusal on its own, apart from any reasons of the review the
	// task passed before: the owner's merge reply quotes only this.
	data["merge_refused"] = reason
	data["result_commit"] = run.Tasks[i].ResultCommit
	_, err = s.finishMarshalReturn(ctx, runID, run, rev, i, review, data)
	return err
}

const (
	mergeRefusalNoticeKey = "merge_refusal_notice"
	mergeRefusalRouteKey  = "merge_refusal_route"
)

func mergeRefusalNotice(taskID, reason, next string) string {
	return "The merge of " + taskID + " was refused: " + RedactApprovalText(manualOneLine(plainMergeRefusal(reason))) + "; " + next
}

// MergeRefusalNotice reads the owner-facing notice from a return decision.
// Older decisions recorded the reason without recording the recovery route.
func MergeRefusalNotice(e events.Event) string {
	if line, _ := e.Data[mergeRefusalNoticeKey].(string); line != "" {
		return line
	}
	if reason, _ := e.Data["merge_refused"].(string); reason != "" {
		return mergeRefusalNotice(e.TaskID, reason, "rebuild on the current base")
	}
	return ""
}

func mergeRebuildRoute(run marshal.Run, t marshal.Task) string {
	if run.State == marshal.AwaitingUser {
		if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && t.State != marshal.Escalated {
			return "resolve the pause before rebuilding with /marshal build " + t.PlanTaskID
		}
		return "rebuilding waits for the owner to resolve the pause"
	}
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return "rebuild on the current base with /marshal build " + t.PlanTaskID
	}
	return "it is rebuilt on the current base"
}

func mergeStagingRef(runID, taskID string) string {
	return "refs/" + statepath.RefName + "/staging/" + runID + "/" + taskID
}

// stageMergeCandidate builds the merge commit of task i onto before on a
// private ref, without touching the integration checkout, and binds it to
// the inputs it came from. A refusal names why the task returns instead.
func (s *MarshalService) stageMergeCandidate(ctx context.Context, runID string, run marshal.Run, rev int64, i int, before, dir string) (*marshal.MergeIntent, string, error) {
	t := run.Tasks[i]
	checked, _ := ctx.Value(ownerCheckedMergeKey{}).(ManualCheckedMerge)
	base := firstNonEmpty(checked.base, firstNonEmpty(t.BaseCommit, run.BaseCommit))
	revalidate := before != base && !mergeInPlanOrder(run)
	if revalidate {
		if reason, err := s.mergeBaseStale(ctx, run, i, base, before); err != nil || reason != "" {
			return nil, reason, err
		}
	}
	// A result already in the integration history merges as the head itself.
	candidate := before
	threeWay := false
	if _, ancErr := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", t.ResultCommit, before); ancErr != nil {
		out, err := gitMarshal(ctx, s.Repository, "merge-tree", "--write-tree", before, t.ResultCommit)
		if err != nil {
			if files, _ := s.mergeConflicts(ctx, before, t.ResultCommit); len(files) > 0 {
				return nil, "merge refused: Git could not merge the task onto the integration head; conflicting files: " + strings.Join(files, ", "), nil
			}
			return nil, "merge refused: " + err.Error(), nil
		}
		// A task built on an older head is merged three-way onto the newer one.
		threeWay = before != base
		tree := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
		if candidate, err = gitMarshal(ctx, s.Repository, "commit-tree", tree, "-p", before, "-p", t.ResultCommit, "-m", "marshal: merge "+t.PlanTaskID); err != nil {
			return nil, "", err
		}
	}
	tree, err := gitMarshal(ctx, s.Repository, "rev-parse", candidate+"^{tree}")
	if err != nil {
		return nil, "", err
	}
	staging := mergeStagingRef(runID, t.PlanTaskID)
	if _, err = gitMarshal(ctx, s.Repository, "update-ref", staging, candidate); err != nil {
		return nil, "", err
	}
	common, err := gitCommonDir(ctx, s.Repository)
	if err != nil {
		return nil, "", err
	}
	attempt := MarshalReviewAttempt(t)
	if checked.Attempt != 0 {
		attempt = checked.Attempt
	}
	deps := map[string]string{}
	for _, dep := range t.DependsOn {
		if j := taskIndex(run, dep); j >= 0 {
			deps[dep] = run.Tasks[j].ResultCommit
		}
	}
	evidence := ""
	if stored, reviewErr := s.Store.GetMarshalReview(ctx, runID, t.PlanTaskID, attempt); reviewErr == nil {
		evidence = checksOnlyDigest(stored.Value)
	}
	in := &marshal.MergeIntent{
		Run: runID, Task: t.PlanTaskID, Attempt: attempt, PlanDigest: run.ApprovalScopeDigest, FenceRevision: rev,
		ExpectedHead: before, AttemptBase: base, Result: t.ResultCommit, DependencyHeads: deps,
		ApprovedChecksDigest: checksOnlyDigest(t.Checks), AcceptedEvidenceDigest: evidence,
		Candidate: candidate, CandidateTree: tree, StagingRef: staging, Worktree: dir, CommonDir: common,
		OwnerChecked: checked.Attempt != 0,
	}
	// Every staged candidate, not only a restaged one, is checked against
	// the accepted architecture over the whole run, so two lanes that only
	// together form a forbidden use are caught before either publishes.
	if reason, err := s.architectureMergeGate(ctx, run, t, in); err != nil || reason != "" {
		return nil, reason, err
	}
	if revalidate || standaloneManualRun(run) || in.OwnerChecked {
		if reason, err := s.checkMergeCandidate(ctx, runID, t, in); err != nil || reason != "" {
			return nil, reason, err
		}
		in.ChecksRun = len(t.Checks) > 0
	}
	if threeWay {
		// Only a merged result that passes both edition builds is merged; a
		// build that could not run is a refusal of its own, never a pass.
		built, reason, err := s.checkMergeBuild(ctx, in)
		if err != nil || reason != "" {
			return nil, reason, err
		}
		in.ThreeWay, in.ThreeWayBuilt = true, built
	}
	if revalidate {
		if reason, err := s.revalidateMergeCandidate(ctx, runID, run, i, in); err != nil || reason != "" {
			return nil, reason, err
		}
		in.Revalidated = true
	}
	return in, "", nil
}

// mergeBaseStale proves that the integration head advanced past the
// attempt's base without work that conflicts with the task: the base is in
// the integration history, every dependency is the one the attempt was built
// on, and every path both sides changed merges cleanly in Git (a file both
// changed is refused only on a real conflict, naming the files).
func (s *MarshalService) mergeBaseStale(ctx context.Context, run marshal.Run, i int, base, before string) (string, error) {
	t := run.Tasks[i]
	stale := ErrStaleBase.Error() + ": "
	if _, err := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", base, before); err != nil {
		return stale + "the attempt's base " + base + " is not in the integration history", nil
	}
	for _, dep := range t.DependsOn {
		j := taskIndex(run, dep)
		if j >= 0 && marshal.TaskDropped(run, run.Tasks[j]) {
			continue
		}
		if j < 0 || run.Tasks[j].State != marshal.Merged || run.Tasks[j].ResultCommit == "" {
			return stale + "dependency " + dep + " is not merged", nil
		}
		if _, err := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", run.Tasks[j].ResultCommit, base); err != nil {
			return stale + "dependency " + dep + " changed since the attempt started", nil
		}
	}
	ours, err := gitMarshalStdout(ctx, s.Repository, "diff", "--no-ext-diff", "--no-textconv", "--name-only", "--no-renames", "-z", base, t.ResultCommit)
	if err != nil {
		return "", err
	}
	theirs, err := gitMarshalStdout(ctx, s.Repository, "diff", "--no-ext-diff", "--no-textconv", "--name-only", "--no-renames", "-z", base, before)
	if err != nil {
		return "", err
	}
	changed := map[string]bool{}
	for _, name := range strings.Split(theirs, "\x00") {
		if name != "" {
			changed[name] = true
		}
	}
	var conflicted []string
	mergeChecked := false
	for _, name := range strings.Split(ours, "\x00") {
		if changed[name] {
			// A file both sides changed is no refusal while Git merges the
			// two changes without a conflict: a real conflict is the only
			// refusal. The merged result then gets the task's check and both
			// edition builds (stageMergeCandidate).
			if !mergeChecked {
				mergeChecked = true
				var clean bool
				if conflicted, clean = s.mergeConflicts(ctx, before, t.ResultCommit); clean {
					return "", nil
				}
			}
			if len(conflicted) > 0 && !slices.Contains(conflicted, name) {
				// Name a file that really conflicts.
				continue
			}
			// Every file Git could not merge is named.
			shown := []string{name}
			if len(conflicted) > 0 {
				shown = conflicted
			}
			// Name the merged sibling, so the rework brief says what to
			// rebuild on.
			var merged []string
			for j, other := range run.Tasks {
				if j == i || other.State != marshal.Merged {
					continue
				}
				for _, file := range shown {
					if slices.Contains(other.Files, file) {
						merged = append(merged, other.PlanTaskID)
						break
					}
				}
			}
			if len(merged) > 0 {
				return stale + "the integration head also changed " + strings.Join(shown, ", ") + ": " + strings.Join(merged, ", ") + " was merged meanwhile; rebuild this change on top of it", nil
			}
			return stale + "the integration head also changed " + strings.Join(shown, ", "), nil
		}
	}
	if len(conflicted) > 0 {
		// The conflict is in a file the two name lists do not pair up.
		return stale + "the integration head also changed " + strings.Join(conflicted, ", "), nil
	}
	return "", nil
}

// mergeConflicts merges result onto head in memory, changing nothing, and
// lists the files Git could not merge. clean is true only when Git merged
// them all; a merge Git could not attempt is not clean and lists no file.
func (s *MarshalService) mergeConflicts(ctx context.Context, head, result string) (files []string, clean bool) {
	cmd, err := hostgit.Command(ctx, s.Repository, "merge-tree", "--write-tree", "--name-only", "--no-messages", head, result)
	if err != nil {
		return nil, false
	}
	out, err := cmd.Output()
	if err == nil {
		return nil, true
	}
	// A conflict prints the tree and then one conflicted file per line.
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, line := range lines[min(1, len(lines)):] {
		if line = strings.TrimSpace(line); line == "" {
			break
		}
		if !slices.Contains(files, line) {
			files = append(files, line)
		}
	}
	return files, false
}

// The two refusals of checkMergeBuild: the merged result failed a build (the
// code), or a build could not run (unreadable files, a failed checkout, no go
// tool, a module that could not be fetched, a timeout).
const (
	mergeBuildFailed  = "merge refused: the merged result does not build: "
	mergeBuildNotRun  = "merge refused: the merged result could not be built: "
	mergeBuildCommand = "go build ./..."
)

// checkMergeBuild builds the merged candidate itself in both editions
// (go build ./... and go build -tags governed ./...) in a scratch checkout.
// Only two passing builds let the merge go on (built is true). A build that
// fails refuses with mergeBuildFailed whatever the integration head does; a
// build that could not run refuses with mergeBuildNotRun where
// NotRunCheckBlocks; elsewhere the merge goes on and records it.
// A project without a root go.mod has no edition to build: built is false and
// nothing is refused. Cancellation is the caller's error, not a refusal.
func (s *MarshalService) checkMergeBuild(ctx context.Context, in *marshal.MergeIntent) (built bool, refusal string, err error) {
	isGo, goErr := s.commitGoMod(ctx, in.Candidate)
	if ctx.Err() != nil {
		return false, "", ctx.Err()
	}
	if goErr != nil {
		return false, mergeBuildNotRun + "the project's files could not be read", nil
	}
	if !isGo {
		return false, "", nil
	}
	editions := []struct{ tags, command string }{
		{"", mergeBuildCommand},
		{"governed", "go build -tags governed ./..."},
	}
	var failed string
	var unclear []string
	checkoutErr := s.withCommitCheckout(ctx, in.Candidate, func(dir string) {
		for _, e := range editions {
			res := runGoBuildTags(ctx, dir, e.tags)
			switch {
			case res.ok:
			case res.unclear != "":
				unclear = append(unclear, e.command+": "+res.unclear)
			default:
				failed = mergeBuildFailed + e.command + " failed: " + res.line
				return
			}
		}
	})
	if ctx.Err() != nil {
		return false, "", ctx.Err()
	}
	switch {
	case failed != "":
		return false, failed, nil
	case checkoutErr != nil:
		return false, mergeBuildNotRun + "the project could not be checked out to build it", nil
	case len(unclear) > 0 && !marshal.NotRunCheckBlocks:
		// The build could not run: said with the merge, never a pass.
		in.CheckSkipped = true
		in.ChecksNotRun = append(in.ChecksNotRun, unclear...)
		if s.RecordActivity != nil {
			s.RecordActivity(in.Task + ": the merged result was not built: " + strings.Join(unclear, "; "))
		}
		return false, "", nil
	case len(unclear) > 0:
		return false, mergeBuildNotRun + strings.Join(unclear, "; "), nil
	}
	return true, "", nil
}

// mergeCheckRefused starts the refusal of a merge whose task check failed on
// the merged result; mergeCheckOnHead ends its command and exit code.
const (
	mergeCheckRefused = "merge refused: approved check "
	mergeCheckOnHead  = " on the merge candidate:"
	// mergeCheckNotRunWord follows mergeCheckRefused when the check did not
	// run at the merge (not a failure of the code).
	mergeCheckNotRunWord = "not run: "
)

// MergeRefusalKind says why a merge was refused, for the surfaces that show it.
type MergeRefusalKind string

const (
	MergeRefusedOther       MergeRefusalKind = ""
	MergeRefusedCheckFailed MergeRefusalKind = "check_failed"
	MergeRefusedCheckNotRun MergeRefusalKind = "check_not_run"
)

// mergeRefusalKind reads the kind of a refusal made by checkMergeCandidate.
func mergeRefusalKind(refusal string) MergeRefusalKind {
	check, ok := strings.CutPrefix(refusal, mergeCheckRefused)
	if !ok {
		return MergeRefusedOther
	}
	if strings.HasPrefix(check, mergeCheckNotRunWord) {
		return MergeRefusedCheckNotRun
	}
	if strings.Contains(check, mergeCheckOnHead) {
		return MergeRefusedCheckFailed
	}
	return MergeRefusedOther
}

// MergeRefusedError preserves the accepted hand-in and its review when a
// check fails before publication.
type MergeRefusedError struct {
	TaskID string
	// Reason is the whole refusal, with the output of a failed check.
	Reason string
	// Kind is why the merge was refused.
	Kind MergeRefusalKind
}

// OneLine is the refusal on one line for the chat strip: the task, that it
// was not merged, and the line of the check's output that names the cause.
func (e *MergeRefusedError) OneLine() string {
	prefix := e.TaskID + " not merged: "
	check, _ := strings.CutPrefix(e.Reason, mergeCheckRefused)
	switch e.Kind {
	case MergeRefusedCheckNotRun:
		output := strings.TrimSpace(redactWorkerDiagnostic(strings.TrimPrefix(check, mergeCheckNotRunWord)))
		if output == "" {
			output = "it could not run"
		}
		return prefix + "check not run: " + manualOneLine(strings.TrimSuffix(output, "."))
	case MergeRefusedCheckFailed:
		_, output, _ := strings.Cut(check, mergeCheckOnHead)
		line := checkReasonLine(strings.TrimSpace(redactWorkerDiagnostic(output)))
		if line == "" {
			return prefix + "its check failed"
		}
		return prefix + "its check failed: " + line
	}
	return prefix + manualOneLine(plainMergeRefusal(e.Reason))
}

func (e *MergeRefusedError) Error() string {
	return "task " + e.TaskID + " was not merged: " + plainMergeRefusal(e.Reason)
}

// checkMergeCandidate runs the task's current checks on the staged candidate.
// One that fails refuses the merge; one that could not run at all refuses it
// only where NotRunCheckBlocks.
func (s *MarshalService) checkMergeCandidate(ctx context.Context, runID string, t marshal.Task, in *marshal.MergeIntent) (string, error) {
	if request, _ := ctx.Value(activeManualAttemptKey{}).(string); request != "" && len(t.Checks) > 0 && s.Store != nil {
		// The Board's Activity says the merge waits on the check; the stop
		// reaches the check through the attempt's context.
		_ = s.Store.SetManualAttemptPhase(ctx, s.ProjectID, request, "running your check")
		defer func() {
			_ = s.Store.SetManualAttemptPhase(context.WithoutCancel(ctx), s.ProjectID, request, "integrating hand-in")
		}()
	}
	for _, c := range t.Checks {
		checkCtx := s.withTaskDependencies(ctx, runID, t)
		if t.Mode == marshal.Governed {
			if s.GovernedCheck == nil {
				return "", errors.New("governed check runner is unavailable for the restaged candidate")
			}
			task := t
			checkCtx = driver.WithCheckRunner(ctx, func(ctx context.Context, dir, command string) marshal.CommandRecord {
				return s.GovernedCheck(ctx, runID, task.PlanTaskID, task.Worker, dir, command)
			})
		}
		// The check runs in its own detached checkout of the candidate.
		record := driver.RunCheck(s.timeChecks(checkCtx, "merge"), s.Repository, in.Candidate, c.Command, driver.DefaultCheckTimeout)
		if record.CheckSkipped() {
			in.CheckSkipped = true
		}
		if record.ExitCode != 0 {
			if ctx.Err() != nil {
				// The owner stopped the merge (or its time ran out): not a failed check.
				return "", ctx.Err()
			}
			if record.Command == "" {
				record.Command = c.Command
			}
			if !marshal.NotRunCheckBlocks {
				if line := checkNotRunLine(record); line != "" {
					// It says nothing about the candidate: the merge goes on
					// and records what did not run.
					in.CheckSkipped = true
					in.ChecksNotRun = append(in.ChecksNotRun, line)
					if s.RecordActivity != nil {
						s.RecordActivity(t.PlanTaskID + ": check not run at the merge: " + line)
					}
					continue
				}
			}
			// Keep the actual shell diagnostic for missing tools, even on exit 127.
			missingTool := record.ExitCode == checkNotACommand && record.Cut == "" && missingCheckDependency(record.Output)
			if state, line := classifyCheck(record, driver.DefaultCheckTimeout); state == marshal.OwnerCheckNotRun && !missingTool {
				// Said as the build says it: it did not run, it did not fail.
				return mergeCheckRefused + mergeCheckNotRunWord + line, nil
			}
			return fmt.Sprintf("%s%s failed (exit %d)%s %s", mergeCheckRefused, redactWorkerDiagnostic(c.Command), record.ExitCode, mergeCheckOnHead, strings.TrimSpace(redactWorkerDiagnostic(record.Output))), nil
		}
	}
	return "", nil
}

// revalidateMergeCandidate obtains a fresh cross-review when the integration
// head advanced and the approved policy requires it.
func (s *MarshalService) revalidateMergeCandidate(ctx context.Context, runID string, run marshal.Run, i int, in *marshal.MergeIntent) (string, error) {
	t := run.Tasks[i]
	if in.OwnerChecked || run.EffectiveReviewPolicy().CrossReview == marshal.CrossReviewOff {
		return "", nil
	}
	if standaloneManualRun(run) {
		// The owner's merge order accepted this hand-in and a review is his
		// choice: the one he asked for stays as it is, and the merge needs
		// no new one once the task's check passed on the merged result.
		return "", nil
	}
	if s.CrossReview == nil {
		return "", errors.New("a fresh review of the restaged candidate is unavailable")
	}
	stored, err := s.Store.GetMarshalHandIn(ctx, runID, t.PlanTaskID, in.Attempt)
	if err != nil {
		return "", err
	}
	h := stored.Value
	h.BaseCommit = in.ExpectedHead
	h.ResultCommit = in.Candidate
	reviewTask := t
	architecture, architectureRequired := s.reviewArchitecture(ctx, run, t)
	reviewTask.ArchitectureContext = architecture
	if err := s.loadOwnerReworkRequirements(ctx, runID, run, &reviewTask); err != nil {
		return "", err
	}
	requirements, err := s.reviewRequirements(ctx, run, reviewTask)
	if err != nil {
		return "", err
	}
	reviewCtx := context.WithValue(s.architectureReviewContext(ctx, run), reviewSourceKey{}, reviewSource{Requirements: requirements})
	review, _, err := s.CrossReview(reviewCtx, reviewTask, h, run.TaskControl(t))
	if err != nil {
		return "", err
	}
	if err := checkArchitectureReview(&review, architectureRequired); err != nil {
		return "", err
	}
	if err := s.observeArchitectureReview(ctx, run, t, h, review); err != nil {
		return "", err
	}
	if review.Verdict != marshal.VerdictAccept && review.Verdict != marshal.VerdictReturn && review.Verdict != marshal.VerdictReassign && review.Verdict != marshal.VerdictEscalate {
		return "", errors.New("invalid independent model review verdict")
	}
	scopeReview(&review, reviewTask, h, requirements)
	if review.Verdict != marshal.VerdictAccept || review.Reviewer == "" || review.Reviewer == h.Worker || review.Reviewer == s.Reviewer || len(review.EvidenceRefs) == 0 {
		return "merge refused: the fresh review of the restaged candidate did not accept it", nil
	}
	in.AcceptedEvidenceDigest = checksOnlyDigest(review)
	in.ReviewNotes = acceptedReviewNotes(review)
	return "", nil
}

func gitCommonDir(ctx context.Context, dir string) (string, error) {
	common, err := gitMarshal(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(common); err == nil {
		common = resolved
	}
	return filepath.Clean(common), nil
}

// checkIntegrationCheckout requires the run-owned integration checkout to
// be exactly want: the same repository, the integration branch checked out,
// branch and HEAD at want, index and tracked files matching want, no Git
// operation in progress and no source-disqualifying untracked change.
func (s *MarshalService) checkIntegrationCheckout(ctx context.Context, in *marshal.MergeIntent, ref, want, wantTree string) error {
	dir := in.Worktree
	if _, err := os.Lstat(dir); err != nil {
		return fmt.Errorf("integration checkout %s is unavailable: %w", dir, err)
	}
	if common, err := gitCommonDir(ctx, dir); err != nil || common != in.CommonDir {
		return fmt.Errorf("integration checkout %s is not in the approved repository", dir)
	}
	if head, err := gitMarshal(ctx, dir, "symbolic-ref", "-q", "HEAD"); err != nil || head != ref {
		return fmt.Errorf("integration checkout %s does not have %s checked out", dir, ref)
	}
	if got, err := gitMarshal(ctx, s.Repository, "rev-parse", "--verify", ref); err != nil || got != want {
		return fmt.Errorf("integration branch %s is %s, want %s", ref, got, want)
	}
	if got, err := gitMarshal(ctx, dir, "rev-parse", "HEAD"); err != nil || got != want {
		return fmt.Errorf("integration checkout HEAD is %s, want %s", got, want)
	}
	for _, pending := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "REBASE_HEAD"} {
		if _, err := gitMarshal(ctx, dir, "rev-parse", "-q", "--verify", pending); err == nil {
			return fmt.Errorf("integration checkout %s has a Git operation in progress (%s)", dir, pending)
		}
	}
	if wantTree != "" {
		if got, err := gitMarshal(ctx, dir, "rev-parse", want+"^{tree}"); err != nil || got != wantTree {
			return fmt.Errorf("integration head tree is %s, want %s", got, wantTree)
		}
	}
	if _, err := gitMarshal(ctx, dir, "diff-index", "--cached", "--quiet", want); err != nil {
		return fmt.Errorf("integration checkout index does not match %s", want)
	}
	status, err := gitMarshalStdout(ctx, dir, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return fmt.Errorf("inspect integration checkout: %w", err)
	}
	if changes := hostgit.SourceStatusChanges(status); len(changes) > 0 {
		return fmt.Errorf("integration checkout %s has uncommitted changes: %s", dir, strings.Join(changes, "; "))
	}
	return nil
}

// publishMergeCandidate fast-forwards the run-owned integration checkout to
// the staged candidate, updating branch, index and files together, then
// requires the checkout to be exactly the candidate.
func (s *MarshalService) publishMergeCandidate(ctx context.Context, in *marshal.MergeIntent, ref string) error {
	if in.Candidate != in.ExpectedHead {
		if _, err := gitMarshal(ctx, in.Worktree, "merge", "--ff-only", "--no-edit", "--no-overwrite-ignore", in.Candidate); err != nil {
			return fmt.Errorf("publish merge of %s: %w", in.Task, err)
		}
	}
	return s.checkIntegrationCheckout(ctx, in, ref, in.Candidate, in.CandidateTree)
}

// mergeIntentCurrent reports why a journaled merge intent no longer matches
// the run, its approval or its staged candidate, or "".
func (s *MarshalService) mergeIntentCurrent(ctx context.Context, runID string, run marshal.Run, op *marshal.LifecycleOperation) string {
	in := op.Merge
	i := taskIndex(run, op.TaskID)
	switch {
	case i < 0 || in.Task != op.TaskID || in.Run != runID:
		return "the intent names another task"
	case run.Tasks[i].ResultCommit != in.Result || run.Tasks[i].State != marshal.Accepted && !in.MatchesOwnerCheckedResult(run, run.Tasks[i]):
		return "the accepted result changed"
	case run.ApprovalScopeDigest != in.PlanDigest || checksOnlyDigest(run.Tasks[i].Checks) != in.ApprovedChecksDigest:
		return "the approved plan or checks changed"
	case in.Worktree != filepath.Join(s.Worktrees, integrationTaskID(runID, run)):
		return "the intent names another integration checkout"
	}
	if got, err := gitMarshal(ctx, s.Repository, "rev-parse", "--verify", in.StagingRef); err != nil || got != in.Candidate {
		return "the staged candidate ref is missing or moved"
	}
	if got, err := gitMarshal(ctx, s.Repository, "rev-parse", in.Candidate+"^{tree}"); err != nil || got != in.CandidateTree {
		return "the staged candidate tree changed"
	}
	return ""
}

// recoverMergeIntent reconciles a journaled merge with its staged
// candidate. A clean checkout at the candidate acknowledges; a clean
// checkout still at the expected head retries the fast-forward. A partial,
// divergent or dirty checkout holds the journal with an inspection reason.
// No published effect reports completed=false with no error.
func (s *MarshalService) recoverMergeIntent(ctx context.Context, runID string, run marshal.Run, op *marshal.LifecycleOperation, publish bool) (bool, error) {
	in := op.Merge
	hold := func(reason string) error {
		return interruptedOperationRefusal(runID, op, marshal.EffectsPartial, fmt.Sprintf("unfinished merge %s: %s; inspect retained worktree %s and staged ref %s", op.ID, reason, in.Worktree, in.StagingRef), []string{"/marshal status", "/marshal amend"})
	}
	if reason := s.mergeIntentCurrent(ctx, runID, run, op); reason != "" {
		return false, hold(reason)
	}
	ref, err := gitMarshal(ctx, s.Repository, "rev-parse", "--verify", op.Target)
	switch {
	case err != nil:
		if _, statErr := os.Lstat(in.Worktree); statErr == nil {
			return false, hold("integration branch is unreadable")
		}
		return false, nil
	case ref == in.Candidate:
		if in.Candidate == in.ExpectedHead && (s.architectureIntentCurrentEdition(ctx, run, in) != "" || s.architectureReceiptCurrentEdition(ctx, run, in) != "") {
			return false, nil
		}
		if err := s.checkIntegrationCheckout(ctx, in, op.Target, in.Candidate, in.CandidateTree); err != nil {
			return false, hold(err.Error())
		}
		return true, nil
	case ref == in.ExpectedHead:
		if _, statErr := os.Lstat(in.Worktree); statErr != nil {
			return false, nil
		}
		if err := s.checkIntegrationCheckout(ctx, in, op.Target, in.ExpectedHead, ""); err != nil {
			return false, hold(err.Error())
		}
		if !publish {
			return false, nil
		}
		// Publishing needs the architecture the candidate was checked
		// against; one already published is acknowledged as it is. When the
		// architecture changed, nothing is published: the run pauses and a
		// fresh merge checks the task against the current architecture.
		if reason := s.architectureIntentCurrentEdition(ctx, run, in); reason != "" {
			return false, nil
		}
		if reason := s.architectureReceiptCurrentEdition(ctx, run, in); reason != "" {
			return false, nil
		}
		if err := s.publishMergeCandidate(ctx, in, op.Target); err != nil {
			return false, hold(err.Error())
		}
		return true, nil
	default:
		return false, hold("integration moved to " + ref)
	}
}
