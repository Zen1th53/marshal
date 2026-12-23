package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/artifact"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/workerlog"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// WorkerResult is a worker that has ended, with the hand-in that is its own.
// It is a fact of the past, never a sign of life.
type WorkerResult struct {
	RunID, TaskID string
	// Attempt is the number the task's hand-in is stored under. With it and
	// the run and task, the figures measured for this worker are found in its
	// own hand-in and in no other.
	Attempt                 int
	AttemptID               string
	Worker, Provider, Model string
	Started, Ended          time.Time
	// ResultCommit is empty until the hand-in is recorded.
	ResultCommit string
	// Read reports that the hand-in has passed review.
	Read bool
}

// workerResultsKept bounds the ended workers remembered: one for each task,
// the newest.
const workerResultsKept = 256

type workerResultKey struct{ runID, taskID string }

// endedWorker is the last worker of a task that ended in this process.
type endedWorker struct {
	*workerAttempt
	id uint64
	// Set once its hand-in is recorded.
	handIn       int
	resultCommit string
}

// keepResultLocked remembers a as its task's last worker, unless a later one
// was already launched.
func (g *workerBeatRegistry) keepResultLocked(id uint64, a *workerAttempt) {
	key := workerResultKey{a.RunID, a.TaskID}
	for other, b := range g.beats {
		if other > id && b.RunID == a.RunID && b.TaskID == a.TaskID {
			return
		}
	}
	if last := g.results[key]; last != nil && last.id > id {
		return
	}
	if g.results == nil {
		g.results = map[workerResultKey]*endedWorker{}
	}
	g.results[key] = &endedWorker{workerAttempt: a, id: id}
	if len(g.results) > workerResultsKept {
		oldest := key
		for k, r := range g.results {
			if r.id < g.results[oldest].id {
				oldest = k
			}
		}
		delete(g.results, oldest)
	}
}

// forgetWorkerResult drops the task's ended worker: a new one is being
// launched, and nothing of the earlier one may be shown as its own.
func (r *Runtime) forgetWorkerResult(runID, taskID string) {
	if r == nil {
		return
	}
	r.workerBeats.mu.Lock()
	delete(r.workerBeats.results, workerResultKey{runID, taskID})
	r.workerBeats.mu.Unlock()
}

// bindWorkerResult ties the task's ended worker to the hand-in just recorded.
func (r *Runtime) bindWorkerResult(runID, taskID string, attempt int, handin marshal.HandIn) {
	if r == nil {
		return
	}
	g := &r.workerBeats
	g.mu.Lock()
	defer g.mu.Unlock()
	last := g.results[workerResultKey{runID, taskID}]
	if last == nil || last.handIn != 0 || last.Worker != handin.Worker {
		return
	}
	last.handIn, last.resultCommit = attempt, handin.ResultCommit
	if handin.Model != "" {
		last.Model = handin.Model
	}
}

// WorkerResults lists the ended workers of run whose result still stands, in
// task order. A worker is listed from its exit until its task gets another
// attempt or is dropped, or the run closes. It covers the workers of this
// process; after a restart nothing is listed.
func (r *Runtime) WorkerResults(runID string, run marshal.Run) []WorkerResult {
	if r == nil || run.State == marshal.Closed {
		return nil
	}
	g := &r.workerBeats
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []WorkerResult
	for _, t := range run.Tasks {
		last := g.results[workerResultKey{runID, t.PlanTaskID}]
		if last == nil || last.Worker != t.Worker {
			continue
		}
		attempt := slotAttempt(t)
		switch t.State {
		case marshal.Dispatched:
			// A launch forgets the worker before it, so an unread exit of a
			// dispatched task is the exit of its current attempt.
			if last.handIn != 0 && last.handIn != attempt {
				continue
			}
		case marshal.HandedIn, marshal.Accepted, marshal.Merged:
			if last.handIn != attempt || last.resultCommit != t.ResultCommit {
				continue
			}
		default:
			continue
		}
		out = append(out, WorkerResult{
			RunID: runID, TaskID: t.PlanTaskID, Attempt: attempt, AttemptID: last.attemptID,
			Worker: last.Worker, Provider: marshal.WorkerProviderID(last.Worker), Model: last.Model,
			Started: last.Started, Ended: last.exitedAt, ResultCommit: last.resultCommit,
			Read: t.State == marshal.Accepted || t.State == marshal.Merged,
		})
	}
	return out
}

