// Package driver launches a Marshal task on a worker agent without a
// terminal and assembles the hand-in from what the runtime itself observes.
//
// The split between what the runtime observed and what the worker reported
// is the point of the package. A worker's account of its own work is a claim;
// the diff, the files touched and the re-run checks come from git and from
// commands MARSHAL ran, so a hand-in stays trustworthy even when the worker's
// stream is wrong or hostile.
package driver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerterminal"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// maxOutput bounds each captured output. A worker or a check can print
// without limit; the hand-in keeps enough to read and states the truncation.
const maxOutput = 64 << 10

// maxStream bounds how much of a worker's JSON stream is kept for parsing
// its reported actions.
const maxStream = 8 << 20

// maxGitOutput bounds one git command's output, such as the hand-in diff.
const maxGitOutput = 16 << 20

// ErrInvalidRequest reports a request that cannot be dispatched.
var ErrInvalidRequest = errors.New("invalid driver request")

// ErrHandInTooLarge reports a change too large to hand in as evidence.
var ErrHandInTooLarge = errors.New("hand-in too large")

// Request is one task dispatched to one worker in one worktree.
type Request struct {
	RunID string
	Task  marshal.Task
	// Worktree is the task's git worktree; the worker runs there and nowhere else.
	Worktree string
	// Replay seeds the separate worktree allocated by a governed runner.
	Replay *worktree.Replay
	// Brief is the instruction the worker receives.
	Brief string
	// WorkerTestCommand is the project's approved test command prefix for this worker.
	WorkerTestCommand                   string
	Repository                          string
	WorkerAllowCommands, WorkerReadDirs []string
	CheckScripts                        []string
	RecordActivity                      func(string) `json:"-"`
	// Model selects the worker's model; empty leaves the CLI's default.
	Model      string
	SkipChecks bool
	// Manual enables default-edition Manual worker behavior.
	Manual bool
}

func (r Request) validate() error {
	switch {
	case strings.TrimSpace(r.Task.PlanTaskID) == "":
		return fmt.Errorf("%w: task has no id", ErrInvalidRequest)
	case strings.TrimSpace(r.Task.BaseCommit) == "":
		return fmt.Errorf("%w: task %s has no base commit", ErrInvalidRequest, r.Task.PlanTaskID)
	case strings.TrimSpace(r.Worktree) == "":
		return fmt.Errorf("%w: task %s has no worktree", ErrInvalidRequest, r.Task.PlanTaskID)
	case strings.TrimSpace(r.Brief) == "":
		return fmt.Errorf("%w: task %s has no brief", ErrInvalidRequest, r.Task.PlanTaskID)
	}
	return nil
}

// Handle is a launched task. It is owned by the driver that returned it.
type Handle struct {
	req    Request
	cancel context.CancelFunc
	done   chan struct{}

	// Set before done is closed and read only after it.
	observed        marshal.CommandRecord
	rawOutput       string
	signInErr       error
	reported        []marshal.CommandRecord
	claims          []string
	denials         []string
	runtimeObserved []marshal.CommandRecord
	limits          []model.Limit
	runErr          error
	testRulesErr    error
	// receipt is set when a supervised launch recorded this worker.
	receipt *LaunchReceipt
	// unheld is set when a supervised launch's worker never reached a
	// startup barrier, so it ran without a launch key or slot.
	unheld bool
}

func (h *Handle) Worktree() string { return h.req.Worktree }

// Request returns the original request for this handle.
func (h *Handle) Request() Request {
	return h.req
}

// NewHandle creates a handle for a given request.
func NewHandle(req Request) *Handle {
	return &Handle{req: req, done: make(chan struct{})}
}

// SetObserved records the runtime-observed command record on the handle.
func (h *Handle) SetObserved(rec marshal.CommandRecord) {
	h.observed = rec
}

// SetRunErr records the execution error on the handle.
func (h *Handle) SetRunErr(err error) {
	h.runErr = err
}

// SetCancel binds the cancellation function to the handle.
func (h *Handle) SetCancel(cancel context.CancelFunc) {
	h.cancel = cancel
}

