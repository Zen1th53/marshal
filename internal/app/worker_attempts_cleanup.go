package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// Marshal keeps a record of every worker it launched and what the worker
// printed. It removes none of that by itself, whatever its age: the owner sees
// the list and chooses.

const (
	// workerAttemptsDir holds the attempt records: see WorkerAttemptPath.
	workerAttemptsDir = "worker-attempts"
	// workerOutputDir holds the saved output of workers, one folder per run
	// and task: see attemptGroup in internal/marshal/driver.
	workerOutputDir = "attempts"
)

var (
	workerOutputGroup   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	workerOutputAttempt = regexp.MustCompile(`^[0-9]{6,}-[0-9]+-[A-Za-z0-9_-]+$`)
	// asideFolder is a task folder whose checkout was cut off and that was
	// moved aside before any worker had it: see internal/worktree.
	asideFolder = regexp.MustCompile(`^TASK-.+\.interrupted-[0-9]+$`)
)

// ErrWorkerRecordsChanged means the records are no longer the ones the owner
// saw, or may no longer be removed. Nothing of that entry was removed.
var ErrWorkerRecordsChanged = errors.New("the old worker records changed meanwhile; look at the list again")

// OldWorkerRecords is one entry of the list the owner chooses from: what is
// left of the workers of one closed run.
type OldWorkerRecords struct {
	// RunID is empty for records that belong to no task of a known run.
	RunID string
	// Title is the first line of that run's goal, "" when it has none.
	Title string
	// Workers counts the launches, Bytes what removing the entry frees.
	Workers int
	Bytes   int64
	// Last is when the newest of them was last written.
	Last time.Time
	// Revision names exactly these files. RemoveOldWorkerRecords removes
	// nothing else.
	Revision string

	paths []string // inside the state folder, sorted
}