// savedResult reads what the worker of t's latest launch left on disk. ok is
// false when nothing was saved for that launch: an older record belongs to an
// earlier launch and is not used. Saved times are in whole milliseconds.
func (s *MarshalService) savedResult(runID string, t marshal.Task, launched time.Time) (saved driver.RecoveredAttempt, ok bool, err error) {
	if launched.IsZero() {
		return saved, false, nil
	}
	dir := filepath.Join(s.Worktrees, taskArtifactID(runID, t))
	saved, ok, err = driver.LastAttempt(driver.Request{Repository: s.Repository, RunID: runID, Task: t, Worktree: dir})
	if err != nil || !ok || saved.Started.Before(launched.Truncate(time.Millisecond)) {
		return driver.RecoveredAttempt{}, false, err
	}
	return saved, true, nil
}

// resultUsable reports whether a saved result proves a worker that ended by
// itself, successfully and at the end of its turn. An unknown exit is not
// success.
func resultUsable(saved driver.RecoveredAttempt) bool {
	return saved.State == workerlog.Finished && saved.ExitCode != nil && *saved.ExitCode == 0 && saved.Ended
}

// addSavedWords puts what the worker said into the hand-in of its work. These
// are the worker's claims, already masked; Marshal's own evidence is untouched.
func addSavedWords(handin *marshal.HandIn, saved driver.RecoveredAttempt) {
	if len(handin.WorkerReported) == 0 {
		handin.WorkerReported = saved.Reported
	}
	if len(handin.Claims) == 0 && saved.Reply != "" {
		handin.Claims = []string{saved.Reply}
	}
	if len(handin.PermissionDenials) == 0 {
		handin.PermissionDenials = saved.Denials
	}
	handin.Limits = append(slices.Clip(handin.Limits), saved.Limits...)
}

// savedWork collects the work of a worker that ended before Marshal stopped.
// It starts nothing: the hand-in is assembled from the kept checkout, and the
// approved checks run on it as on any other.
type savedWork struct{ saved driver.RecoveredAttempt }

func (savedWork) Mode() marshal.WorkerMode { return marshal.Native }

func (savedWork) Launch(context.Context, driver.Request) (*driver.Handle, error) {
	return nil, errors.New("a saved result starts no worker")
}

func (savedWork) Cancel(*driver.Handle) error { return nil }

func (w savedWork) Wait(ctx context.Context, h *driver.Handle) (marshal.HandIn, error) {
	out, err := driver.RecordKeptNativeWork(ctx, h.Request())
	if err != nil {
		return out, err
	}
	observed := []marshal.CommandRecord{{
		Command: w.saved.Provider + " (headless worker)", ExitCode: *w.saved.ExitCode,
		Output: "ended before Marshal stopped; its saved result is used",
	}}
	observed = append(observed, savedUsage(w.saved, h.Request())...)
	// The approved checks stay at the end of the observed records.
	out.RuntimeObserved = append(observed, out.RuntimeObserved...)
	addSavedWords(&out, w.saved)
	return out, nil
}

// savedUsage is the record of what the provider reported about saved work, as a
// worker that Marshal saw end leaves it.
func savedUsage(saved driver.RecoveredAttempt, req driver.Request) []marshal.CommandRecord {
	o := execution.ProviderObservation{Provider: saved.Provider, RunID: req.RunID, TaskID: req.Task.PlanTaskID, TimingBasis: "unknown", Usage: saved.Usage}
	if !saved.Usage.Reported || execution.ValidateProviderObservation(&o) != nil {
		return nil
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return nil
	}
	return []marshal.CommandRecord{{Command: execution.NativeWorkerObservationCommand, Output: string(raw) + execution.ProviderObservationRecordSuffix}}
}

// interruptedResultSaved reports whether op stopped while it collected a
// worker whose result is on disk, so that the result can be collected again.
// The Manual mode settles its own interrupted builds.
func (s *MarshalService) interruptedResultSaved(ctx context.Context, runID string, run marshal.Run, op *marshal.LifecycleOperation) bool {
	i := taskIndex(run, op.TaskID)
	if op.Kind != "hand-in" || op.HandIn != nil || op.Event.Data["recording_retry"] == true || i < 0 || !savedResultApplies(run, run.Tasks[i]) {
		return false
	}
	saved, ok, err := s.savedResult(runID, run.Tasks[i], s.lastLaunch(ctx, runID, op.TaskID))
	return err == nil && ok && resultUsable(saved)
}

