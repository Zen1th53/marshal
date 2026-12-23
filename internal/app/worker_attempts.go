package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

// workerAttemptPrefix starts every attempt ID. The ID is also the name of the
// attempt's record.
const workerAttemptPrefix = "ATTEMPT-"

func newWorkerAttemptID() (string, error) { return model.NewID(workerAttemptPrefix) }

type workerAttemptKey struct{}

// withWorkerAttemptID names the attempt that is launched with ctx.
func withWorkerAttemptID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, workerAttemptKey{}, id)
}

func workerAttemptID(ctx context.Context) string {
	id, _ := ctx.Value(workerAttemptKey{}).(string)
	return id
}

// WorkerAttemptPath is where the record of one worker attempt is kept.
func WorkerAttemptPath(root, attemptID string) (string, error) {
	name, ok := strings.CutPrefix(attemptID, workerAttemptPrefix)
	if !ok || name == "" || strings.ContainsAny(name, `/\.`) {
		return "", errors.New("invalid worker attempt identity")
	}
	path := filepath.Join(root, statepath.DirName, "worker-attempts", attemptID+".json")
	return path, statepath.CheckPath(root, path)
}

// SaveWorkerAttempt replaces the record of the attempt it names.
func SaveWorkerAttempt(root string, record NativeAgentRecord) error {
	path, err := WorkerAttemptPath(root, record.AttemptID)
	if err != nil {
		return err
	}
	record.Namespace, record.Project = statepath.DirName, projectid.PathHash(root)
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return writeNativeRecord(path, data)
}

// LoadWorkerAttempt reads one attempt record. A record of another project
// folder is refused: its process is not this project's to act on.
func LoadWorkerAttempt(root, attemptID string) (NativeAgentRecord, error) {
	path, err := WorkerAttemptPath(root, attemptID)
	if err != nil {
		return NativeAgentRecord{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return NativeAgentRecord{}, err
	}
	var record NativeAgentRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return NativeAgentRecord{}, fmt.Errorf("worker attempt %s: %w", attemptID, err)
	}
	if record.AttemptID != attemptID || record.Namespace != statepath.DirName || record.Project != projectid.PathHash(root) {
		return NativeAgentRecord{}, fmt.Errorf("worker attempt %s: identity mismatch", attemptID)
	}
	return record, nil
}

// WorkerAttempts lists the recorded workers of a project, the oldest first:
// every attempt record, and the pane records of tasks that an earlier version
// wrote. Records that cannot be read or verified are left out and named in the
// error; the others are still returned. A record says what was launched, not
// that it still runs: check its Supervisor before any action.
func WorkerAttempts(root string) ([]NativeAgentRecord, error) {
	var records []NativeAgentRecord
	var failures []error
	list := func(dir, prefix string, load func(name string) (NativeAgentRecord, error), keep func(NativeAgentRecord) bool) {
		path := filepath.Join(root, statepath.DirName, dir)
		if err := statepath.CheckPath(root, path); err != nil {
			failures = append(failures, err)
			return
		}
		entries, err := os.ReadDir(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, err)
		}
		for _, entry := range entries {
			name, isRecord := strings.CutSuffix(entry.Name(), ".json")
			if !isRecord || !strings.HasPrefix(name, prefix) {
				continue
			}
			record, err := load(name)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				failures = append(failures, err)
			} else if keep(record) {
				records = append(records, record)
			}
		}
	}
	list("worker-attempts", workerAttemptPrefix,
		func(id string) (NativeAgentRecord, error) { return LoadWorkerAttempt(root, id) },
		func(NativeAgentRecord) bool { return true })
	list("tmux-panes", "pane-",
		func(name string) (NativeAgentRecord, error) {
			record, err := LoadNativeAgentRecord(root, "%"+strings.TrimPrefix(name, "pane-"))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				err = fmt.Errorf("worker record %s: %w", name, err)
			}
			return record, err
		},
		func(r NativeAgentRecord) bool { return r.Role == "task" && r.AttemptID == "" })
	slices.SortStableFunc(records, func(a, b NativeAgentRecord) int { return a.StartedAt.Compare(b.StartedAt) })
	return records, errors.Join(failures...)
}

// workerEvidenceLimit is how much of the end of a worker's output is kept as
// evidence. All that was saved stays in the attempt's own files.
const workerEvidenceLimit = 256 << 10

// savedOutputGroup is the folder with the saved output of every worker of a
// task, or "" when the project has no state folder. The place and the names in
// it are those of driver.LastAttempt.
func savedOutputGroup(root, runID, taskID string) (string, error) {
	if runID == "" || taskID == "" || !filepath.IsAbs(root) {
		return "", nil
	}
	// The state folder is never created here: that is the project's own step.
	if info, err := os.Lstat(statepath.Path(root)); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", errors.New("the project's state folder is not a folder")
	}
	group := statepath.Path(root, workerOutputDir, workerOutputName(runID, taskID))
	return group, statepath.CheckPath(root, group)
}

