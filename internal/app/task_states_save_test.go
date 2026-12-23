package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// savedTaskStates reads the task-states file of a project.
func savedTaskStates(t *testing.T, root string) (saved TaskStatesCache) {
	t.Helper()
	data, err := os.ReadFile(statepath.Path(root, TaskStatesCacheFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	return saved
}

// Saving a run does not wait for the task-states file, also when the disk holds
// it up. Closing the project does wait: the file ends at the last saved state.
func TestSavedRunDoesNotWaitForTheTaskStatesFile(t *testing.T) {
	r, _ := openTestMemoryService(t)
	root := r.ProjectRoot()
	held, release := make(chan struct{}), make(chan struct{})
	r.taskStates.ask(func() {
		select {
		case <-held:
			r.RefreshTaskStatesCache(t.Context())
		default:
			close(held)
			<-release
		}
	})
	<-held
	before := savedTaskStates(t, root)

	saved := make(chan error, 1)
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Approved, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "write-it", State: marshal.Queued}}}
	go func() {
		revision, err := r.store.SetMarshalRun(t.Context(), r.ProjectID(), "run", run, 0)
		if err == nil {
			run.Tasks[0].State = marshal.Dispatched
			_, err = r.store.SetMarshalRun(t.Context(), r.ProjectID(), "run", run, revision)
		}
		saved <- err
	}()
	select {
	case err := <-saved:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the save waits for the file")
	}
	if now := savedTaskStates(t, root); now != before {
		t.Fatalf("the file was written while the disk was held: %+v", now)
	}

	close(release)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if got, want := savedTaskStates(t, root), TaskStatesNow(run, nil); got.RunID != "run" || got.Line != want {
		t.Errorf("after closing, the file says %+v, want %q", got, want)
	}
}

// The new file takes the place of the old one, and also comes when there is
// nothing to swap with. No temporary file stays behind.
func TestTaskStatesFileIsReplaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "states")
	for _, content := range []string{"first", "second"} {
		next := filepath.Join(dir, "next")
		if err := os.WriteFile(next, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := replaceTaskStates(next, path); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != content {
			t.Errorf("the file has %q, %v; want %q", got, err, content)
		}
		if left, _ := os.ReadDir(dir); len(left) != 1 {
			t.Errorf("%d files are left", len(left))
		}
	}
}
