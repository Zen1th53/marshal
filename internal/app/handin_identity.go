package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// gitIdentityInstruction is what the owner runs so MARSHAL can commit a
// worker's result under the owner's own identity. MARSHAL never makes one up.
const gitIdentityInstruction = "    git config --global user.name \"Your Name\"\n" +
	"    git config --global user.email \"you@example.com\""

// missingGitIdentity names every one of user.name and user.email that Git
// cannot find for dir, the way the hand-in commit looks them up, joined
// with " and ", or "". Naming both at once spares the owner a second pause
// for the email after setting only the name.
func missingGitIdentity(ctx context.Context, dir string) (string, error) {
	var missing []string
	for _, key := range []string{"user.name", "user.email"} {
		cmd, err := hostgit.Command(ctx, dir, "config", "--get", key)
		if err != nil {
			return "", err
		}
		out, err := cmd.Output()
		var exit *exec.ExitError
		if (errors.As(err, &exit) && exit.ExitCode() == 1) || (err == nil && strings.TrimSpace(string(out)) == "") {
			missing = append(missing, key)
			continue
		}
		if err != nil {
			return "", err
		}
	}
	return strings.Join(missing, " and "), nil
}

// refuseDispatchWithoutGitIdentity stops a task that will write files
// before its worker starts when Git has no identity: the hand-in commit
// would fail after the model run, spending it for nothing. The run pauses
// with the instruction; resuming after the owner sets one dispatches again.
func (s *MarshalService) refuseDispatchWithoutGitIdentity(ctx context.Context, runID string, run marshal.Run, rev int64, t marshal.Task, ownerRebuild bool) error {
	if len(t.Files) == 0 || s.Repository == "" {
		return nil
	}
	key, err := missingGitIdentity(ctx, s.Repository)
	if err != nil || key == "" {
		// A repository Git cannot inspect is reported by the dispatch itself.
		return nil
	}
	reason := fmt.Sprintf("Git has no %s here, so MARSHAL cannot commit %s's work and did not start it. Set your name and email, then resume:\n%s", key, t.Worker, gitIdentityInstruction)
	if ownerRebuild {
		return fmt.Errorf("Git has no %s here, so MARSHAL cannot commit the rebuild. Set your name and email, then try again:\n%s", key, gitIdentityInstruction)
	}
	resume := run.State
	pauseMarshal(&run, marshal.Pause{Reason: reason, Detail: "git commit requires " + key, Code: marshal.CodeGitIdentity, Action: marshal.PauseResume, ResumeState: resume, TaskID: t.PlanTaskID, Resolutions: []string{"Set a Git user.name and user.email for this repository or globally, then resume."}})
	if err := s.save(context.WithoutCancel(ctx), runID, run, rev); err != nil {
		return err
	}
	if s.RecordActivity != nil {
		s.RecordActivity(reason)
	}
	return fmt.Errorf("dispatch paused: git commit requires %s; configure it in the repository or git configuration", key)
}

// pauseHandInNotRecorded stops a task whose worker finished but whose
// hand-in MARSHAL could not record. It is not an infrastructure failure:
// another attempt re-runs the model and fails the same way. The owner fixes
// the cause and retries the task.
func (s *MarshalService) pauseHandInNotRecorded(ctx context.Context, runID, taskID, cause string, skipChecks bool) error {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return model.ErrNotFound
	}
	t := &run.Tasks[i]
	// A retry outside standalone Manual mode may open a fresh lane.
	retireWorkerAuthLane(run, t)
	if err := marshal.SetTaskState(t, marshal.Escalated); err != nil {
		return err
	}
	t.EscalationCode, t.EscalationReason = marshal.CodeHandInNotRecorded, handInRecordingDiagnostic(cause)
	t.HandInChecksOmitted = skipChecks
	run.Operation = nil
	pause := handInRecordingPause(*t)
	pauseMarshal(&run, pause)
	if err := s.record(ctx, runID, taskID, events.EventTypeMarshalEscalated, map[string]any{"reason": pause.Detail, "summary": pause.Reason, "hand_in_not_recorded": true, "worker": t.Worker}); err != nil {
		return err
	}
	if s.RecordActivity != nil {
		s.RecordActivity(pause.Reason)
	}
	return s.save(ctx, runID, run, rev)
}