// Complete marks the handle as done by closing its done channel.
func (h *Handle) Complete() {
	select {
	case <-h.done:
	default:
		close(h.done)
	}
}

// Done returns the channel that closes when the handle finishes.
func (h *Handle) Done() <-chan struct{} {
	return h.done
}

// Outcome exposes only a completed driver's observation. Closing done orders
// these reads after process cleanup and output collection.
func (h *Handle) Outcome() (marshal.CommandRecord, error, bool) {
	select {
	case <-h.done:
		return h.observed, h.runErr, true
	default:
		return marshal.CommandRecord{}, nil, false
	}
}

// RawOutput is the finished worker's output as the CLI wrote it, for
// detectors only. It is never stored or shown: Outcome has the masked text.
func (h *Handle) RawOutput() (string, bool) {
	select {
	case <-h.done:
		if h.rawOutput == "" {
			return h.observed.Output, true
		}
		return h.rawOutput, true
	default:
		return "", false
	}
}

// Driver runs tasks on one kind of worker.
type Driver interface {
	Mode() marshal.WorkerMode
	// Launch starts the task and returns at once.
	Launch(ctx context.Context, req Request) (*Handle, error)
	// Wait blocks until the worker exits, then assembles the hand-in.
	// Cancelling ctx cancels the worker.
	Wait(ctx context.Context, h *Handle) (marshal.HandIn, error)
	// Cancel stops the worker. The worktree and anything the worker wrote
	// stay in place, so the task can be inspected or resumed.
	Cancel(h *Handle) error
}

// identity names who produced a hand-in.
type identity struct {
	worker   string
	provider string
	model    string
	mode     marshal.WorkerMode
}

// wait blocks on the handle and cancels the worker if ctx ends first.
func wait(ctx context.Context, h *Handle) error {
	select {
	case <-h.done:
		// The worker may have exited because its launch context ended.
		return ctx.Err()
	case <-ctx.Done():
		h.cancel()
		<-h.done
		return ctx.Err()
	}
}

// assemble builds the hand-in from git and from checks the runtime re-runs.
// Nothing in it is taken from the worker except the reported actions, which
// are kept apart and never count as acceptance evidence.
func assemble(ctx context.Context, req Request, id identity, observed, reported []marshal.CommandRecord, checkTimeout time.Duration) (marshal.HandIn, error) {
	wt := req.Worktree
	declared := req.Task.Files
	if req.Task.OpenScope {
		// Files is then a record of top-level names, not a claim on paths.
		declared = nil
	}
	result, skipped, err := recordResultSkipping(ctx, wt, req.Task.PlanTaskID, req.Task.Title, declared)
	if err != nil {
		// The worker has finished: running it again cannot record its work.
		return marshal.HandIn{}, execution.HandInNotRecorded(err)
	}
	tree, err := git(ctx, wt, "rev-parse", result+"^{tree}")
	if err != nil {
		return marshal.HandIn{}, err
	}
	tree = strings.TrimSpace(tree)
	var limits []model.Limit
	diff, err := git(ctx, wt, "diff", "--no-ext-diff", "--no-textconv", req.Task.BaseCommit, result)
	if limit, ok := model.LimitOf(err); ok && errors.Is(err, ErrHandInTooLarge) {
		// A change too large to carry inline is handed in by reference: the
		// verified base and result commits stay the evidence, the changed
		// paths are enumerated separately below and scope is still checked
		// against every one of them. The diff is never cut short.
		diff, err = "", nil
		limit.Kind = "git_diff"
		limit.Subject = "diff of the hand-in"
		limit.EvidenceRef = "result:" + result
		limit.Action = "Read the change one file at a time: git diff " + req.Task.BaseCommit + " " + result + " -- <path>, for each path the hand-in lists."
		limits = append(limits, limit)
	}
	if err != nil {
		return marshal.HandIn{}, err
	}
	// -z: without it Git quotes a name with non-ASCII bytes ("a/m\303\263dulo.py"),
	// which is not a path at the result and would skip every check of it.
	names, err := git(ctx, wt, "diff", "--no-ext-diff", "--no-textconv", "--name-only", "-z", req.Task.BaseCommit, result)
	if limit, ok := model.LimitOf(err); ok {
		limit.Kind = "git_paths"
		limit.Subject = "list of changed paths"
		limit.Action = "Split the task so each part changes fewer files, then approve the amended plan."
		err = model.NewLimitError(err, limit)
	}
	if err != nil {
		return marshal.HandIn{}, err
	}
	if checkTimeout <= 0 {
		checkTimeout = DefaultCheckTimeout
	}
	var checks []marshal.CheckResult
	approvedChecks := req.Task.Checks
	if req.SkipChecks {
		approvedChecks = nil
	}
	for _, c := range approvedChecks {
		record := runCheck(ctx, wt, result, c.Command, checkTimeout)
		observed = append(observed, record)
		checks = append(checks, marshal.CheckResult{
			Command:      c.Command,
			Criteria:     append([]string(nil), c.Criteria...),
			Passed:       record.ExitCode == 0,
			ResultCommit: result,
			TreeDigest:   tree,
		})
	}
	return marshal.HandIn{
		SkippedBuildOutputs: skipped,
		TreeDigest:          tree,
		BaseCommit:          req.Task.BaseCommit,
		ResultCommit:        result,
		Diff:                diff,
		FilesTouched:        nulPaths(names),
		Worker:              id.worker,
		Provider:            id.provider,
		Model:               id.model,
		Mode:                id.mode,
		RuntimeObserved:     observed,
		WorkerReported:      reported,
		CheckResults:        checks,
		Limits:              limits,
	}, nil
}