func savedResultApplies(run marshal.Run, t marshal.Task) bool {
	return run.Settings.EffectiveWorkMode() != marshal.WorkModeManual && run.Pause == nil && run.CommandFence == "" &&
		t.State == marshal.Dispatched && t.Mode == marshal.Native && t.ImportedResult == nil &&
		t.QuarantinedRef == "" && !t.StaleProcessExitUnverified
}

// collectSavedResults hands in the work of every worker that had finished when
// Marshal stopped, instead of starting it again. It acts only when the run is
// resumed: opening a project runs no checks. A result it cannot collect is
// left to the ordinary recovery of a lost worker.
func (s *MarshalService) collectSavedResults(ctx context.Context, runID string, run marshal.Run, rev int64) (marshal.Run, int64, error) {
	if !authorizedResume(ctx) || run.Operation != nil {
		return run, rev, nil
	}
	for _, task := range run.Tasks {
		if !savedResultApplies(run, task) || s.dispatchLive(runID, task.PlanTaskID) {
			continue
		}
		saved, ok, err := s.savedResult(runID, task, s.lastLaunch(ctx, runID, task.PlanTaskID))
		if err != nil || !ok || !resultUsable(saved) {
			continue
		}
		if len(task.Checks) > 0 && s.RecordActivity != nil {
			s.RecordActivity("The checks of task " + task.PlanTaskID + " run now on the result its worker had saved. The run goes on after them.")
		}
		collected, err := s.collectSavedResult(ctx, runID, run, rev, task.PlanTaskID, saved)
		if ctx.Err() != nil {
			return run, rev, ctx.Err()
		}
		if err != nil && s.RecordActivity != nil {
			s.RecordActivity("Marshal could not use the saved result of the worker for task " + task.PlanTaskID + ": " + handInRecordingDiagnostic(err.Error()))
		}
		if run, rev, err = s.load(ctx, runID); err != nil {
			return run, rev, err
		}
		if i := taskIndex(run, task.PlanTaskID); collected && i >= 0 && run.Tasks[i].State == marshal.HandedIn && s.RecordActivity != nil {
			s.RecordActivity("The worker for task " + task.PlanTaskID + " had finished before Marshal stopped. Its saved result is used; it was not started again.")
		}
		if run.Operation != nil {
			break
		}
	}
	return run, rev, nil
}

func (s *MarshalService) collectSavedResult(ctx context.Context, runID string, run marshal.Run, rev int64, taskID string, saved driver.RecoveredAttempt) (bool, error) {
	run, rev, err := s.reconcileWorkerSlots(ctx, runID, run, rev, false)
	if err != nil {
		return false, err
	}
	t := &run.Tasks[taskIndex(run, taskID)]
	if j := run.SlotIndex(t.LaunchKey); j >= 0 && run.Slots[j].Active() {
		return false, nil // the exit is not proved
	}
	if _, err := s.admitLaunchBase(ctx, runID, run, *t, nil); err != nil {
		return false, nil // recovery handles a stale base
	}
	req, err := s.keptWorkRequest(ctx, runID, *t)
	if err != nil {
		return false, err
	}
	if key := t.LaunchKey; key != "" {
		if s.LaunchSupervisor != nil && !s.launchExited(key) {
			return false, nil
		}
		// The launch is over and its slot is free. Without the key the result
		// is matched by run, task, attempt, worker and base.
		t.LaunchKey = ""
		if err := s.save(ctx, runID, run, rev); err != nil {
			return false, err
		}
	}
	req.Task.LaunchKey = ""
	d := MarshalDispatch{Driver: savedWork{saved}, Handle: driver.NewHandle(req), TaskID: taskID, Started: s.clock()}
	_, err = s.collectHandIn(ctx, runID, d, false)
	return err == nil, err
}

