package webboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// tasksAdapterRun is the Board state the Console Tasks adapter test steps
// through: the run its actions are bound to, the run the details source
// answers for, and the latest hand-in of each task.
type tasksAdapterRun struct {
	mu         sync.Mutex
	run        string // the run the action bindings name
	details    string // the run the details source answers for
	attempt    string
	revision   int64
	tasks      []vm.Task
	evidence   []TaskEvidence
	generation atomic.Uint64
}

func (r *tasksAdapterRun) settings() SettingsState {
	r.mu.Lock()
	defer r.mu.Unlock()
	var caps []SettingCapability
	for _, t := range r.tasks {
		if t.State == "merged" {
			continue
		}
		caps = append(caps, SettingCapability{Op: "task/return", Target: Target{"task", t.ID}, Revision: r.revision, RunID: r.run, AttemptID: r.attempt + "-" + t.ID})
	}
	// Stop and Continue are bound to the terminal session, not to the run.
	caps = append(caps, SettingCapability{Op: "run/stop", Target: Target{"run", "session"}, RunID: "session", AttemptID: "board-work-control"})
	return SettingsState{ProjectID: "project", Fence: "session", Capabilities: caps}
}

func (r *tasksAdapterRun) source() DetailsSource {
	scope := func(context.Context) string { r.mu.Lock(); defer r.mu.Unlock(); return r.details }
	return DetailsSource{
		Scope: scope,
		Details: func(ctx context.Context) RunDetails {
			r.mu.Lock()
			defer r.mu.Unlock()
			return RunDetails{Run: r.details, Scope: r.details, Tasks: append([]TaskEvidence(nil), r.evidence...)}
		},
		Diff: func(_ context.Context, subject, _ string) (DiffPart, error) {
			return DiffPart{Text: "diff --git a/parse.go b/parse.go\n+// " + subject + "\n"}, nil
		},
	}
}

// step moves the Board on, the way a worker's hand-in or a new run would.
func (r *tasksAdapterRun) step(name string, board *boardSource) bool {
	r.mu.Lock()
	switch name {
	case "revision":
		// Another task went on: the run's revision moves, this attempt stays.
		r.revision++
	case "attempt2":
		// The reviewer accepted the rework; the attempt and revision changed.
		r.attempt, r.revision = "a2", r.revision+1
		r.tasks[0].State, r.tasks[0].Returns = "review", 1
		r.evidence[0] = TaskEvidence{Task: "T1", Title: "Parse input", State: "handed in", Verdict: "accept", Reviewer: "peer",
			Checks: []string{"go test ./... — passed", "go vet ./... — not run"}, Base: "b2", Result: "r2", DiffSubject: "T1@r2"}
	case "details-ahead":
		// The details source moved to the next run before the frame did.
		r.details = "run-2"
	case "run2":
		r.run, r.details, r.attempt, r.revision = "run-2", "run-2", "c1", 1
		r.tasks = []vm.Task{{ID: "T5", Title: "Write report", State: "building"}}
		r.evidence = []TaskEvidence{{Task: "T5", Title: "Write report", State: "building"}}
	default:
		r.mu.Unlock()
		return false
	}
	tasks := append([]vm.Task(nil), r.tasks...)
	r.mu.Unlock()
	r.generation.Add(1)
	board.set(vm.Board{Top: vm.TopBar{Project: "example", Run: "Parser fixes"}, Tasks: tasks})
	// The server samples the Board once per frame interval.
	time.Sleep(frameEvery + 50*time.Millisecond)
	return true
}

// TestConsoleTasksAdapter drives the Console Tasks and Reviews adapter
// against a running Board server: the page reads the real frame and the real
// details endpoint, and the actions are drawn by the page's own renderers.
func TestConsoleTasksAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	const blocker = "I cannot proceed because the required fixture is missing."
	r := &tasksAdapterRun{run: "run-1", details: "run-1", attempt: "a1", revision: 1,
		tasks: []vm.Task{
			{ID: "T1", Title: "Parse input", State: "waiting", Note: blocker, Returns: 1},
			{ID: "T2", Title: "Format output", State: "merged"},
		},
		evidence: []TaskEvidence{
			{Task: "T1", Title: "Parse input", State: "returned", Verdict: "return", Reviewer: "peer",
				Reasons: []string{"Handle empty input."}, Checks: []string{"go test ./... — failed"}, Base: "b1", Result: "r1", DiffSubject: "T1@r1"},
			{Task: "T2", Title: "Format output", State: "merged", Verdict: "accept", Reviewer: "peer",
				Checks: []string{"go test ./... — passed", "go vet ./... — not run"}, Base: "b0", Result: "r0"},
		},
	}
	s, board, _ := startActing(t, vm.Board{Top: vm.TopBar{Project: "example", Run: "Parser fixes"}, Tasks: append([]vm.Task(nil), r.tasks...)})
	if err := s.ConfigureSettings(SettingsConfig{Store: freshSettingsStore(t), Source: r.settings, Revision: r.generation.Load}); err != nil {
		t.Fatal(err)
	}
	s.ConfigureDetails(r.source())
	// The test's own control line: it moves the Board between page reads.
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if !r.step(q.URL.Query().Get("step"), board) {
			http.Error(w, "unknown step", http.StatusBadRequest)
		}
	}))
	t.Cleanup(control.Close)
	// Read-only Board: no actions are offered, so no run is trusted.
	readOnly := startTest(t, func() vm.Board { return vm.Board{Top: vm.TopBar{Project: "example", Run: "Parser fixes"}} })
	readOnly.ConfigureDetails(r.source())
	args, err := json.Marshal(map[string]string{
		"board": "http://" + s.Addr(), "token": s.token, "control": control.URL,
		"readOnly": "http://" + readOnly.Addr(), "readOnlyToken": readOnly.token,
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "testdata/console-tasks-adapter.cjs", string(args))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Console Tasks adapter: %v\n%s", err, out)
	}
}
