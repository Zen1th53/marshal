package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

type killedHostFixture struct{ Repository, Worktrees, ProjectID string }

// The child blocks inside a launched driver after durable admission. SIGKILL
// prevents every defer and graceful shutdown path from running.
func TestExecutionHostProcessKillRetainsAdmission(t *testing.T) {
	if scratch := os.Getenv("MARSHAL_TEST_KILLED_HOST"); scratch != "" {
		s, repo := marshalFixture(t, 1, filepath.Join(scratch, "state.db"))
		lock, err := acquireRuntimeOwner(scratch)
		if err != nil {
			t.Fatal(err)
		}
		r := &Runtime{store: s.Store, ownerLock: lock}
		h, err := NewExecutionHost(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.StartPlanning(t.Context(), "run", "write file", marshal.Budget{}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Approve(t.Context(), "run"); err != nil {
			t.Fatal(err)
		}
		s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(ctx context.Context, _ driver.Request) ([]marshal.CommandRecord, error) {
			metadata, err := json.Marshal(killedHostFixture{repo, s.Worktrees, s.ProjectID})
			if err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(scratch, "launched"), metadata, 0600); err != nil {
				return nil, err
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		if err := h.BindMarshal("run", s); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Submit(t.Context(), control.Command{RequestID: "lost-reply", IdempotencyKey: "lost-reply", TargetID: "run", Operation: control.MarshalExecute{}}); err != nil {
			t.Fatal(err)
		}
		<-t.Context().Done()
		return
	}
	scratch := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestExecutionHostProcessKillRetainsAdmission$", "-test.timeout=90s")
	cmd.Env = append(os.Environ(), "MARSHAL_TEST_KILLED_HOST="+scratch, "TMPDIR="+scratch)
	log, err := os.Create(filepath.Join(scratch, "child.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	deadline := time.Now().Add(45 * time.Second)
	var data []byte
	for time.Now().Before(deadline) {
		data, err = os.ReadFile(filepath.Join(scratch, "launched"))
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		output, _ := os.ReadFile(log.Name())
		t.Fatalf("worker did not launch: %v\n%s", err, output)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("child exited cleanly instead of being killed")
	}
	var metadata killedHostFixture
	if err := json.Unmarshal(data, &metadata); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(scratch, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	lock, err := acquireRuntimeOwner(scratch)
	if err != nil {
		t.Fatalf("killed host retained lock: %v", err)
	}
	defer lock.Close()
	r := &Runtime{store: db, ownerLock: lock}
	s := &MarshalService{Store: db, Repository: metadata.Repository, Worktrees: metadata.Worktrees, ProjectID: metadata.ProjectID}
	if err := s.RecoverPendingOperations(t.Context()); err != nil {
		t.Fatal(err)
	}
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	receipt, err := h.Receipt(t.Context(), "lost-reply")
	if err != nil || receipt.State != control.Accepted {
		t.Fatalf("lost admission: %+v %v", receipt, err)
	}
	replay, err := h.Submit(t.Context(), control.Command{RequestID: "lost-reply", IdempotencyKey: "lost-reply", TargetID: "run", Operation: control.MarshalExecute{}})
	if err != nil || replay != receipt {
		t.Fatalf("lost reply replay: %+v %v", replay, err)
	}
	if _, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("restart automatically admitted execution: %v", err)
	}
	run, err := s.Snapshot(t.Context(), "run")
	if err != nil || len(run.Tasks) != 1 || run.Tasks[0].ResultCommit != "" {
		t.Fatalf("uncertain launch was completed: %+v %v", run, err)
	}
}
