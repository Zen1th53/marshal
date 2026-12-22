//go:build linux

package tui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestStartupReplaysIncidentWithRunIdentity(t *testing.T) {
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "1")
	st, w, ctx := newMutationWorkspace(t)
	w.workDir = t.TempDir()
	w.live.byID = map[string]*runningWorker{
		"first":  {TaskID: "same", RunID: "first", State: "working"},
		"second": {TaskID: "same", RunID: "second", State: "working"},
	}
	if err := st.AppendEvent(ctx, nil, model.Event{ID: "EVENT-incident", Type: "HONEYPOT_HIT", ProjectID: "PROJECT-mut", Timestamp: time.Now().UTC(), Data: map[string]any{"task_id": "same", "run_id": "first", "parent_run_id": "first"}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Run(ctx, strings.NewReader(""), io.Discard); err != nil {
		t.Fatal(err)
	}
	if w.live.byID["first"].State != "failed" || w.live.byID["second"].State != "working" {
		t.Fatal("startup incident replay lost run identity")
	}
	data, err := os.ReadFile(filepath.Join(w.workDir, statepath.DirName, "inbox", "marshal.md"))
	if err != nil || !strings.Contains(string(data), "honeypot hit") {
		t.Fatalf("startup incident missing from inbox: %s %v", data, err)
	}
}

func TestAlertsAndClearingStayWithinRun(t *testing.T) {
	for _, kind := range []string{"worker done", "task waiting", "honeypot"} {
		t.Run(kind, func(t *testing.T) {
			w := NewWorkspace(nil, "project", "session")
			w.workDir = t.TempDir()
			first := &runningWorker{ID: "first", TaskID: "same", RunID: "first", CanonicalTaskID: "canonical", ExecutionRunID: "exec-first", State: "working"}
			second := &runningWorker{ID: "second", TaskID: "same", RunID: "second", CanonicalTaskID: "canonical", ExecutionRunID: "exec-second", State: "working"}
			w.live.byID = map[string]*runningWorker{"first": first, "second": second}
			alert := app.EgressAlert{RunID: "first", TaskID: "same", Kind: kind, State: "waiting", Message: "first run only"}
			if kind == "honeypot" {
				alert.RunID, alert.ParentRunID, alert.TaskID = "child", "exec-first", "canonical"
			}
			if err := w.deliverEgressAlert(alert); err != nil {
				t.Fatal(err)
			}
			if first.State != "waiting" || second.State != "working" {
				t.Fatalf("cross-run delivery: %s / %s", first.State, second.State)
			}
			d := driver.Governed{Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) { return nil, nil }}
			h, err := d.Launch(context.Background(), driver.Request{RunID: "first", Task: marshal.Task{PlanTaskID: "same", BaseCommit: "base"}, Worktree: w.workDir, Brief: "approved"})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Cancel(h)
			<-h.Done()
			w.workerChanged(app.NativeAgentRecord{RunID: "first", TaskID: "same", ExecutionRunID: "exec-first", CanonicalTaskID: "canonical", Provider: "test", Outcome: "exited"}, h, nil)
			if first.State != "exited" || second.State != "working" {
				t.Fatalf("cross-run completion/clearing: %s / %s", first.State, second.State)
			}
		})
	}
}

// A worker's reported status can carry a secret it saw. It is masked in the
// Marshal's inbox, on the permission card and on the screen.
func TestSecretInAWorkersReportedStatusIsMasked(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	w.permissions.running = true // Hold the queue for inspection.
	if err := w.deliverEgressAlert(app.EgressAlert{RunID: "run", TaskID: "task", Endpoint: "example.test:443", Kind: "task waiting", State: "waiting", Message: "The worker stopped: login with " + secret + " failed"}); err != nil {
		t.Fatal(err)
	}
	inbox, err := os.ReadFile(filepath.Join(w.workDir, statepath.DirName, "inbox", "marshal.md"))
	if err != nil {
		t.Fatal(err)
	}
	card := ""
	for _, request := range w.permissions.queue.Take(false) {
		card += request.Reason
	}
	for place, text := range map[string]string{"inbox": string(inbox), "permission card": card, "screen": w.state.LastOutput} {
		if strings.Contains(text, secret) || !strings.Contains(text, "The worker stopped") {
			t.Errorf("%s: %q", place, text)
		}
	}
}