func handInRecordingDiagnostic(cause string) string {
	return adapter.DiagnosticSummary(redaction.Diagnostic(cause), 1000)
}

func handInRecordingPause(t marshal.Task) marshal.Pause {
	reason := t.EscalationReason
	plain := fmt.Sprintf("%s finished, but MARSHAL could not record its work: %s. Fix the cause, then retry the task.", t.Worker, reason)
	resolution := "Fix the reported cause, then press y and confirm with Enter to retry the task."
	if lower := strings.ToLower(reason); strings.Contains(lower, "user.name") || strings.Contains(lower, "user.email") {
		plain = fmt.Sprintf("%s finished, but Git has no identity here, so MARSHAL could not commit its work. Set your name and email, then retry the task:\n%s", t.Worker, gitIdentityInstruction)
		resolution = "Set a Git user.name and user.email, then press y and confirm with Enter to retry the task."
	}
	return marshal.Pause{Reason: plain, Detail: reason, Code: marshal.CodeHandInNotRecorded, Action: marshal.PauseRetryTask, TaskID: t.PlanTaskID, Resolutions: []string{resolution}}
}

func manualHandInRetryTask(run marshal.Run, taskID string) bool {
	p := run.Pause
	if !standaloneManualRun(run) || run.State != marshal.AwaitingUser || run.CommandFence != "" || p == nil ||
		p.Code != marshal.CodeHandInNotRecorded || p.Action != marshal.PauseRetryTask {
		return false
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return false
	}
	return isHandInRecordingEscalation(run.Tasks[i])
}

func isHandInRecordingEscalation(t marshal.Task) bool {
	return t.Mode == marshal.Native && t.State == marshal.Escalated && t.EscalationCode == marshal.CodeHandInNotRecorded
}

func clearHandInRecordingPause(run *marshal.Run, taskID string) {
	if run.Pause.TaskID != taskID {
		return
	}
	for _, t := range run.Tasks {
		if isHandInRecordingEscalation(t) {
			pauseMarshal(run, handInRecordingPause(t))
			return
		}
	}
	run.State, run.Pause = marshal.Reviewing, nil
}

// retryManualHandIn records the exited worker's original checkout and uses
// the normal hand-in validation and completion path.
func (s *MarshalService) retryManualHandIn(ctx context.Context, runID string, run marshal.Run, taskID string) (marshal.HandIn, error) {
	t := run.Tasks[taskIndex(run, taskID)]
	if t.QuarantinedRef != "" || t.StaleProcessExitUnverified || !marshalCommitPattern.MatchString(t.BaseCommit) {
		return marshal.HandIn{}, errors.New("the kept work cannot be recorded because its original base could not be verified")
	}
	for _, slot := range run.Slots {
		if slot.TaskID == taskID && slot.Active() {
			return marshal.HandIn{}, errors.New("the worker must exit before Marshal can record its work")
		}
	}
	dir := filepath.Join(s.Worktrees, taskArtifactID(runID, t))
	kept, err := worktree.New(s.Repository, s.Worktrees).Inspect(ctx, dir)
	if err != nil || kept.Branch != t.Branch {
		return marshal.HandIn{}, errors.New("Marshal could not verify the kept task checkout on its original branch")
	}
	if _, err := gitMarshal(ctx, kept.Path, "merge-base", "--is-ancestor", t.BaseCommit, kept.HEAD); err != nil {
		// A retained carry can still be merging the admitted base. Recording
		// its resolution is the commit that makes the base an ancestor.
		if worktree.PendingMergeHead(ctx, kept.Path) != t.BaseCommit {
			return marshal.HandIn{}, errors.New("the kept task checkout no longer descends from the worker's original base")
		}
	}
	modelName, _ := t.WorkerModelEffort()
	req := driver.Request{RunID: runID, Task: t, Worktree: kept.Path, Model: modelName, SkipChecks: t.HandInChecksOmitted}
	d := MarshalDispatch{Handle: driver.NewHandle(req), TaskID: taskID, Started: s.clock()}
	return s.collectHandIn(ctx, runID, d, true)
}
