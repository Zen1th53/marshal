package app

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

// ownerCheckTimeout bounds the owner's check on a built task: the edition's
// DefaultCheckTimeout, the same as the hand-in check and the merge-time run
// (zero means no limit).
const ownerCheckTimeout = driver.DefaultCheckTimeout

const baselineCheckWarning = "this check already passes before any change; it proves nothing — give a sharper check if you want one"

var baselineBuildCheck = regexp.MustCompile(`^(?:[a-zA-Z_][a-zA-Z0-9_]*=[^ \t\r\n;&|]*[ \t]+)*(?:go[ \t]+(?:build|vet)|npm[ \t]+run[ \t]+build|tsc)(?:[ \t]+[^;&|\r\n]*)?$`)

func baselineBuildOnly(command string) bool {
	for _, step := range strings.Split(command, "&&") {
		if !baselineBuildCheck.MatchString(strings.TrimSpace(step)) {
			return false
		}
	}
	return true
}

// checkDispatchBaseline uses the same clean checkout and edition-specific
// runner as hand-in. Regression build guards can already pass on the base.
func (s *MarshalService) checkDispatchBaseline(ctx context.Context, runID string, run marshal.Run, task marshal.Task) {
	if s.RecordActivity == nil || run.BaseCommit == "" || s.Repository == "" || task.EffectiveType() != marshal.TaskChange {
		return
	}
	wait, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for _, check := range task.Checks {
		command := strings.TrimSpace(check.Command)
		noCheck := command == "true" && slices.Contains(check.Criteria, manualOrderNoCheck)
		if command == "" || noCheck || baselineBuildOnly(command) {
			continue
		}
		state, _ := s.runOwnerCheck(wait, runID, task, command, run.BaseCommit)
		if state == marshal.OwnerCheckPassed {
			s.RecordActivity(baselineCheckWarning)
			return
		}
		if wait.Err() != nil {
			break
		}
	}
}

// ownerCheckWriterWait is how long recording an outcome waits for a long step
// that holds the run's writer.
const ownerCheckWriterWait = 10 * time.Minute

// stoppedCheckWriterWait is the same for a check the owner stopped. It ends
// before closing the runtime gives up on its background checks.
const stoppedCheckWriterWait = backgroundCheckStopLimit - 5*time.Second

// beginOwnerCheck records, for the task's exact result commit, that the check
// the owner just set is running, and runs it in the background outside the
// run's writer lock. It reports whether a check was started. The caller holds
// the run's writer lock.
func (s *MarshalService) beginOwnerCheck(ctx context.Context, runID, taskID, command string) bool {
	task, ok := s.setOwnerCheck(ctx, runID, taskID, command, marshal.OwnerCheckRunning, "")
	if !ok {
		return false
	}
	commit := task.ResultCommit
	return s.ownedChecks().startFor(ctx, taskID, func(ctx context.Context) {
		state, line := s.runOwnerCheck(ctx, runID, task, command, commit)
		if errors.Is(context.Cause(ctx), errCheckStoppedByOwner) {
			// Whatever the ended process left behind is no result.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stoppedCheckWriterWait)
			defer cancel()
			s.finishOwnerCheck(ctx, runID, taskID, command, commit, marshal.OwnerCheckNotRun, marshal.CheckStoppedByOwner)
			return
		}
		if ctx.Err() != nil {
			return // cut by closing the runtime: that is no outcome of the check
		}
		s.finishOwnerCheck(ctx, runID, taskID, command, commit, state, line)
	})
}

// setOwnerCheck records state for the check the owner just set on the task's
// exact result commit. The caller holds the run's writer lock.
func (s *MarshalService) setOwnerCheck(ctx context.Context, runID, taskID, command, state, line string) (marshal.Task, bool) {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return marshal.Task{}, false
	}
	i := taskIndex(run, taskID)
	if i < 0 || run.Tasks[i].ResultCommit == "" || (run.Tasks[i].State != marshal.HandedIn && run.Tasks[i].State != marshal.Accepted) {
		return marshal.Task{}, false
	}
	t := &run.Tasks[i]
	t.OwnerCheckCommand, t.OwnerCheckCommit, t.OwnerCheckState, t.OwnerCheckLine = command, t.ResultCommit, state, line
	if err := s.save(ctx, runID, run, rev); err != nil {
		return marshal.Task{}, false
	}
	return *t, true
}

