//go:build !governed

package app

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Marshal stops right after a hand-in was saved: the build ends, the process
// does not crash and the hand-in stays.
func TestStopRightAfterTheHandInDoesNotCrash(t *testing.T) {
	for range 12 {
		m, first, _ := manualParallelFixture(t)
		ctx, cancel := context.WithCancel(m.ctx)
		watch := m.ctx
		m.ctx = ctx
		done := m.start("build", first)
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			row, err := m.r.Store().GetMarshalRun(watch, m.r.ProjectID(), m.runID)
			if err == nil && row.Value.Tasks[taskIndex(row.Value, first)].State == marshal.HandedIn {
				break
			}
		}
		cancel()
		answer := manualAnswer(t, "build", done)
		m.ctx = watch
		if task := m.task(first); task.State != marshal.HandedIn || task.ResultCommit == "" {
			t.Fatalf("the hand-in was not kept: %s %q, the build said %s", task.State, task.ResultCommit, answer)
		}
	}
}

// The run cannot be read right after the build's last write: the owner hears
// that the work is kept and the result is not known, and the hand-in stays.
func TestHandInStaysWhenTheRunCannotBeReadBack(t *testing.T) {
	m, first, _ := manualParallelFixture(t)
	db, err := sql.Open("sqlite", m.r.layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE put_aside(run_id TEXT, data TEXT);
		CREATE TRIGGER unreadable AFTER INSERT ON structured_events
		WHEN NEW.event_type = 'marshal.usage.charged' AND json_extract(NEW.data_json, '$.charge_phase') = 'dispatch_wall'
		BEGIN
			INSERT INTO put_aside SELECT run_id, data_json FROM marshal_runs WHERE run_id = NEW.run_id;
			UPDATE marshal_runs SET data_json = '[]' WHERE run_id = NEW.run_id;
		END`); err != nil {
		t.Fatal(err)
	}
	answer := manualAnswer(t, "build", m.start("build", first))
	if _, err := db.Exec(`DROP TRIGGER unreadable;
		UPDATE marshal_runs SET data_json = (SELECT data FROM put_aside) WHERE run_id = (SELECT run_id FROM put_aside)`); err != nil {
		t.Fatal(err)
	}
	task := m.task(first)
	if task.State != marshal.HandedIn || task.ResultCommit == "" {
		t.Fatalf("the hand-in was not kept: %s %q, the build said %s", task.State, task.ResultCommit, answer)
	}
	if !strings.Contains(answer, "kept as commit "+shortCommit(task.ResultCommit)) || !strings.Contains(answer, "could not read the run") || !strings.HasSuffix(answer, "|<nil>") {
		t.Fatalf("the build said %s", answer)
	}
}