// handInSubject is the plain commit subject that lands in the owner's git
// history: the task and its title, no run or lane identifiers.
func handInSubject(taskID, title string) string {
	title = strings.TrimSpace(strings.SplitN(title, "\n", 2)[0])
	if title == "" || title == taskID {
		title = "work handed in"
	}
	subject := taskID + ": " + title
	if r := []rune(subject); len(r) > 72 {
		subject = strings.TrimSpace(string(r[:71])) + "…"
	}
	return subject
}

// recordResult commits whatever the worker left in the worktree and returns
// the result commit. The commit uses the repository's own identity: a
// runtime that invented an author would falsify who made the change.
//
// A compiled executable a build left untracked (outside the task's own files)
// is not the owner's work: it is deleted from the worktree before recording,
// so it is neither committed nor left to make the worktree differ from the
// recorded result. The deleted paths are returned.
func recordResult(ctx context.Context, wt, taskID, title string) (string, error) {
	head, _, err := recordResultSkipping(ctx, wt, taskID, title, nil)
	return head, err
}

func recordResultSkipping(ctx context.Context, wt, taskID, title string, declared []string) (string, []string, error) {
	lockPath, err := git(ctx, wt, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
	if err != nil {
		return "", nil, err
	}
	lockPath = strings.TrimRight(lockPath, "\n")
	var lockDeadline time.Time
	if err := waitForIndexLock(ctx, lockPath, &lockDeadline); err != nil {
		return "", nil, err
	}
	if err := worktree.CheckHandInConflicts(ctx, wt); err != nil {
		return "", nil, err
	}
	var skipped []string
	if untracked, err := git(ctx, wt, "ls-files", "--others", "--exclude-standard", "-z"); err == nil {
		skipped = worktree.BuildOutputs(wt, nulPaths(untracked), declared)
		skipped = worktree.RemoveBuildOutputs(wt, skipped)
	}
	status, err := git(ctx, wt, "status", "--porcelain=v1", "--untracked-files=normal")
	if err != nil {
		return "", nil, err
	}
	if strings.TrimSpace(status) != "" || worktree.PendingMergeHead(ctx, wt) != "" {
		for _, key := range []string{"user.name", "user.email"} {
			if value, err := git(ctx, wt, "config", "--get", key); err != nil || strings.TrimSpace(value) == "" {
				return "", nil, fmt.Errorf("recording the hand-in needs git %s; configure it in the repository or git configuration", key)
			}
		}
		for attempt := 0; ; attempt++ {
			_, err := git(ctx, wt, "add", "-A")
			if err == nil {
				break
			}
			if attempt > 0 || !strings.Contains(err.Error(), "index.lock': File exists") {
				return "", nil, err
			}
			if err := waitForIndexLock(ctx, lockPath, &lockDeadline); err != nil {
				return "", nil, err
			}
		}
		if _, err := git(ctx, wt, "commit", "--no-verify", "-m", handInSubject(taskID, title)); err != nil {
			return "", nil, err
		}
	}
	head, err := git(ctx, wt, "rev-parse", "HEAD")
	return strings.TrimSpace(head), skipped, err
}

var (
	indexLockPollInterval = 2 * time.Second
	indexLockWaitLimit    = 45 * time.Second
	indexLockStaleAge     = 30 * time.Second
)

// SetIndexLockTimingForTest overrides the timing for a non-parallel test.
// The returned function restores the previous timing.
func SetIndexLockTimingForTest(pollInterval, waitLimit, staleAge time.Duration) func() {
	previousPoll, previousWait, previousAge := indexLockPollInterval, indexLockWaitLimit, indexLockStaleAge
	indexLockPollInterval, indexLockWaitLimit, indexLockStaleAge = pollInterval, waitLimit, staleAge
	return func() {
		indexLockPollInterval, indexLockWaitLimit, indexLockStaleAge = previousPoll, previousWait, previousAge
	}
}

var indexLockNow = time.Now

var indexLockSleep = func(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Both waits share a deadline that starts when a lock first blocks recording.
// At the deadline, let Git attempt staging and report its usual error if needed.
func waitForIndexLock(ctx context.Context, path string, deadline *time.Time) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := indexLockNow()
		ready, err := removeStaleIndexLock(path, now)
		if ready || err != nil {
			return err
		}
		if deadline.IsZero() {
			*deadline = now.Add(indexLockWaitLimit)
		}
		remaining := deadline.Sub(now)
		if remaining <= 0 {
			return nil
		}
		if err := indexLockSleep(ctx, min(indexLockPollInterval, remaining)); err != nil {
			return err
		}
	}
}