// OldWorkerRecords lists what can be removed, the oldest first. It leaves out
// everything that may still be needed: runs that are not closed, runs with a
// worker that runs or cannot be proved to have ended, and, while any run is
// open, records that belong to no known run.
func (r *Runtime) OldWorkerRecords(ctx context.Context) ([]OldWorkerRecords, error) {
	if r == nil || r.store == nil {
		return nil, errors.New("the project is not open")
	}
	root := r.layout.Root
	// First the files, then the runs: a run that starts in between is seen as
	// open.
	found, err := findWorkerRecords(root)
	if err != nil {
		return nil, fmt.Errorf("list old worker records: %w", err)
	}
	workers, damaged := WorkerAttempts(root)
	runs, err := r.store.MarshalRuns(ctx, r.ProjectID())
	if err != nil {
		return nil, fmt.Errorf("list old worker records: %w", err)
	}

	keep := map[string]bool{}
	taskRun := map[string]string{}
	open := false
	for id, run := range runs {
		if run.Value.State != marshal.Closed || run.Value.Operation != nil {
			keep[id], open = true, true
		}
		for _, task := range run.Value.Tasks {
			taskRun[workerOutputName(id, task.PlanTaskID)] = id
		}
	}
	recorded := map[string]time.Time{}
	for _, f := range found {
		if f.attempt != "" {
			recorded[f.attempt] = f.at
		}
	}
	readable := map[string]bool{}
	attemptRun := map[string]string{}
	for _, w := range workers {
		if w.AttemptID == "" {
			// An earlier version launched it and saved no output. Those records
			// often name no process, so only a worker that runs counts.
			if alive, err := processgroup.RunningReference(w.Supervisor); err == nil && alive {
				keep[w.RunID] = true
			}
			continue
		}
		readable[w.AttemptID] = true
		_, known := runs[w.RunID]
		if known {
			taskRun[workerOutputName(w.RunID, w.TaskID)] = w.RunID
			attemptRun[w.AttemptID] = w.RunID
		}
		if !workerEnded(w) && !computerStartedAfter(recorded[w.AttemptID]) {
			if known {
				keep[w.RunID] = true
			} else {
				open = true
			}
		}
	}
	// A damaged record may name a worker that runs, until the computer was
	// started again. It is then a record of no known run.
	unreadable := 0
	for id, at := range recorded {
		if !readable[id] {
			unreadable++
			open = open || !computerStartedAfter(at)
		}
	}
	// What else cannot be read, such as a record of an earlier version, may name
	// a worker that runs too.
	if all, ok := damaged.(interface{ Unwrap() []error }); ok && len(all.Unwrap()) > unreadable {
		open = true
	}

	entries := map[string]*OldWorkerRecords{}
	for _, f := range found {
		run := attemptRun[f.attempt]
		if f.aside {
			run = ""
			for id := range runs {
				// The name does not say where the run's part ends, so a run
				// that must keep its files decides.
				if strings.HasPrefix(filepath.Base(f.path), worktreeTaskID(id, "")) && !keep[run] && (keep[id] || len(id) > len(run)) {
					run = id
				}
			}
		} else if f.group != "" {
			run = taskRun[f.group]
		}
		if keep[run] || run == "" && open {
			continue
		}
		e := entries[run]
		if e == nil {
			e = &OldWorkerRecords{RunID: run}
			goal, _, _ := strings.Cut(strings.TrimSpace(runs[run].Value.GoalBinding), "\n")
			e.Title = strings.TrimSpace(goal)
			entries[run] = e
		}
		e.paths = append(e.paths, f.path)
		e.Bytes += f.bytes
		if f.group != "" || f.aside {
			e.Workers++
		}
		if f.at.After(e.Last) {
			e.Last = f.at
		}
	}
	list := make([]OldWorkerRecords, 0, len(entries))
	for _, e := range entries {
		// A worker without saved output has only its record.
		e.Workers = max(e.Workers, countAttemptRecords(e.paths))
		slices.Sort(e.paths)
		sum := sha256.Sum256(fmt.Appendf(nil, "%q %q %d", e.RunID, e.paths, e.Bytes))
		e.Revision = hex.EncodeToString(sum[:])
		list = append(list, *e)
	}
	slices.SortFunc(list, func(a, b OldWorkerRecords) int {
		if c := a.Last.Compare(b.Last); c != 0 {
			return c
		}
		return strings.Compare(a.RunID, b.RunID)
	})
	return list, nil
}

// RemoveOldWorkerRecords removes the entries the owner chose, named by their
// Revision, and returns how many bytes that freed. ctx must carry the owner's
// identity. An entry that is not in the present list any more is left alone and
// reported with ErrWorkerRecordsChanged; the others are still removed. Tasks,
// results, evidence and history of the runs stay as they are.
func (r *Runtime) RemoveOldWorkerRecords(ctx context.Context, revisions []string) (int64, error) {
	if _, err := r.decisionOwner(ctx); err != nil {
		return 0, err
	}
	// Another window could be launching a worker this one does not know.
	if err := r.requireLifecycleOwner(); err != nil {
		return 0, err
	}
	list, err := r.OldWorkerRecords(ctx)
	if err != nil {
		return 0, err
	}
	var freed int64
	var failures []error
	for _, revision := range slices.Compact(slices.Sorted(slices.Values(revisions))) {
		i := slices.IndexFunc(list, func(e OldWorkerRecords) bool { return e.Revision == revision })
		if i < 0 {
			failures = append(failures, ErrWorkerRecordsChanged)
			continue
		}
		var failed error
		for _, path := range list[i].paths {
			failed = errors.Join(failed, removeWorkerRecord(r.layout.Root, path))
		}
		if failed != nil {
			failures = append(failures, fmt.Errorf("remove old worker records: %w", failed))
			continue
		}
		freed += list[i].Bytes
	}
	return freed, errors.Join(failures...)
}