// runOwnerCheck runs the command in a clean checkout of the task's recorded
// result, with the runner the merge uses for a task's check: a governed task
// runs it in the sandbox or not at all.
func (s *MarshalService) runOwnerCheck(ctx context.Context, runID string, t marshal.Task, command, commit string) (string, string) {
	cancel := context.CancelFunc(func() {})
	if ownerCheckTimeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, ownerCheckTimeout)
	}
	defer cancel()
	if t.Mode == marshal.Governed {
		if s.GovernedCheck == nil {
			return marshal.OwnerCheckNotRun, "the governed check runner is unavailable"
		}
		ctx = driver.WithCheckRunner(ctx, func(ctx context.Context, dir, command string) marshal.CommandRecord {
			return s.GovernedCheck(ctx, runID, t.PlanTaskID, t.Worker, dir, command)
		})
	}
	ctx = s.withTaskDependencies(ctx, runID, t)
	record := driver.RunCheck(s.timeChecks(ctx, "task"), s.Repository, commit, command, ownerCheckTimeout)
	record.Command = command
	if (record.Cut == "" || record.Cut == marshal.CheckCutChangedSource) && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		record.Cut = marshal.CheckCutTimedOut
	}
	return classifyCheck(record, ownerCheckTimeout)
}

// handInCheckOutcome reads how the task's checks ended from the runs the
// driver already made at hand-in (the observed records), never from a second
// run. A check that failed comes first, whatever else could not run: a check
// that could not run must never hide it. Then one whose result does not count,
// one that could not run, skipped tests; all passing is a pass.
func handInCheckOutcome(t marshal.Task, handin marshal.HandIn, skipped bool) (command, state, line string) {
	if len(t.Checks) == 0 {
		return "", "", ""
	}
	command = t.Checks[len(t.Checks)-1].Command
	if skipped {
		return command, marshal.OwnerCheckNotRun, marshal.CheckOmittedByOwner
	}
	type outcome struct{ command, state, line string }
	var uncounted, notRun, skippedTests outcome
	for _, c := range t.Checks {
		var record *marshal.CommandRecord
		for i := len(handin.RuntimeObserved) - 1; i >= 0; i-- {
			if handin.RuntimeObserved[i].Command == c.Command {
				record = &handin.RuntimeObserved[i]
				break
			}
		}
		if record == nil {
			if uncounted.state == "" {
				uncounted = outcome{c.Command, marshal.OwnerCheckNotRun, "it did not run on this result"}
			}
			continue
		}
		state, line = classifyCheck(*record, driver.DefaultCheckTimeout)
		if state == marshal.OwnerCheckFailed {
			return c.Command, state, line
		}
		if state != marshal.OwnerCheckNotRun {
			continue
		}
		into := &uncounted
		if line == marshal.CheckSkippedReason {
			into = &skippedTests
		} else if record.CheckDidNotRun() {
			into = &notRun
		}
		if into.state == "" {
			*into = outcome{c.Command, state, line}
		}
	}
	for _, o := range []outcome{uncounted, notRun, skippedTests} {
		if o.state != "" {
			return o.command, o.state, o.line
		}
	}
	return command, marshal.OwnerCheckPassed, ""
}

// classifyCheck turns one check run into the state and the line every surface
// shows. A zero exit can still report a skip. A check cut off (the
// record says so as a structured reason, never by its output text) or whose
// command was not found did not run; the rest that exit non-zero failed.
func classifyCheck(record marshal.CommandRecord, limit time.Duration) (string, string) {
	if record.CheckSkipped() {
		return marshal.OwnerCheckNotRun, marshal.CheckSkippedReason
	}
	if record.ExitCode == 0 {
		return marshal.OwnerCheckPassed, ""
	}
	switch record.Cut {
	case marshal.CheckCutTimedOut:
		if limit > 0 {
			return marshal.OwnerCheckNotRun, "check timed out after " + strconv.Itoa(int(limit/time.Minute)) + " min"
		}
		return marshal.OwnerCheckNotRun, "check timed out"
	case marshal.CheckCutOutputTooLarge:
		return marshal.OwnerCheckNotRun, marshal.CheckOutputTooLargeReason + " (stopped at " + strconv.Itoa(driver.CheckOutputLimit>>10) + " KB)"
	case marshal.CheckCutChangedSource:
		// The run overwrote the exit code: it may have exited 0, so it is not
		// reported as a failure of the code.
		return marshal.OwnerCheckNotRun, marshal.CheckChangedSourceReason
	}
	if record.ExitCode == checkNotACommand {
		if word := checkFirstWord(record.Command); checkWordNotOnPath(word) {
			return marshal.OwnerCheckNotRun, "'" + word + "' is not a command — give the check as a shell command"
		}
		// Inside a script, or after `cd x && tool`: not the first word.
		return marshal.OwnerCheckNotRun, "a command in it was not found (exit 127)"
	}
	line := checkReasonLine(redactWorkerDiagnostic(record.Output))
	if record.CheckCouldNotRun() {
		if line == "" {
			line = "it could not run"
		}
		return marshal.OwnerCheckNotRun, line
	}
	if line == "" {
		line = "exit " + strconv.Itoa(record.ExitCode)
	}
	return marshal.OwnerCheckFailed, line
}