// removeStaleIndexLock reports whether the index is unlocked after inspection.
func removeStaleIndexLock(path string, now time.Time) (bool, error) {
	stale := func(info os.FileInfo) bool {
		return info.Mode().IsRegular() && info.Size() == 0 && now.Sub(info.ModTime()) > indexLockStaleAge
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, errors.New("could not inspect the Git index lock")
	}
	if !stale(info) {
		return false, nil
	}
	// A Git process or the owner may have released and replaced it since the first check.
	current, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, errors.New("could not inspect the Git index lock")
	}
	if !os.SameFile(info, current) || !stale(current) {
		return false, nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, errors.New("could not remove the stale Git index lock")
	}
	return true, nil
}

// CheckOutputLimit is the most output of a check that is kept.
const CheckOutputLimit = maxOutput

// ShellArgs are the arguments that run a check command with /bin/sh: the
// command is the shell's own script, run as given, with Python told not to
// write bytecode into the tested tree.
func ShellArgs(command string) []string {
	return []string{"-c", "PYTHONDONTWRITEBYTECODE=1; export PYTHONDONTWRITEBYTECODE\n" + command}
}

// CheckRunner receives the detached checkout and approved command. Runtime
// composition supplies a sandboxed runner; native sessions retain their runner.
type CheckRunner func(context.Context, string, string) marshal.CommandRecord
type checkRunnerKey struct{}
type checkRunnerBinding struct{ run CheckRunner }

func WithCheckRunner(ctx context.Context, run CheckRunner) context.Context {
	return context.WithValue(ctx, checkRunnerKey{}, checkRunnerBinding{run})
}

// CheckTiming is how long the command of one check ran, without preparing its
// checkout. For a governed check it includes preparing the sandbox.
type CheckTiming struct {
	Command string
	Ran     time.Duration
	// ExitZero is the command's own exit. It does not say that the check
	// passed: a command can skip its tests or change the source.
	ExitZero bool
	// Cut is why the check was cut off (marshal.CheckCut...), if it was.
	Cut string
}

type checkTimingKey struct{}

// WithCheckTiming makes observe receive the timing of every check that ran
// under ctx. A check that could not run or was stopped has none.
func WithCheckTiming(ctx context.Context, observe func(CheckTiming)) context.Context {
	return context.WithValue(ctx, checkTimingKey{}, observe)
}