func removeWorkerRecord(root, rel string) error {
	path := statepath.Path(root, rel)
	if err := statepath.CheckPath(root, path); err != nil {
		return err
	}
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	if strings.HasPrefix(rel, workerOutputDir+string(filepath.Separator)) {
		// Fails while the task has other attempts, which then stay.
		_ = os.Remove(filepath.Dir(path))
	}
	return nil
}

// workerEnded reports whether the worker is proved to have ended. A record that
// names no process is no proof, unless Marshal itself wrote how it ended.
func workerEnded(w NativeAgentRecord) bool {
	if w.Supervisor.PID <= 0 || w.Supervisor.Start == "" {
		switch w.Outcome {
		case "exited", "completed", "failed", "unavailable", "stopped", "stopped by operator":
			return true
		}
		return false
	}
	alive, err := processgroup.RunningReference(w.Supervisor)
	return err == nil && !alive
}

// computerStartedAfter reports that the first program of this computer, or of
// this container, is younger than a record of that time: no worker it names runs.
func computerStartedAfter(at time.Time) bool {
	return !at.IsZero() && processgroup.StartedAfter(1, at)
}

type workerRecordFile struct {
	path    string // inside the state folder
	group   string // of saved output
	attempt string // of an attempt record
	aside   bool   // a checkout that was cut off and moved aside
	bytes   int64
	at      time.Time
}

// findWorkerRecords lists attempt records and saved outputs. Names that
// Marshal does not give are not its files, so they are never listed.
func findWorkerRecords(root string) ([]workerRecordFile, error) {
	var found []workerRecordFile
	read := func(rel string) ([]fs.DirEntry, error) {
		path := statepath.Path(root, rel)
		if err := statepath.CheckPath(root, path); err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return entries, err
	}
	records, err := read(workerAttemptsDir)
	if err != nil {
		return nil, err
	}
	for _, entry := range records {
		id, isRecord := strings.CutSuffix(entry.Name(), ".json")
		if !isRecord || !strings.HasPrefix(id, workerAttemptPrefix) || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		found = append(found, workerRecordFile{path: filepath.Join(workerAttemptsDir, entry.Name()), attempt: id, bytes: info.Size(), at: info.ModTime()})
	}
	measure := func(f *workerRecordFile) error {
		return filepath.WalkDir(statepath.Path(root, f.path), func(_ string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			info, err := entry.Info()
			if err == nil {
				f.bytes += info.Size()
			}
			return err
		})
	}
	for _, dir := range []string{"worktrees", "branches"} {
		folders, err := read(dir)
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			if !folder.IsDir() || !asideFolder.MatchString(folder.Name()) {
				continue
			}
			f := workerRecordFile{path: filepath.Join(dir, folder.Name()), aside: true}
			if info, err := folder.Info(); err == nil {
				f.at = info.ModTime()
			}
			if err := measure(&f); err != nil {
				return nil, err
			}
			found = append(found, f)
		}
	}
	groups, err := read(workerOutputDir)
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		if !group.IsDir() || !workerOutputGroup.MatchString(group.Name()) {
			continue
		}
		attempts, err := read(filepath.Join(workerOutputDir, group.Name()))
		if err != nil {
			return nil, err
		}
		for _, attempt := range attempts {
			if !attempt.IsDir() || !workerOutputAttempt.MatchString(attempt.Name()) {
				continue
			}
			f := workerRecordFile{path: filepath.Join(workerOutputDir, group.Name(), attempt.Name()), group: group.Name()}
			if info, err := attempt.Info(); err == nil {
				f.at = info.ModTime()
			}
			if err := measure(&f); err != nil {
				return nil, err
			}
			found = append(found, f)
		}
	}
	return found, nil
}

func countAttemptRecords(paths []string) (n int) {
	for _, path := range paths {
		if filepath.Dir(path) == workerAttemptsDir {
			n++
		}
	}
	return n
}

// workerOutputName is the folder name of a task's saved output.
func workerOutputName(runID, taskID string) string {
	sum := sha256.Sum256([]byte(runID + "\x00" + taskID))
	return hex.EncodeToString(sum[:])
}
