//go:build linux || darwin

package integration

import (
	"bufio"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/legacycentre"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

const oldBoardRole = "MARSHAL_UPGRADE_TEST_BOARD"

// Started with that variable, this program plays the Board of an earlier
// Marshal: it holds the project's lock until it is told to end.
func init() {
	path := os.Getenv(oldBoardRole)
	if path == "" {
		return
	}
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		os.Exit(3)
	}
	fmt.Println("ready")
	<-term
	os.Exit(0)
}

// storedProject is a project as an earlier version left it. The database in
// testdata/upgrade was written by that released program, with a stand-in
// provider; the files beside it have the form that version wrote.
func storedProject(t *testing.T, name string) project.Layout {
	t.Helper()
	ctx := t.Context()
	repo := runtimeIntegrationRepo(t)
	layout, err := app.Bootstrap(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(layout.Database + suffix)
	}
	packed, err := os.Open(filepath.Join("testdata", "upgrade", name+".db.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer packed.Close()
	data, err := gzip.NewReader(packed)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(layout.Database, os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(file, data); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	// The project did not move: only this copy of its database did.
	db := openStored(t, layout)
	if _, err := db.ExecContext(ctx, `UPDATE projects SET repository=?`, layout.Root); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for file, text := range map[string]string{
		"tui-chat-view":           "tmux\n",
		"tmux-chat.json":          `{"history_baseline":null,"provider":"claude","binary":"claude","args":[],"env":[],"session_id":"synthetic-session","run_id":""}`,
		"chat-outbox.json":        `{"Version":1,"Pending":{"ID":"synthetic-message","Text":"Is this message still here?"},"Completed":null,"Abandoned":null}`,
		"tmux-outcomes/T1.json":   "0",
		"tmux-panes/pane-41.json": paneRecord(t, layout.Root, endedProcess(t)),
	} {
		path := statepath.Path(layout.Root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return layout
}

func openStored(t *testing.T, layout project.Layout) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func paneRecord(t *testing.T, root string, pid int) string {
	t.Helper()
	// The name an earlier version gave its session.
	session := statepath.Name + "-" + filepath.Base(root) + "-" + projectid.PathHash(root)
	data, err := json.Marshal(map[string]any{
		"state_namespace": statepath.DirName, "launch_origin": "operator", "project": projectid.PathHash(root),
		"session": session, "id": "synthetic", "role": "task", "task_id": "T1", "provider": "claude",
		"window": "@1", "pane": "%41", "pane_pid": pid, "supervisor": map[string]any{"pid": 0, "start": ""}, "outcome": "working",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func endedProcess(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// playOldBoard starts the scripted earlier Marshal and stores the launch
// record that names it.
func playOldBoard(t *testing.T, layout project.Layout) (gone <-chan struct{}) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), oldBoardRole+"="+filepath.Join(layout.RuntimeDir, "runtime-owner.lock"))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, readErr := bufio.NewReader(out).ReadString('\n')
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	if line != "ready\n" {
		t.Fatalf("the played Board did not start: %q, %v", line, readErr)
	}
	ref, alive, err := processgroup.ReferenceOf(cmd.Process.Pid)
	if err != nil || !alive {
		t.Fatalf("the played Board: alive=%v, %v", alive, err)
	}
	start := ref.Start
	if runtime.GOOS == "linux" {
		boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if err != nil {
			t.Fatal(err)
		}
		start = strings.TrimSpace(string(boot)) + ":" + start
	}
	const id = "6f0b6a52-3c0c-4a5e-9d53-0c7c4f1f8a11"
	launches := statepath.Path(layout.Root, "runtime", "control-centre-launches", id)
	if err := os.MkdirAll(launches, 0o700); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(map[string]any{"PID": ref.PID, "Start": start, "Dir": layout.Root, "Root": layout.Root, "ID": id})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(launches, "owner"), record, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statepath.Path(layout.Root, "runtime", "control-centre-instance"), []byte(id+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return done
}

func openAsOwner(ctx context.Context, layout project.Layout) (*app.Runtime, error) {
	return app.OpenWithOptions(ctx, layout.Root, app.Options{RequireLifecycleOwner: true, StatePermissionNotice: io.Discard})
}

// checkStored reads what the owner expects to find again.
func checkStored(t *testing.T, layout project.Layout) (marshal.Run, []string) {
	t.Helper()
	ctx := t.Context()
	r, err := openAsOwner(ctx, layout)
	if err != nil {
		t.Fatalf("the stored project does not open: %v", err)
	}
	defer r.Close()
	st, id := r.Store(), r.ProjectID()
	settings, err := st.GetMarshalSettings(ctx, id)
	if err != nil || settings.Revision == 0 || settings.Value.WorkMode != marshal.WorkModeManual {
		t.Errorf("settings: revision %d, mode %q, %v", settings.Revision, settings.Value.WorkMode, err)
	}
	if changes, err := st.MarshalSettingsChanges(ctx, id); err != nil || len(changes) == 0 {
		t.Errorf("the history of settings: %d changes, %v", len(changes), err)
	}
	runID, run, err := st.LatestMarshalRun(ctx, id)
	if err != nil || len(run.Value.Tasks) == 0 {
		t.Fatalf("run %q with %d tasks: %v", runID, len(run.Value.Tasks), err)
	}
	decisions, err := st.MarshalDecisions(ctx, runID)
	if err != nil || len(decisions) == 0 {
		t.Errorf("decisions: %d, %v", len(decisions), err)
	}
	var kinds []string
	for _, decision := range decisions {
		kinds = append(kinds, string(decision.Type))
	}
	if records, err := app.WorkerAttempts(layout.Root); err != nil || len(records) != 1 || records[0].TaskID != "T1" {
		t.Errorf("the worker record of the earlier version: %+v, %v", records, err)
	}
	outbox, err := chattransport.Persisted(nil, statepath.Path(layout.Root, "chat-outbox.json"))
	if err != nil {
		t.Errorf("the unsent message: %v", err)
	} else if pending := outbox.Pending(); pending == nil || pending.ID != "synthetic-message" {
		t.Errorf("the unsent message is lost: %+v", pending)
	}
	for _, kept := range []string{"tui-chat-view", "tmux-chat.json", "tmux-outcomes/T1.json"} {
		if _, err := os.Stat(statepath.Path(layout.Root, kept)); err != nil {
			t.Errorf("a record of the earlier version is gone: %v", err)
		}
	}
	return run.Value, kinds
}

func detectOld(t *testing.T, layout project.Layout, want legacycentre.State) legacycentre.Centre {
	t.Helper()
	centre, err := legacycentre.Detect(layout.Root)
	if err != nil || centre.State != want {
		t.Fatalf("looking for an earlier Marshal: %+v, %v; want state %d", centre, err, want)
	}
	return centre
}

func TestUpgradeOpensStoredProjects(t *testing.T) {
	shim := tmuxshim.Install(t)
	for _, version := range []string{"0.9.2", "1.0.7", "1.0.8"} {
		t.Run(version, func(t *testing.T) {
			layout := storedProject(t, version)
			detectOld(t, layout, legacycentre.Gone)
			for range 2 { // the first opening adds what is new to the database
				run, _ := checkStored(t, layout)
				if run.Tasks[0].State != marshal.Merged || run.Tasks[0].ResultCommit == "" {
					t.Errorf("the finished order reads %q, result %q", run.Tasks[0].State, run.Tasks[0].ResultCommit)
				}
			}
		})
	}
	shim.AssertNoCalls()
}

// An earlier Marshal still at work keeps the project. Nothing opens it until
// that one was stopped, and what it stored is there afterwards.
func TestUpgradeMeetsRunningOldMarshal(t *testing.T) {
	shim := tmuxshim.Install(t)
	layout := storedProject(t, "1.0.8")
	gone := playOldBoard(t, layout)
	centre := detectOld(t, layout, legacycentre.Running)
	if r, err := openAsOwner(t.Context(), layout); !errors.Is(err, app.ErrRuntimeOwned) {
		if r != nil {
			r.Close()
		}
		t.Fatalf("the project was opened under a running Marshal: %v", err)
	}
	select {
	case <-gone:
		t.Fatal("the attempt ended the earlier Marshal")
	default:
	}
	if err := centre.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-gone
	detectOld(t, layout, legacycentre.Gone)
	checkStored(t, layout)
	shim.AssertNoCalls()
}

// Work the earlier Marshal was doing when it ended is never shown as done, nor
// as new work: its build reads as cut off.
func TestUpgradeAfterWorkWasCutOff(t *testing.T) {
	shim := tmuxshim.Install(t)
	layout := storedProject(t, "1.0.8-building")
	run, kinds := checkStored(t, layout)
	task := run.Tasks[0]
	switch task.State {
	case marshal.HandedIn, marshal.Accepted, marshal.Merged:
		t.Errorf("work that was cut off reads %q", task.State)
	}
	if task.ResultCommit != "" || run.State == marshal.Closed {
		t.Errorf("work that was cut off has result %q in a run that is %q", task.ResultCommit, run.State)
	}
	for _, kind := range kinds {
		if kind == "marshal.task.handed_in" || kind == "marshal.task.accepted" {
			t.Errorf("a decision says the work was finished: %v", kinds)
		}
	}
	r, err := openAsOwner(t.Context(), layout)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	runID, stored, err := r.Store().LatestMarshalRun(t.Context(), r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	attempts, err := r.Store().ManualAttempts(t.Context(), r.ProjectID(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if vm.CutOffBuild(stored.Value.Tasks[0], attempts, layout.Root) == nil {
		t.Errorf("the build that was cut off is not shown as interrupted: task %q, attempts %+v", stored.Value.Tasks[0].State, attempts)
	}
	shim.AssertNoCalls()
}