// reportCheckTiming is called with the command's own result, before anything
// else is read into it.
func reportCheckTiming(ctx context.Context, record marshal.CommandRecord, ran time.Duration) {
	observe, _ := ctx.Value(checkTimingKey{}).(func(CheckTiming))
	if observe == nil || record.Cut == "" && (ctx.Err() != nil || record.CheckCouldNotRun()) {
		return
	}
	observe(CheckTiming{Command: record.Command, Ran: ran, ExitZero: record.ExitCode == 0 && record.Cut == "", Cut: record.Cut})
}

// runCheck runs one approved check against the result commit and records it.
//
// Each check gets its own clean, detached checkout of the result, removed
// afterwards. Running in the task worktree would let one check change what
// the next one sees while both results still claim the same commit.
func RunCheck(ctx context.Context, wt, result, command string, timeout time.Duration) marshal.CommandRecord {
	return runCheck(ctx, wt, result, command, timeout)
}

func runCheck(ctx context.Context, wt, result, command string, timeout time.Duration) (record marshal.CommandRecord) {
	defer func() {
		record.Stderr = redaction.Diagnostic(record.Stderr)
		if record.ExitCode != 0 {
			record.Output = redaction.Diagnostic(record.Output)
		} else {
			record.Output = redaction.RedactBoardLinks(record.Output)
		}
	}()

	binding, governed := ctx.Value(checkRunnerKey{}).(checkRunnerBinding)
	if governed && binding.run == nil {
		return marshal.CommandRecord{Command: command, ExitCode: -1, Output: "governed check sandbox runner unavailable"}
	}
	dir, err := os.MkdirTemp("", "marshal-check-")
	if err != nil {
		return marshal.CommandRecord{Command: command, ExitCode: -1, Output: "prepare check checkout: " + err.Error()}
	}
	defer os.RemoveAll(dir)
	checkout := filepath.Join(dir, "tree")
	if err := ctx.Err(); err != nil {
		return marshal.CommandRecord{Command: command, ExitCode: -1, Output: "prepare check checkout: " + err.Error()}
	}
	// Never killed halfway: Git would leave an entry it calls locked, which
	// neither a removal nor a later prune takes out of the repository.
	if err := hostgit.AwaitRegistrations(ctx, func() error {
		_, err := git(context.WithoutCancel(ctx), wt, "worktree", "add", "--detach", checkout, result)
		return err
	}); err != nil {
		return marshal.CommandRecord{Command: command, ExitCode: -1, Output: "prepare check checkout: " + err.Error()}
	}
	defer func() { _, _ = git(context.WithoutCancel(ctx), wt, "worktree", "remove", "--force", checkout) }()
	if err := ctx.Err(); err != nil {
		return marshal.CommandRecord{Command: command, ExitCode: -1, Output: "prepare check checkout: " + err.Error()}
	}

	defer func() {
		// Files the repository ignores, and untracked interpreter or tool
		// caches, are by-products of running the check (`python3 -m
		// unittest` writes __pycache__), not a change to the tested source.
		// Every tracked change and every other untracked file still is.
		status, err := git(context.WithoutCancel(ctx), checkout, "status", "--porcelain=v1", "--untracked-files=all")
		head, headErr := git(context.WithoutCancel(ctx), checkout, "rev-parse", "HEAD")
		if err != nil || headErr != nil || len(hostgit.SourceStatusChanges(status)) != 0 || strings.TrimSpace(head) != result {
			record.ExitCode = -1
			if record.Cut == "" {
				// A timeout or too-large cut keeps its own reason.
				record.Cut = marshal.CheckCutChangedSource
			}
			record.Output += "\ncheck changed tested source or its identity"
		}
	}()
	defer func() {
		// Say plainly why a check cut by the follow-up bound failed.
		if why := followUpStopped(ctx); why != "" {
			record.ExitCode = -1
			record.Output += "\n" + why
		}
	}()
	if governed {
		checkCtx, cancel := context.WithCancel(ctx)
		if timeout > 0 {
			checkCtx, cancel = context.WithTimeout(ctx, timeout)
		}
		defer cancel()
		started := time.Now()
		record := binding.run(checkCtx, checkout, command)
		ran := time.Since(started)
		timed := record
		timed.Command = command
		if timed.Cut == "" && errors.Is(checkCtx.Err(), context.DeadlineExceeded) {
			timed.Cut = marshal.CheckCutTimedOut
		}
		reportCheckTiming(ctx, timed, ran)
		return record
	}
	var reuse string
	if sandbox.HostExecutionPreferred() {
		reuse = reuseCheckDependencies(ctx, checkout, wt, cloneDependencies)
	}
	started := time.Now()
	process, err := worker.RunVerification(ctx, checkout, append([]string{"/bin/sh"}, ShellArgs(command)...), timeout, maxOutput)
	ran := time.Since(started)
	code := process.ExitCode
	if err != nil {
		code = -1
	}
	output := reuse + string(process.Stdout) + string(process.Stderr)
	if err != nil {
		output += "\ncheck failed: " + err.Error()
	}
	cut := ""
	switch {
	case process.TimedOut:
		cut = marshal.CheckCutTimedOut
	case process.OutputTruncated:
		cut = marshal.CheckCutOutputTooLarge
	}
	record = marshal.CommandRecord{Command: command, ExitCode: code, Output: output, Stderr: string(process.Stderr), Cut: cut}
	reportCheckTiming(ctx, record, ran)
	return record
}