// savedOutputs lists the attempts saved in group: the number of the newest
// one, and its folder when it was started at since or later.
func savedOutputs(group string, since time.Time) (number int, dir string, err error) {
	entries, err := os.ReadDir(group)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, "", err
	}
	for _, entry := range entries {
		text, rest, _ := strings.Cut(entry.Name(), "-")
		n, err := strconv.Atoi(text)
		if err != nil || n <= number || !entry.IsDir() {
			continue
		}
		number, dir = n, ""
		text, _, _ = strings.Cut(rest, "-")
		// Saved times are in whole milliseconds.
		if ms, err := strconv.ParseInt(text, 10, 64); err == nil && ms >= since.UnixMilli() {
			dir = filepath.Join(group, entry.Name())
		}
	}
	return number, dir, nil
}

// savedOutputBetween is the folder of the newest attempt in group that was
// started at from or later, and before to.
func savedOutputBetween(group string, from, to time.Time) (dir string, err error) {
	entries, err := os.ReadDir(group)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	newest := 0
	for _, entry := range entries {
		n, ms, ok := attemptStart(entry.Name())
		if ok && entry.IsDir() && n > newest && ms >= from.UnixMilli() && ms < to.UnixMilli() {
			newest, dir = n, filepath.Join(group, entry.Name())
		}
	}
	return dir, nil
}

