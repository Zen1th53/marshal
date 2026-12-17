package store

import (
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestManualAttemptStorageOnSchema118(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t)
	if _, err := s.db.ExecContext(ctx, "DROP TABLE marshal_manual_attempts"); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC()
	attempt := marshal.ManualAttempt{
		RequestID: "attempt", RunID: "run", TaskID: "task", Stage: "review", Phase: "reviewing hand-in",
		Started: started, Deadline: started.Add(time.Minute),
	}
	if err := s.StartManualAttempt(ctx, "project", attempt); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if version, err := s.SchemaVersion(ctx); err != nil || version < 118 {
		t.Fatalf("schema version = %d, %v; want at least 118", version, err)
	}
	if got, err := s.ManualAttempts(ctx, "project", "run"); err != nil || len(got) != 1 || got[0] != attempt {
		t.Fatalf("attempts = %+v, %v; want %+v", got, err, attempt)
	}
}

func TestManualAttemptConflictPreservesOriginal(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t)
	now := time.Now().UTC()
	original := marshal.ManualAttempt{RequestID: "request", RunID: "run", TaskID: "task", Stage: "build", Started: now, Deadline: now.Add(time.Minute)}
	if err := s.StartManualAttempt(ctx, "project", original); err != nil {
		t.Fatal(err)
	}
	second := original
	second.TaskID = "other-task"
	if err := s.StartManualAttempt(ctx, "project", second); !errors.Is(err, ErrManualAttemptExists) {
		t.Fatalf("duplicate request = %v, want ErrManualAttemptExists", err)
	}
	rows, err := s.ManualAttempts(ctx, "project", "run")
	if err != nil || len(rows) != 1 || rows[0] != original {
		t.Fatalf("attempts = %+v, %v; want %+v", rows, err, original)
	}
}