// capBuffer keeps the first limit bytes written to it and counts the rest.
// Output is bounded while it is produced, so a process that prints without
// end cannot exhaust memory before it exits.
type capBuffer struct {
	limit   int
	buf     bytes.Buffer
	dropped int64
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(p) <= room {
			b.buf.Write(p)
		} else {
			b.buf.Write(p[:room])
			b.dropped += int64(len(p) - room)
		}
	} else {
		b.dropped += int64(len(p))
	}
	return len(p), nil
}

// Bytes returns what was kept.
func (b *capBuffer) Bytes() []byte { return b.buf.Bytes() }

// String returns what was kept without splitting a UTF-8 rune, and states how
// many bytes were dropped and how to inspect the full output.
func (b *capBuffer) String() string {
	if b.dropped == 0 {
		return b.buf.String()
	}
	kept, extra := trimIncompleteTrailingUTF8(b.buf.Bytes())
	return string(kept) + fmt.Sprintf("\n[truncated: %d bytes dropped; inspect the worker log or rerun the command for full output]", b.dropped+extra)
}

// git runs git in dir. Its output is bounded while it is produced; output
// past the limit is an error rather than a silently shortened diff, because
// a hand-in whose evidence was cut would misstate what the worker changed.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd, err := hostgit.Command(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	if args[0] == "add" {
		// Recording recognizes Git's lock collision by its diagnostic.
		cmd.Env = append(cmd.Env, "LC_ALL=C")
	}
	stdout := &capBuffer{limit: maxGitOutput}
	stderr := &capBuffer{limit: maxOutput}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	if stdout.dropped > 0 {
		err := fmt.Errorf("%w: git %s produced more than %d bytes", ErrHandInTooLarge, strings.Join(args, " "), maxGitOutput)
		return "", model.NewLimitError(err, model.Limit{Kind: "git_output", Subject: "git " + args[0], ActualBytes: int64(stdout.buf.Len()) + stdout.dropped, CapBytes: maxGitOutput})
	}
	return stdout.buf.String(), nil
}

// nulPaths splits a NUL-separated path listing, keeping each name as Git
// wrote it.
func nulPaths(s string) []string {
	var out []string
	for _, p := range strings.Split(s, "\x00") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// bound keeps a UTF-8-safe head of an output and states how much was kept and
// dropped, plus how to obtain the complete output.
func bound(s string) string {
	if len(s) <= maxOutput {
		return s
	}
	kept := trimValidUTF8Prefix(s, maxOutput)
	dropped := len(s) - len(kept)
	return kept + fmt.Sprintf("\n[truncated: %d of %d bytes kept, %d bytes dropped; inspect the worker log or rerun the command for full output]", len(kept), len(s), dropped)
}

func trimValidUTF8Prefix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 0 {
		return ""
	}
	end := maxBytes
	for back := 0; back < utf8.UTFMax && end > 0 && !utf8.RuneStart(s[end]); back++ {
		end--
	}
	if end < maxBytes {
		r, size := utf8.DecodeRuneInString(s[end:])
		if r != utf8.RuneError && end+size > maxBytes {
			return s[:end]
		}
	}
	return s[:maxBytes]
}

