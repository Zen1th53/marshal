package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// The planner kept saying a task "isn't merged yet" right after it was merged,
// because it answered from memory. The one-line "Task states now: …" is built
// here, once, for the Marshal's tool replies (internal/mcp) and for the cache
// file a Claude planner's UserPromptSubmit hook reads with every owner message.

const (
	// maxStatesNowTasks and maxStatesNowRunes cap the line, however many tasks
	// the run has.
	maxStatesNowTasks = 24
	maxStatesNowRunes = 600
	// statesNowCacheWait bounds the reads for one cache refresh.
	statesNowCacheWait = 2 * time.Second
	// TaskStatesCacheFile is the cache file's name in the project's state folder.
	TaskStatesCacheFile = "task-states-now.json"
)

// TaskStatesCache is the content of the cache file: the line as of At.
type TaskStatesCache struct {
	RunID string `json:"run_id"`
	At    int64  `json:"at_unix_ms"`
	Line  string `json:"line"`
}

// TaskStatesNow words each task of run in the owner's terms, as one line. A
// task whose merge was refused says so with the reason, whatever its state is
// now: "order-3: merge refused (conflict with order-2), rebuilt, merged".
func TaskStatesNow(run marshal.Run, refused map[string]string) string {
	if len(run.Tasks) == 0 {
		return "Task states now: no tasks yet."
	}
	parts := make([]string, 0, len(run.Tasks))
	for i, t := range run.Tasks {
		if i == maxStatesNowTasks {
			parts = append(parts, fmt.Sprintf("and %d more", len(run.Tasks)-i))
			break
		}
		words := taskNowWords(t)
		if reason := refused[t.PlanTaskID]; reason != "" {
			parts = append(parts, t.PlanTaskID+": "+RefusedMergeWords(reason, t.State == marshal.Merged, words))
			continue
		}
		parts = append(parts, t.PlanTaskID+" "+words)
	}
	text := redaction.RedactContent(strings.Join(strings.Fields(strings.Join(parts, "; ")), " "), nil)
	if r := []rune(text); len(r) > maxStatesNowRunes {
		text = string(r[:maxStatesNowRunes]) + "…"
	}
	return "Task states now: " + text + ". Do not state a task's merge state from memory."
}

// taskNowWords is a task's state in the owner's words: handed in, merged,
// dropped, failed its check. Fixed words only: a check's reason is tool output.
func taskNowWords(t marshal.Task) string {
	switch t.State {
	case marshal.Merged:
		return "merged"
	case marshal.Cancelled:
		return "dropped"
	case marshal.Queued:
		return "not started"
	case marshal.Dispatched:
		return "being built"
	case marshal.Returned:
		return "sent back for rework"
	case marshal.Reassigned:
		return "given to another worker"
	case marshal.Escalated:
		return "stopped, waits for the owner"
	case marshal.HandedIn, marshal.Accepted:
		if t.DoesNotCompile() != "" {
			return "handed in, does not compile"
		}
		if t.OwnerCheckOutcome() != "" {
			if state, _ := t.CheckStatus(); state == marshal.OwnerCheckFailed {
				return "handed in, failed its check"
			}
		}
		return "handed in"
	}
	return "state not known"
}

// taskStatesRefresh rewrites the cache file apart from the saves that ask for
// it. Changes that come while a write runs share the next one, which reads the
// state again, so the file always ends at the last state.
type taskStatesRefresh struct {
	mu      sync.Mutex
	pending bool
	running bool
	closed  bool
	writer  sync.WaitGroup
}

// ask requests one more write and returns at once.
func (q *taskStatesRefresh) ask(write func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.pending = true
	if q.running {
		return
	}
	q.running = true
	q.writer.Add(1)
	go func() {
		defer q.writer.Done()
		for q.next() {
			write()
		}
	}()
}

func (q *taskStatesRefresh) next() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.running, q.pending = q.pending, false
	return q.running
}

// stop refuses later requests and waits until the last one is written.
func (q *taskStatesRefresh) stop() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.writer.Wait()
}

// watchTaskStates keeps the task-states cache file current: it refreshes it
// now (run start) and after every saved change to a Marshal run or its
// decisions, by any process that has the project open. The save does not wait
// for the file: on a busy disk each of the many saves of one plan approval
// stood there, for seconds.
func (r *Runtime) watchTaskStates() {
	r.store.SetMarshalChangeObserver(func(context.Context, string, string) {
		r.taskStates.ask(func() { r.RefreshTaskStatesCache(context.Background()) })
	})
	r.RefreshTaskStatesCache(context.Background())
}

// RefreshTaskStatesCache rewrites the cache file from the current run. It is
// best effort and silent: a failure leaves the older file. Only its reads are
// bounded; the write takes as long as the disk needs.
func (r *Runtime) RefreshTaskStatesCache(ctx context.Context) {
	defer func() { _ = recover() }()
	if r == nil || r.store == nil || r.layout.Root == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), statesNowCacheWait)
	defer cancel()
	line, runID := "Task states now: no run yet.", ""
	if id, run, err := r.CurrentMarshalRun(ctx); err == nil {
		var refused map[string]string
		if history, err := r.store.MarshalDecisions(ctx, id); err == nil {
			refused = MergeRefusals(history)
		}
		line, runID = TaskStatesNow(run, refused), id
	}
	_ = WriteTaskStatesCache(r.layout.Root, runID, line)
}

// WriteTaskStatesCache writes the cache file atomically (temp file, then
// rename), stamped with the time of writing.
func WriteTaskStatesCache(root, runID, line string) error {
	path := statepath.Path(root, TaskStatesCacheFile)
	data, err := json.Marshal(TaskStatesCache{RunID: runID, At: time.Now().UnixMilli(), Line: line})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".task-states-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	if werr == nil {
		// The disk is waited for here. A rename over the old file would
		// otherwise do it while it holds the state folder, and whoever lists
		// that folder would wait too.
		werr = tmp.Sync()
	}
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(name)
		return fmt.Errorf("write task states cache: %v %v", werr, cerr)
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