// WorkerOutputFile is the file that holds the end of what the newest worker of
// a task printed since the given time, or "" when nothing was saved. It can be
// read while the worker runs. Secrets and e-mail addresses in it are masked; the
// paths of a native worker are as printed.
func WorkerOutputFile(root, runID, taskID string, since time.Time) string {
	group, err := savedOutputGroup(root, runID, taskID)
	if err != nil || group == "" {
		return ""
	}
	_, dir, err := savedOutputs(group, since)
	if err != nil || dir == "" {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	// Long output goes on in files named after their place in it.
	file, last := "", int64(-1)
	for _, entry := range entries {
		at, stdout := strings.CutPrefix(entry.Name(), "stdout.")
		offset, err := strconv.ParseInt(at, 10, 64)
		if stdout && err == nil && offset > last {
			file, last = filepath.Join(dir, entry.Name()), offset
		}
	}
	return file
}

// WorkerOutput is the end of what the newest worker of a task printed since the
// given time, at most limit bytes of its output and then its error output. The
// text is masked. It is "" when nothing was saved.
func WorkerOutput(root, runID, taskID string, since time.Time, limit int) (string, error) {
	group, err := savedOutputGroup(root, runID, taskID)
	if err != nil || group == "" {
		return "", err
	}
	_, dir, err := savedOutputs(group, since)
	if err != nil || dir == "" {
		return "", err
	}
	record, err := workerlog.Load(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return savedOutputText(record, limit), nil
}

func outputSize(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", max(1, n>>10))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// savedOutputText is the masked end of a saved output, at most limit bytes of
// it and then its error output.
func savedOutputText(record workerlog.Record, limit int) string {
	end := func(out workerlog.Output) string {
		kept, left := out.Head, false
		if len(out.Tail) > 0 {
			kept, left = out.Tail, true
			if out.TailOffset <= int64(len(out.Head)) {
				kept, left = append(slices.Clone(out.Head[:out.TailOffset]), out.Tail...), false
			}
		}
		// Masked with some text in front, so that a value which begins before
		// the cut is still recognised.
		if extra := len(kept) - limit - 16<<10; extra > 0 {
			kept, left = kept[extra:], true
		}
		text := maskWorkerOutput(string(kept))
		if len(text) > limit {
			text, left = text[len(text)-limit:], true
		}
		if left {
			if _, rest, ok := strings.Cut(text, "\n"); ok {
				text = rest
			}
			// Masking changes the length a little, so the size is about right.
			text = fmt.Sprintf("[The earlier output is left out here, about %s.]\n", outputSize(out.Written-int64(len(text)))) + text
		}
		return text
	}
	text := end(record.Stdout)
	if failure := end(record.Stderr); failure != "" {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += "Error output:\n" + failure
	}
	return text
}

func maskWorkerOutput(text string) string {
	return redaction.RedactAll(redaction.Private(text))
}

// saveAttempt writes the task's current record. A non-empty outcome replaces
// the one of the live view; the final write is the last one.
func (t *nativeTask) saveAttempt(n *NativeTransport, outcome string, final bool) error {
	t.attemptMu.Lock()
	defer t.attemptMu.Unlock()
	if t.attemptFinal {
		return nil
	}
	n.mu.Lock()
	record := t.view.Record
	n.mu.Unlock()
	if record.AttemptID == "" {
		return nil
	}
	if outcome != "" {
		record.Outcome = outcome
	}
	if err := SaveWorkerAttempt(t.options.Root, record); err != nil {
		return fmt.Errorf("record worker attempt: %w", err)
	}
	t.attemptFinal = final
	return nil
}

// dropAttempt removes the record of a launch that never started a process.
func (t *nativeTask) dropAttempt() error {
	t.attemptMu.Lock()
	defer t.attemptMu.Unlock()
	t.attemptFinal = true
	path, err := WorkerAttemptPath(t.options.Root, t.view.Record.AttemptID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

const savedResultEvent = "saved-"

// SavedResultNotice reports a notice of announceSavedResults.
func SavedResultNotice(entry store.NoticeOutboxEntry) bool {
	return entry.Category == TaskNoticeCategory && strings.Contains(entry.EventID, ":"+TaskNoticeWorkerExited+":"+savedResultEvent)
}

// announceSavedResults tells the owner about workers that had finished when
// Marshal stopped, before it recorded their result. The saved text is the
// worker's own claim: it is shown, and it changes neither the task nor what
// recovery does with it. Repeating it for the same worker records nothing.
func (s *MarshalService) announceSavedResults(ctx context.Context, runID string, run marshal.Run) {
	op := run.Operation
	var tasks []marshal.Task
	switch {
	case op == nil:
		for _, t := range run.Tasks {
			if t.State == marshal.Dispatched {
				tasks = append(tasks, t)
			}
		}
	case op.Kind == "launch" && op.Next != nil && op.LaunchBase != nil && op.LaunchBase.ProcessStarted:
		if i := taskIndex(*op.Next, op.TaskID); i >= 0 {
			tasks = append(tasks, op.Next.Tasks[i])
		}
	case op.Kind == "hand-in" && op.HandIn == nil && op.Event.Data["recording_retry"] != true:
		if i := taskIndex(run, op.TaskID); i >= 0 {
			tasks = append(tasks, run.Tasks[i])
		}
	}
	for _, t := range tasks {
		if s.dispatchLive(runID, t.PlanTaskID) {
			continue
		}
		launched := time.Time{}
		if op != nil && op.Kind == "launch" {
			launched = op.Event.At
		} else if launched = s.lastLaunch(ctx, runID, t.PlanTaskID); launched.IsZero() {
			continue
		}
		dir := filepath.Join(s.Worktrees, taskArtifactID(runID, t))
		saved, ok, err := driver.LastAttempt(driver.Request{Repository: s.Repository, RunID: runID, Task: t, Worktree: dir})
		if err != nil {
			if s.RecordActivity != nil {
				s.RecordActivity("Marshal could not read the saved result of the worker for task " + t.PlanTaskID + ".")
			}
			continue
		}
		// An older record belongs to an earlier launch. Saved times are in
		// whole milliseconds.
		if !ok || saved.Started.Before(launched.Truncate(time.Millisecond)) {
			continue
		}
		summary := ""
		switch {
		case saved.State == workerlog.Finished && saved.ExitCode != nil:
			summary = fmt.Sprintf("The worker for task %s had ended with exit code %d before Marshal recorded its result.", t.PlanTaskID, *saved.ExitCode)
		case saved.Ended:
			// The provider wrote its closing record. That its process has ended
			// too is not known, and the words claim no more.
			summary = fmt.Sprintf("The worker for task %s had finished its turn before Marshal recorded its result; its exit code is unknown.", t.PlanTaskID)
		default:
			continue // not proved to have finished
		}
		if reply := strings.Join(strings.Fields(saved.Reply), " "); reply != "" {
			summary += " Its last reply, not checked by Marshal: " + reply
		}
		s.announceTask(ctx, runID, t.PlanTaskID, slotAttempt(t), TaskNoticeWorkerExited, fmt.Sprintf("%s%d", savedResultEvent, saved.Started.UnixMilli()), summary, "")
	}
}

// announceOtherSavedResults covers the runs that need no other recovery at
// startup: their worker was running and nothing else was in progress.
func (s *MarshalService) announceOtherSavedResults(ctx context.Context, recovered []string) {
	runs, err := s.Store.MarshalRuns(ctx, s.ProjectID)
	if err != nil {
		return
	}
	for id, record := range runs {
		if record.Value.State != marshal.Closed && record.Value.Operation == nil && !slices.Contains(recovered, id) && !s.runWriter(id).isActive() {
			s.announceSavedResults(ctx, id, record.Value)
		}
	}
}

// lastLaunch is when the task's latest worker was launched, or zero when no
// launch is recorded.
func (s *MarshalService) lastLaunch(ctx context.Context, runID, taskID string) (at time.Time) {
	decisions, err := s.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		return at
	}
	for _, event := range decisions {
		if event.Type == events.EventTypeMarshalTaskDispatched && event.TaskID == taskID {
			at = event.At
		}
	}
	return at
}

// launchExited reports whether the launch receipt proves the worker's exit.
func (s *MarshalService) launchExited(key string) bool {
	if s.LaunchSupervisor == nil || key == "" {
		return false
	}
	disposition, err := s.LaunchSupervisor.Inspect(key)
	return err == nil && disposition == driver.LaunchExited
}