// checkNotRunLine says why a check that could not run at all did not, as
// "<command>: <reason>"; "" for any other record.
func checkNotRunLine(record marshal.CommandRecord) string {
	if !record.CheckDidNotRun() {
		return ""
	}
	_, reason := classifyCheck(record, driver.DefaultCheckTimeout)
	return manualBuildText(redactWorkerDiagnostic(record.Command), 200) + ": " + reason
}

// HandInCheckNotRun is "not run: <reason>" for check result i of h.
func HandInCheckNotRun(h marshal.HandIn, i int) string {
	record := h.RuntimeObserved[len(h.RuntimeObserved)-len(h.CheckResults)+i]
	_, reason := classifyCheck(record, driver.DefaultCheckTimeout)
	return marshal.OwnerCheckNotRun + ": " + reason
}

// handInChecksNotRun lists the hand-in's checks that could not run and why.
func handInChecksNotRun(h marshal.HandIn) []string {
	var out []string
	start := len(h.RuntimeObserved) - len(h.CheckResults)
	for i := range h.CheckResults {
		if h.CheckDidNotRun(i) {
			out = append(out, checkNotRunLine(h.RuntimeObserved[start+i]))
		}
	}
	return out
}

// checksNotRunText is one sentence for lines of checks that could not run.
func checksNotRunText(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return "Check not run: " + strings.TrimSuffix(strings.Join(lines, "; "), ".") + "."
}

// checkNotACommand is the exit code a shell gives for a command not found.
const checkNotACommand = 127

// checkFirstWord is the first word of a check command, past any leading
// VAR=value assignments.
func checkFirstWord(command string) string {
	for _, w := range strings.Fields(command) {
		if i := strings.IndexByte(w, '='); i > 0 && !strings.ContainsAny(w[:i], "/\"'") {
			continue
		}
		return redactWorkerDiagnostic(w)
	}
	return ""
}

// checkWordNotOnPath reports that the word itself is what is not a command: a
// plain word that is neither on PATH nor a shell builtin or keyword.
func checkWordNotOnPath(word string) bool {
	if word == "" || strings.ContainsAny(word, "/$`\"'(){}<>*?~\\") {
		return false
	}
	switch word {
	case "cd", "exec", "exit", "export", "set", "source", ".", "eval", "if", "for", "while", "case", "test", "[", "[[", "!", "{", "(", "command", "type", "read", "unset", "alias", "umask", "trap", "wait", "true", "false", ":", "echo", "printf", "pwd":
		return false
	}
	_, err := exec.LookPath(word)
	return err != nil
}

// finishOwnerCheck records the outcome under the run's writer lock, only for
// the same result commit and the same check: a task that was rebuilt, edited
// or merged meanwhile keeps what it has.
func (s *MarshalService) finishOwnerCheck(ctx context.Context, runID, taskID, command, commit, state, line string) {
	writer := s.runWriter(runID)
	// A long step may hold the writer: wait for it, a bounded while.
	var locked bool
	for deadline := time.Now().Add(ownerCheckWriterWait); !locked && ctx.Err() == nil && time.Now().Before(deadline); {
		locked = lockManualRun(ctx, writer, false) == nil
	}
	if !locked {
		return
	}
	defer writer.mu.Unlock()
	for attempt := 0; attempt < 5; attempt++ {
		run, rev, err := s.load(ctx, runID)
		if err != nil {
			return
		}
		i := taskIndex(run, taskID)
		if i < 0 {
			return
		}
		t := &run.Tasks[i]
		if t.ResultCommit != commit || t.OwnerCheckCommand != command || t.OwnerCheckCommit != commit || t.OwnerCheckState != marshal.OwnerCheckRunning {
			return
		}
		t.OwnerCheckState, t.OwnerCheckLine = state, strings.TrimSpace(line)
		if err := s.save(ctx, runID, run, rev); !errors.Is(err, model.ErrConflict) {
			return
		}
	}
}

// endCutOwnerChecks closes the checks that ran when the last Marshal ended.
// Only a start may call it: nothing of this process runs a check yet. The same
// check can then be given again.
func (s *MarshalService) endCutOwnerChecks(ctx context.Context, runID string, run marshal.Run, rev int64) (marshal.Run, int64, error) {
	cut := false
	for i := range run.Tasks {
		if t := &run.Tasks[i]; t.OwnerCheckState == marshal.OwnerCheckRunning {
			t.OwnerCheckState, t.OwnerCheckLine, cut = marshal.OwnerCheckNotRun, "interrupted by a restart of Marshal", true
		}
	}
	if !cut {
		return run, rev, nil
	}
	if err := s.save(ctx, runID, run, rev); err != nil {
		return run, rev, err
	}
	return s.load(ctx, runID)
}

func (s *MarshalService) withTaskDependencies(ctx context.Context, runID string, t marshal.Task) context.Context {
	if s.Worktrees == "" || t.Mode == marshal.Governed {
		return ctx
	}
	return driver.WithCheckWorktree(ctx, filepath.Join(s.Worktrees, taskArtifactID(runID, t)))
}
