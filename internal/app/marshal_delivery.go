package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectknowledge"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// DeliveryStopError is a close that cannot move the target branch for a
// reason the person can fix: Reason says what is in the way and Next what to
// do, both in plain words. The run is left exactly as it was (verified, not
// closed), so the owner can retry delivery from the paused card.
type DeliveryStopError struct {
	Reason string
	Next   string
	Cause  error
}

func (e *DeliveryStopError) Error() string {
	reason, next := e.StopReason()
	text := strings.TrimSpace(reason + " " + next)
	if e.Cause != nil {
		text += " (" + e.Cause.Error() + ")"
	}
	return text
}

func (e *DeliveryStopError) Unwrap() error { return e.Cause }

// StopReason is the stop as the Board shows it.
func (e *DeliveryStopError) StopReason() (string, string) {
	return e.Reason, marshal.PauseRecoveryText(e.Next)
}

// RetryUntrackedDelivery is the next step for an untracked-file delivery stop.
const RetryUntrackedDelivery = "Move or remove the untracked files."

// maxDirtyNames bounds the file names a delivery stop lists.
const maxDirtyNames = 6

// deliveryCheckout is where the target branch is checked out ("" when no
// worktree has it), once it is safe for Git to fast-forward that checkout: the
// main worktree, on the target at the approved base, with no uncommitted
// source change. Anything else is a DeliveryStopError that touches nothing:
// the person's uncommitted work is never stashed, overwritten or merged into.
// keepLocal (a default-edition Manual run) lets a checkout with uncommitted
// changes move too, exactly as git merge --ff-only would: Git itself then
// refuses, touching nothing, when a delivered file has local changes.
func (s *MarshalService) deliveryCheckout(ctx context.Context, branch, target, old string, keepLocal bool) (string, error) {
	checkedOut, err := marshalTargetWorktree(ctx, s.Repository, target)
	if err != nil || checkedOut == "" {
		return "", err
	}
	// Only the main worktree has the same Git and common directories.
	dirs, err := gitMarshal(ctx, checkedOut, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return "", &DeliveryStopError{Reason: fmt.Sprintf("MARSHAL could not read your checkout of %s.", branch), Next: "Press Enter to try again.", Cause: err}
	}
	if paths := strings.Split(dirs, "\n"); len(paths) != 2 || paths[0] != paths[1] {
		return "", &DeliveryStopError{Reason: fmt.Sprintf("%s is checked out in another working folder, %s.", branch, checkedOut), Next: "Switch that folder to a different branch, then press Enter to finish delivering."}
	}
	status, err := gitMarshalStdout(ctx, checkedOut, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return "", &DeliveryStopError{Reason: fmt.Sprintf("MARSHAL could not read your checkout of %s.", branch), Next: "Press Enter to try again.", Cause: err}
	}
	if changes := hostgit.SourceStatusChanges(status); len(changes) > 0 && !keepLocal {
		var untracked, tracked []string
		for _, change := range changes {
			if strings.HasPrefix(change, "?? ") {
				untracked = append(untracked, change)
			} else {
				tracked = append(tracked, change)
			}
		}
		if len(untracked) > 0 {
			reason := "Untracked files block delivery (" + dirtyNames(untracked) + ")."
			next := RetryUntrackedDelivery
			if len(tracked) > 0 {
				reason += " Your checkout also has uncommitted changes (" + dirtyNames(tracked) + ")."
				next = "Commit, stash or undo the tracked changes. " + next
			}
			return "", &DeliveryStopError{Reason: reason, Next: next}
		}
		return "", &DeliveryStopError{
			Reason: fmt.Sprintf("Your checkout of %s has uncommitted changes (%s).", branch, dirtyNames(changes)),
			Next:   "Stash them (git stash -u) or undo them, then press Enter to finish delivering.",
		}
	}
	head, branchErr := gitMarshal(ctx, checkedOut, "symbolic-ref", "HEAD")
	current, currentErr := gitMarshal(ctx, checkedOut, "rev-parse", "HEAD")
	if branchErr != nil || head != target || currentErr != nil || current != old {
		return "", &DeliveryStopError{Reason: fmt.Sprintf("%s changed while the run was finishing.", branch), Next: "Press Enter to try again."}
	}
	return checkedOut, nil
}

// dirtyNames lists the paths of porcelain v1 status lines, at most
// maxDirtyNames of them.
func dirtyNames(lines []string) string {
	var names []string
	for _, line := range lines {
		if len(line) < 4 {
			continue
		}
		name := line[3:]
		if strings.ContainsAny(line[:2], "RC") {
			if _, renamed, ok := strings.Cut(name, " -> "); ok {
				name = renamed
			}
		}
		names = append(names, strings.TrimSuffix(name, "/"))
	}
	if len(names) == 0 {
		return "files MARSHAL could not name"
	}
	if len(names) > maxDirtyNames {
		return strings.Join(names[:maxDirtyNames], ", ") + fmt.Sprintf(" and %d more", len(names)-maxDirtyNames)
	}
	return strings.Join(names, ", ")
}