// keptWorkRequest describes the checkout an exited worker left, once it is
// proved to be the task's own.
func (s *MarshalService) keptWorkRequest(ctx context.Context, runID string, t marshal.Task) (driver.Request, error) {
	if t.QuarantinedRef != "" || t.StaleProcessExitUnverified || !marshalCommitPattern.MatchString(t.BaseCommit) {
		return driver.Request{}, errors.New("the kept work cannot be recorded because its original base could not be verified")
	}
	kept, err := worktree.New(s.Repository, s.Worktrees).Inspect(ctx, filepath.Join(s.Worktrees, taskArtifactID(runID, t)))
	if err != nil || kept.Branch != t.Branch {
		return driver.Request{}, errors.New("Marshal could not verify the kept task checkout on its original branch")
	}
	if _, err := gitMarshal(ctx, kept.Path, "merge-base", "--is-ancestor", t.BaseCommit, kept.HEAD); err != nil {
		// A retained carry can still be merging the admitted base. Recording
		// its resolution is the commit that makes the base an ancestor.
		if worktree.PendingMergeHead(ctx, kept.Path) != t.BaseCommit {
			return driver.Request{}, errors.New("the kept task checkout no longer descends from the worker's original base")
		}
	}
	modelName, _ := t.WorkerModelEffort()
	return driver.Request{Repository: s.Repository, RunID: runID, Task: t, Worktree: kept.Path, Model: modelName, SkipChecks: t.HandInChecksOmitted}, nil
}

// addSavedWordsToRetry completes a hand-in that is recorded again from the kept
// checkout with what its worker said, when that was saved.
func (s *MarshalService) addSavedWordsToRetry(ctx context.Context, runID string, op *marshal.LifecycleOperation) {
	i := taskIndex(*op.Next, op.TaskID)
	if i < 0 || op.HandIn == nil {
		return
	}
	saved, ok, err := s.savedResult(runID, op.Next.Tasks[i], s.lastLaunch(ctx, runID, op.TaskID))
	if err != nil || !ok || saved.State != workerlog.Finished {
		return
	}
	addSavedWords(op.HandIn, saved)
	// A reply too long for a hand-in is left out and said so in its limits.
	_ = op.HandIn.RefuseOversizedClaims()
}

// saveGovernedOutput keeps what a governed worker printed next to the output
// of native workers, so that it can be read when the worker is gone. The text
// comes from the run's own evidence; it is masked before it is written and cut
// to the same limits.
func (r *Runtime) saveGovernedOutput(s *MarshalService, req driver.Request, started time.Time, out governedOutput) {
	if len(out.stdout) == 0 && len(out.stderr) == 0 {
		return
	}
	if err := writeGovernedOutput(req, started, out); err != nil && s.RecordActivity != nil {
		// The cause can name private paths, so only the effect is said.
		s.RecordActivity("Marshal could not save the output of the worker for task " + req.Task.PlanTaskID + ". Its result does not depend on it.")
	}
}

type governedOutput struct {
	stdout, stderr string
	// exitCode is nil when it is not known.
	exitCode *int
}

func writeGovernedOutput(req driver.Request, started time.Time, out governedOutput) error {
	group, err := savedOutputGroup(req.Repository, req.RunID, req.Task.PlanTaskID)
	if err != nil || group == "" {
		return err
	}
	if _, saved, err := savedOutputs(group, started); err != nil {
		return err
	} else if saved != "" {
		// Saved while the worker ran. A cause of a gap in it is not known here.
		record, err := workerlog.Load(saved)
		if err == nil && (record.State == workerlog.Torn || record.Stdout.Stopped || record.Stderr.Stopped) {
			err = errors.New("the output was not saved completely")
		}
		return err
	}
	log, err := createGovernedOutput(group, started, req.Task.Worker)
	if err != nil {
		return err
	}
	_, _ = log.Stdout().Write([]byte(maskWorkerOutput(out.stdout)))
	_, _ = log.Stderr().Write([]byte(maskWorkerOutput(out.stderr)))
	return endGovernedOutput(log, out.exitCode)
}

// createGovernedOutput starts the record of the task's next attempt.
func createGovernedOutput(group string, started time.Time, worker string) (*workerlog.Attempt, error) {
	number, _, err := savedOutputs(group, started)
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("%06d-%d-%s", number+1, started.UnixMilli(), marshal.WorkerProviderID(worker))
	return workerlog.Create(filepath.Join(group, name), workerlog.DefaultLimits())
}

// endGovernedOutput stores the exit code, or no result when it is not known.
func endGovernedOutput(log *workerlog.Attempt, exitCode *int) error {
	if exitCode == nil {
		return log.Close()
	}
	err := log.Finish(*exitCode)
	if errors.Is(err, workerlog.ErrNotStored) {
		_ = log.Close()
	}
	return err
}