func trimIncompleteTrailingUTF8(b []byte) ([]byte, int64) {
	end := len(b)
	for back := 1; back < utf8.UTFMax && back <= end; back++ {
		start := end - back
		if utf8.RuneStart(b[start]) {
			if !utf8.FullRune(b[start:end]) {
				return b[:start], int64(back)
			}
			break
		}
	}
	return b, 0
}

// GovernedRunner runs one task through Process 05 in preserve-branch mode and
// returns the actions it recorded. The runtime wires it to the execution
// engine; the driver only needs the outcome.
type GovernedRunner func(ctx context.Context, req Request) ([]marshal.CommandRecord, error)

// Governed runs tasks through Process 05, where every action already passes
// MARSHAL policy. Its hand-in is assembled exactly like a native one.
type Governed struct {
	Check        func(context.Context, Request, string, string) marshal.CommandRecord
	Run          GovernedRunner
	Provider     string
	CheckTimeout time.Duration
	// Held lets a supervised launch hold the run's provider worker process
	// at its startup barrier until the launch receipt records it. It takes
	// effect only where this platform and edition have such a barrier.
	Held bool
}

func (Governed) Mode() marshal.WorkerMode { return marshal.Governed }

// Launch starts the governed run.
func (g Governed) Launch(ctx context.Context, req Request) (*Handle, error) {
	if err := req.validate(); err != nil {
		return nil, err
	}
	if g.Run == nil {
		return nil, fmt.Errorf("%w: governed driver has no runner", ErrInvalidRequest)
	}
	runCtx, cancel := context.WithCancel(ctx)
	h := &Handle{req: req, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(h.done)
		sink := &runtimeObservationSink{}
		h.reported, h.runErr = g.Run(context.WithValue(runCtx, runtimeObservationKey{}, sink), req)
		var observationErr error
		h.runtimeObserved, observationErr = sink.read()
		if sink.workerReply != "" {
			h.claims = []string{sink.workerReply}
		}
		h.runErr = errors.Join(h.runErr, observationErr)
		h.observed = marshal.CommandRecord{Command: "process05 " + req.Task.PlanTaskID}
		if h.runErr != nil {
			h.observed.ExitCode = 1
			h.observed.Output = bound(h.runErr.Error())
		}
		h.runErr = errors.Join(h.runErr, workerterminal.Completed(runCtx, h.observed.ExitCode))
	}()
	return h, nil
}

// Wait assembles the hand-in once the governed run ends.
func (g Governed) Wait(ctx context.Context, h *Handle) (marshal.HandIn, error) {
	if err := wait(ctx, h); err != nil {
		return marshal.HandIn{}, err
	}
	if h.runErr != nil {
		return marshal.HandIn{}, h.runErr
	}
	id := identity{worker: h.req.Task.Worker, provider: g.Provider, model: h.req.Model, mode: marshal.Governed}
	var checks CheckRunner
	if g.Check != nil {
		checks = func(ctx context.Context, dir, command string) marshal.CommandRecord {
			return g.Check(ctx, h.req, dir, command)
		}
	}
	observed := append([]marshal.CommandRecord{h.observed}, h.runtimeObserved...)
	if model, present, err := privateRuntimeObservedModel(h.req, g.Provider, h.runtimeObserved); err != nil {
		return marshal.HandIn{}, err
	} else if present {
		id.model = model
	}
	out, err := assemble(WithCheckRunner(ctx, checks), h.req, id, observed, h.reported, g.CheckTimeout)
	if err == nil && out.Unchanged() {
		out.Claims = h.claims
	}
	return out, err
}

// Cancel stops the governed run; the worktree is left as it is.
func (g Governed) Cancel(h *Handle) error {
	h.cancel()
	<-h.done
	return nil
}