// gitMarshalStdout is gitMarshal for output whose leading spaces matter
// (porcelain status): stdout only, trailing newlines trimmed.
func gitMarshalStdout(ctx context.Context, dir string, args ...string) (string, error) {
	cmd, err := hostgit.Command(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

// laneBranch is a Process05 lane's branch: marshal/lane-<id>/<task>. A
// serial Process05 run's own branch (marshal/run-<plan>-<n>/<task>) is not
// one: its worktree stays, because the required-context attestation of the
// close is checked against it afterwards.
var laneBranch = regexp.MustCompile(`^refs/heads/` + regexp.QuoteMeta(statepath.RefName) + `/(lane-[0-9a-f]+)/(.+)$`)

// preservedAttempt is a run's own record of a returned or provider-limited
// attempt: refs/marshal/<run>/[r<n>/](returned|limited)/<task>/attempt-<n>.
var preservedAttempt = regexp.MustCompile(`^(?:r[0-9]+/)?(?:returned|limited)/(.+)/attempt-[0-9]+$`)

// cleanupDeliveredRun removes what a closed run leaves behind: the run's own
// worktrees in MARSHAL's state folder and their marshal/* branches, but only
// those that are clean and whose commit is kept elsewhere, either in the
// target branch or in the run's own record of a returned attempt. A branch is
// the run's when it is named for the run, or when it is a lane branch of one
// of the run's tasks whose tip is one of the run's result or returned
// commits. Anything unmerged and unrecorded, dirty, checked out elsewhere,
// outside the state folder or not on a MARSHAL branch is kept; the person's
// own branches and worktrees are never candidates. The close checkpoint ref
// (refs/marshal/<run>/pre-close) is kept: it is the restore point that makes
// the close reversible. It is best effort: a failure keeps the item, is
// reported to Activity, and never undoes the close.
func (s *MarshalService) cleanupDeliveredRun(ctx context.Context, runID string, run marshal.Run, target string) error {
	if run.State != marshal.Closed || target == "" || s.Repository == "" {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	runBranches := "refs/heads/" + statepath.RefName + "/" + runID + "/"
	results := map[string]bool{}
	tasks := map[string]bool{}
	droppedBranches := map[string]bool{}
	for _, t := range run.Tasks {
		if marshal.TaskDropped(run, t) {
			droppedBranches["refs/heads/"+t.Branch] = true
		}
		tasks[t.PlanTaskID] = true
		if t.ResultCommit != "" {
			results[t.ResultCommit] = true
		}
	}
	// Commits the run keeps for its returned attempts, by task. A branch
	// holding one loses nothing when it goes.
	runRefs := "refs/" + statepath.RefName + "/" + runID + "/"
	preserved := map[string]map[string]bool{}
	recorded := map[string]bool{}
	if refs, err := gitMarshal(ctx, s.Repository, "for-each-ref", "--format=%(refname) %(objectname)", runRefs); err == nil {
		for _, line := range strings.Split(refs, "\n") {
			name, tip, ok := strings.Cut(strings.TrimSpace(line), " ")
			if !ok {
				continue
			}
			if m := preservedAttempt.FindStringSubmatch(strings.TrimPrefix(name, runRefs)); m != nil && tasks[m[1]] {
				if preserved[m[1]] == nil {
					preserved[m[1]] = map[string]bool{}
				}
				preserved[m[1]][tip] = true
				recorded[tip] = true
			}
		}
	}
	// Interrupted checkouts can outlive the run even when their tips are
	// already included in delivery. Their recovery refs pin those branches.
	recoveryRefs, err := gitMarshal(ctx, s.Repository, "for-each-ref", "--format=%(refname)", worktree.RecoveryRefPrefix)
	if err != nil {
		return err
	}
	interrupted := map[string]bool{}
	for _, ref := range strings.Fields(recoveryRefs) {
		branch := strings.TrimPrefix(ref, worktree.RecoveryRefPrefix)
		if slash := strings.LastIndexByte(branch, '/'); slash > 0 {
			interrupted["refs/heads/"+branch[:slash]] = true
		}
	}
	owned := func(branch, tip string) bool {
		if interrupted[branch] || droppedBranches[branch] {
			return false
		}
		if strings.HasPrefix(branch, runBranches) {
			return true
		}
		m := laneBranch.FindStringSubmatch(branch)
		return m != nil && tasks[m[2]] && (results[tip] || preserved[m[2]][tip])
	}
	// The integration head a rewritten branch replaced (manualReplacedRef)
	// keeps the run's task commits too.
	replaced, _ := gitMarshal(ctx, s.Repository, "rev-parse", "--verify", "--quiet", manualReplacedRef(runID)+"^{commit}")
	kept := func(tip string) bool {
		if recorded[tip] {
			return true
		}
		if _, err := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", tip, target); err == nil {
			return true
		}
		return replaced != "" && gitIsAncestor(ctx, s.Repository, tip, replaced)
	}
	var failures []error
	failed := func(branch, reason string, err error) {
		failures = append(failures, err)
		if s.RecordActivity != nil {
			s.RecordActivity("Marshal could not remove a finished task's branch " + strings.TrimPrefix(branch, "refs/heads/") + ": " + reason + ".")
		}
	}
	roots := []string{realDir(s.Worktrees), realDir(filepath.Join(s.Repository, statepath.DirName, "branches"))}
	list, err := gitMarshal(ctx, s.Repository, "worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	checkedOut := map[string]bool{}
	for _, entry := range strings.Split(list, "\n\n") {
		var path, head, branch string
		for _, line := range strings.Split(entry, "\n") {
			switch {
			case strings.HasPrefix(line, "worktree "):
				path = strings.TrimPrefix(line, "worktree ")
			case strings.HasPrefix(line, "HEAD "):
				head = strings.TrimPrefix(line, "HEAD ")
			case strings.HasPrefix(line, "branch "):
				branch = strings.TrimPrefix(line, "branch ")
			}
		}
		if branch == "" {
			continue
		}
		checkedOut[branch] = true
		inState := false
		for _, root := range roots {
			if root != "" && filepath.Dir(realDir(path)) == root && strings.HasPrefix(filepath.Base(path), "TASK-") {
				inState = true
			}
		}
		if !inState || !owned(branch, head) || !kept(head) {
			continue
		}
		release, err := s.hostSessions().claimFolder(path)
		if err != nil {
			continue // the owner still works in it
		}
		defer release()
		if strings.HasPrefix(branch, runBranches) && !strings.HasPrefix(filepath.Base(path), "TASK-"+runID+"-") {
			continue
		}
		status, err := gitMarshalStdout(ctx, path, "status", "--porcelain=v1", "--untracked-files=all")
		if err != nil || len(hostgit.SourceStatusChanges(status)) > 0 {
			continue
		}
		if _, err := gitMarshal(ctx, s.Repository, "worktree", "remove", "--force", path); err != nil {
			failed(branch, "its working folder could not be removed", err)
			continue
		}
		checkedOut[branch] = false
		if s.runtime != nil {
			// The checkout Marshal just removed takes its search index
			// with it; no other index is touched.
			projectknowledge.RemoveWorktreeIndex(s.runtime.layout.RuntimeDir, path)
		}
	}
	refs, err := gitMarshal(ctx, s.Repository, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/"+statepath.RefName+"/")
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, line := range strings.Split(refs, "\n") {
		branch, tip, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || checkedOut[branch] || !owned(branch, tip) || !kept(tip) {
			continue
		}
		// Compare-and-delete: a branch that moved since it was read is kept.
		if _, err := gitMarshal(ctx, s.Repository, "update-ref", "-d", branch, tip); err != nil {
			failed(branch, "it changed while Marshal was removing it", err)
		}
	}
	return errors.Join(failures...)
}

// realDir is path with symlinks resolved, or path itself when it cannot be.
func realDir(path string) string {
	if path == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// deliveryPrecheck is the checkout refusal a close would meet now, before
// the close verifies and records anything.
func (s *MarshalService) deliveryPrecheck(ctx context.Context, branch string, keepLocal bool) error {
	target := "refs/heads/" + branch
	current, err := gitMarshal(ctx, s.Repository, "rev-parse", target)
	if err != nil {
		return err
	}
	_, err = s.deliveryCheckout(ctx, branch, target, current, keepLocal)
	return err
}

// gitIsAncestor reports whether ancestor is in descendant's history.
func gitIsAncestor(ctx context.Context, repo, ancestor, descendant string) bool {
	_, err := gitMarshal(ctx, repo, "merge-base", "--is-ancestor", ancestor, descendant)
	return err == nil
}

// catchUpManualIntegration brings the owner's branch into a default-edition
// Manual run's integration before delivery, when the branch moved since the
// run started (the owner's own commits, or another order delivered first).
// The merge is built the way a task merge is (merge-tree, then a commit on
// the integration branch), so no hook or merge driver runs. A conflict stops
// the delivery and changes nothing.
//
// A branch the owner rewrote since (an amend, a rebase, a reset) no longer
// holds the commit the run started from. The run's own work is then put on
// top of the branch as it is now, as one commit: only what the run changed
// is applied, so nothing the rewrite took out comes back, and the rewritten
// commits do not return to the branch's history.
func (s *MarshalService) catchUpManualIntegration(ctx context.Context, runID string, run marshal.Run, dir, branch string) error {
	current, err := gitMarshal(ctx, s.Repository, "rev-parse", "refs/heads/"+branch)
	if err != nil {
		return err
	}
	head, err := gitMarshal(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if current == run.BaseCommit || gitIsAncestor(ctx, s.Repository, current, head) {
		return nil
	}
	const redo = "Ask the Marshal to redo the order on your branch as it is now."
	if !gitIsAncestor(ctx, s.Repository, run.BaseCommit, current) {
		return s.replayManualIntegration(ctx, runID, run, dir, branch, current, head)
	}
	out, err := gitMarshal(ctx, s.Repository, "merge-tree", "--write-tree", head, current)
	if err != nil {
		return &DeliveryStopError{Reason: fmt.Sprintf("%s changed the same files as this run's work since it started.", branch), Next: redo, Cause: err}
	}
	tree := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	merged, err := gitMarshal(ctx, s.Repository, "commit-tree", tree, "-p", head, "-p", current, "-m", "marshal: bring "+branch+" into the delivery")
	if err != nil {
		return err
	}
	if _, err := gitMarshal(ctx, dir, "merge", "--ff-only", "--no-edit", merged); err != nil {
		return fmt.Errorf("bring %s into the integration: %w", branch, err)
	}
	return nil
}

// manualCatchUpSubject is the subject of the commit that brings the owner's
// branch into a Manual run's integration; its second parent is the branch.
func manualCatchUpSubject(subject string) bool {
	return strings.HasPrefix(subject, "marshal: bring ") && strings.HasSuffix(subject, " into the delivery")
}

// manualWorkBase is the commit a Manual run's own work starts from: the
// run's base, or the owner's branch as the integration last took it in
// (catchUpManualIntegration). What lies between it and the integration head
// is the run's work alone.
func (s *MarshalService) manualWorkBase(ctx context.Context, run marshal.Run, head string) string {
	out, err := gitMarshal(ctx, s.Repository, "log", "--first-parent", "--min-parents=2", "--max-parents=2", "--format=%P%x09%s", run.BaseCommit+".."+head)
	if err != nil {
		return run.BaseCommit
	}
	for _, line := range strings.Split(out, "\n") {
		parents, subject, ok := strings.Cut(line, "\t")
		if fields := strings.Fields(parents); ok && len(fields) == 2 && manualCatchUpSubject(subject) {
			return fields[1]
		}
	}
	return run.BaseCommit
}

// replayManualIntegration puts a Manual run's work on top of a branch that
// was rewritten since the run started. The integration branch moves to the
// new commit; its earlier head stays reachable under the run's own refs, so
// nothing a worker built is lost and the finished task branches can go.
func (s *MarshalService) replayManualIntegration(ctx context.Context, runID string, run marshal.Run, dir, branch, current, head string) error {
	const redo = "Ask the Marshal to redo the order on your branch as it is now."
	base := s.manualWorkBase(ctx, run, head)
	out, err := gitMarshal(ctx, s.Repository, "merge-tree", "--write-tree", "--merge-base="+base, current, head)
	if err != nil {
		return &DeliveryStopError{Reason: fmt.Sprintf("%s was rewritten since this run started (an amend, a rebase or a reset), and the run's work does not fit on it as it is now.", branch), Next: redo, Cause: err}
	}
	tree := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	merged := current
	if was, err := gitMarshal(ctx, s.Repository, "rev-parse", current+"^{tree}"); err != nil || was != tree {
		subject := "marshal: the work of " + runID
		var titles []string
		for _, t := range run.Tasks {
			if t.State == marshal.Merged && strings.TrimSpace(t.Title) != "" {
				titles = append(titles, strings.TrimSpace(t.Title))
			}
		}
		if len(titles) == 1 {
			subject = titles[0]
		}
		if merged, err = gitMarshal(ctx, s.Repository, "commit-tree", tree, "-p", current, "-m", subject); err != nil {
			return err
		}
	}
	if _, err := gitMarshal(ctx, s.Repository, "update-ref", manualReplacedRef(runID), head); err != nil {
		return err
	}
	if _, err := gitMarshal(ctx, dir, "reset", "--hard", merged); err != nil {
		return fmt.Errorf("put the run's work on %s: %w", branch, err)
	}
	return nil
}

// manualReplacedRef keeps the integration head that replayManualIntegration
// replaced: refs/marshal/<run>/replaced-integration.
func manualReplacedRef(runID string) string {
	return "refs/" + statepath.RefName + "/" + runID + "/replaced-integration"
}