const (
	// maskedTextWait is how long plain text waits for more of it. A value can
	// span several lines, and only the whole of it is recognised.
	maskedTextWait = 2 * time.Second
	maskedTextMax  = 64 << 10
	// maskedLineMax is the longest line that is kept, as for the final record.
	maskedLineMax = 1 << 20
	// maskedWaiting bounds the text that waits for the masking, which is
	// slower than a worker can print.
	maskedWaiting = 16 << 20
)

// governedRecorder saves what a governed worker prints while it runs. The text
// is masked before it reaches the disk. Recording never holds up, stops or
// fails the worker. A nil recorder records nothing. One without a group only
// feeds the viewers.
type governedRecorder struct {
	live *workerOutputLog

	group, worker string
	started       time.Time

	wake chan struct{}
	stop chan struct{}
	done chan struct{}

	mu             sync.Mutex
	stdout, stderr maskedText

	// log and failed belong to the goroutine that writes.
	log    *workerlog.Attempt
	failed bool
}

// recordGovernedWorker starts the record of the worker process that is about
// to start under ctx, when ctx belongs to a task of a run.
func (r *Runtime) recordGovernedWorker(ctx context.Context) *governedRecorder {
	h, ok := ctx.Value(workerBeatKey{}).(workerBeatHandle)
	if !ok || h.registry == nil || r == nil {
		return nil
	}
	h.registry.mu.Lock()
	attempt := h.attempt()
	var runID, taskID, worker string
	if attempt != nil {
		runID, taskID, worker = attempt.RunID, attempt.TaskID, attempt.Worker
	}
	h.registry.mu.Unlock()
	// What cannot be saved here is tried again, and reported, at the end of
	// the run (saveGovernedOutput).
	group, err := savedOutputGroup(r.layout.Root, runID, taskID)
	live := r.workerOutput(workerAttemptID(ctx), false)
	if (err != nil || group == "") && live == nil {
		return nil
	}
	g := &governedRecorder{live: live, group: group, worker: worker, started: time.Now(), wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	go g.run()
	return g
}

// write takes over a copy of the output.
func (g *governedRecorder) write(stream string, data []byte) {
	if g == nil || len(data) == 0 {
		return
	}
	g.mu.Lock()
	if stream == "stderr" {
		g.stderr.add(data)
	} else {
		g.stdout.add(data)
	}
	g.mu.Unlock()
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

// end writes the rest and closes the record. A nil exitCode is a worker whose
// end is not known, such as one that was stopped.
func (g *governedRecorder) end(exitCode *int) {
	if g == nil {
		return
	}
	close(g.stop)
	<-g.done
	g.save(true)
	if g.log != nil {
		_ = endGovernedOutput(g.log, exitCode)
	}
}

func (g *governedRecorder) run() {
	defer close(g.done)
	ticker := time.NewTicker(maskedTextWait / 2)
	defer ticker.Stop()
	for {
		select {
		case <-g.stop:
			return
		case <-g.wake:
		case <-ticker.C:
		}
		g.save(false)
	}
}

// save writes the text that can be masked by now. The record is created with
// the first text: a worker that printed nothing leaves none.
func (g *governedRecorder) save(last bool) {
	now := time.Now()
	g.mu.Lock()
	stdout, stderr := g.stdout.take(now, last), g.stderr.take(now, last)
	lost := g.stdout.lost + g.stderr.lost
	g.stdout.lost, g.stderr.lost = 0, 0
	g.mu.Unlock()
	g.live.skip(lost)
	if stdout == "" && stderr == "" {
		return
	}
	stdout, stderr = maskWorkerOutput(stdout), maskWorkerOutput(stderr)
	g.live.add(stdout)
	g.live.add(stderr)
	if g.group == "" || g.failed {
		return
	}
	if g.log == nil {
		log, err := createGovernedOutput(g.group, g.started, g.worker)
		if err != nil {
			g.failed = true
			return
		}
		g.log = log
	}
	if stdout != "" {
		_, _ = g.log.Stdout().Write([]byte(stdout))
	}
	if stderr != "" {
		_, _ = g.log.Stderr().Write([]byte(stderr))
	}
}

// maskedText is output that waits until the whole of what can hold one value
// is there.
type maskedText struct {
	text []byte
	at   time.Time
	// skip leaves out the rest of a line that is too long.
	skip bool
	// lost counts the lines that maskedTextLost stands for.
	lost uint64
}

const maskedTextLost = "[Some output is left out here: there was too much at once.]"

func (m *maskedText) add(data []byte) {
	m.at = time.Now()
	if m.skip {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			return
		}
		data, m.skip = data[i+1:], false
	}
	m.text = append(m.text, data...)
	line := len(m.text) - 1 - bytes.LastIndexByte(m.text, '\n')
	switch {
	case len(m.text) > maskedWaiting:
		// The mark of an earlier loss is no line of the worker.
		m.lost += uint64(bytes.Count(m.text, []byte{'\n'}))
		if bytes.HasPrefix(m.text, []byte(maskedTextLost)) {
			m.lost--
		}
		if line > 0 {
			m.lost++
		}
		m.text, m.skip = []byte(maskedTextLost+"\n"), line > 0
	case line > maskedLineMax:
		m.text, m.skip = append(m.text[:len(m.text)-line], "[A line is left out here: it was too long.]\n"...), true
	}
}

// take returns the text that can be masked now and forgets it. A line of JSON
// is complete in itself. Plain text is taken with what follows it, or when
// nothing followed for a while.
func (m *maskedText) take(now time.Time, last bool) string {
	whole := bytes.LastIndexByte(m.text, '\n') + 1
	end := 0
	switch {
	case last:
		end = len(m.text)
	case whole > maskedTextMax || now.Sub(m.at) >= maskedTextWait:
		end = whole
	default:
		for to := whole; to > 0; {
			from := bytes.LastIndexByte(m.text[:to-1], '\n') + 1
			if m.text[from] == '{' {
				end = to
				break
			}
			to = from
		}
	}
	text := string(m.text[:end])
	m.text = append(m.text[:0], m.text[end:]...)
	if len(m.text) == 0 {
		m.text = nil
	}
	return text
}

// artifactOutput reads the output a governed run stored as artifacts.
func (r *Runtime) artifactOutput(result RunResult) governedOutput {
	read := func(a model.Artifact) string {
		if state, err := artifact.Verify(r.layout.Artifacts, a); err != nil || state != artifact.PayloadVerified {
			return ""
		}
		data, err := os.ReadFile(a.Path)
		if err != nil {
			return ""
		}
		return string(data)
	}
	out := governedOutput{stdout: read(result.StdoutArtifact), exitCode: &result.ExitStatus}
	if result.StderrArtifact.ID != result.StdoutArtifact.ID {
		out.stderr = read(result.StderrArtifact)
	}
	return out
}

// evidenceOutput reads the output of the worker that ran the task since started
// from the evidence of the approved plan's execution. A failed worker leaves
// only its exit code there; what is known of its words is then the failure.
func (r *Runtime) evidenceOutput(ctx context.Context, run marshal.Run, taskID string, started time.Time) governedOutput {
	parts, err := r.process05Runs(ctx, run)
	if err != nil {
		return governedOutput{}
	}
	var out governedOutput
	latest := started
	for _, part := range parts {
		if _, mine := part.Tasks[taskID]; !mine {
			continue
		}
		// The list can leave out older history of a long execution.
		full, err := r.Execution().GetRun(ctx, part.RunID)
		if err != nil {
			continue
		}
		for _, ev := range full.EvidenceRecords {
			if ev.TaskID == taskID && ev.Status == execution.EvidenceValid && !ev.CreatedAt.Before(latest) {
				latest = ev.CreatedAt
				out = governedOutput{stdout: ev.StdoutSummary, stderr: ev.StderrSummary, exitCode: &ev.ExitCode}
			}
		}
		for _, ref := range full.Evidence {
			if ref.TaskID != taskID || ref.Status != execution.EvidenceInvalidated || ref.ProviderObservation == nil || ref.CapturedAt.Before(latest) {
				continue
			}
			for _, failure := range full.Failures {
				if failure.TaskID == taskID && !failure.Timestamp.Before(ref.CapturedAt) {
					latest = ref.CapturedAt
					out = governedOutput{stderr: failure.Reason + "\n"}
					if outcome := ref.ProviderObservation.ProcessOutcome; outcome != nil {
						out.exitCode = &outcome.ExitCode
					}
				}
			}
		}
	}
	return out
}
