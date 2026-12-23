package app

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

func outputRuntime(t *testing.T) (*Runtime, NativeAgentRecord) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(statepath.Path(root), 0o700); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{layout: project.Layout{Root: root}}
	return r, savedAttempt(t, root, "ATTEMPT-one", time.Now())
}

func savedAttempt(t *testing.T, root, id string, started time.Time) NativeAgentRecord {
	t.Helper()
	record := NativeAgentRecord{AttemptID: id, ID: "task-run-a", Role: "task", RunID: "run", TaskID: "a", Provider: "claude", StartedAt: started}
	if err := SaveWorkerAttempt(root, record); err != nil {
		t.Fatal(err)
	}
	return record
}

// A worker that prints far more than is kept is never held up by a viewer that
// does not read. Every viewer is told how many lines it missed.
func TestSlowViewerNeverHoldsUpAWorker(t *testing.T) {
	r, record := outputRuntime(t)
	l := r.workerOutput(record.AttemptID, true)
	l.open()
	g := nativeRecorder(l)
	op := control.ReadWorkerOutput{Worker: control.Ref(record.ID), Attempt: control.Ref(record.AttemptID)}

	const total = 400_000 // about 100 MB
	line := []byte(strings.Repeat("x", 250) + "\n")
	type seen struct{ lines, skipped uint64 }
	fast := make(chan seen)
	read := func(op control.ReadWorkerOutput) (s seen) {
		for {
			page, err := r.ReadWorkerOutput(t.Context(), op)
			if err != nil {
				t.Error(err)
				return s
			}
			s.lines, s.skipped, op.After = s.lines+uint64(len(page.Lines)), s.skipped+page.Skipped, page.Next
			if page.Ended {
				if page.ExitCode == nil || *page.ExitCode != 3 {
					t.Errorf("exit code %v", page.ExitCode)
				}
				return s
			}
		}
	}
	go func() { fast <- read(op) }()
	for range total {
		g.write("stdout", line)
	}
	l.mu.Lock()
	kept := l.size
	l.mu.Unlock()
	if kept > workerlog.ViewLimit+maskedLineMax {
		t.Fatalf("%d bytes are kept", kept)
	}
	g.end(nil)
	exit := 3
	l.end(true, &exit)
	for name, s := range map[string]seen{"fast": <-fast, "late": read(op)} {
		if s.lines+s.skipped != total {
			t.Errorf("%s viewer: %d lines and %d skipped of %d", name, s.lines, s.skipped, total)
		}
		if name == "late" && (s.skipped == 0 || s.lines == 0) {
			t.Errorf("late viewer: %+v", s)
		}
	}
}

func TestWorkerOutputPlaceAndSecrets(t *testing.T) {
	r, record := outputRuntime(t)
	l := r.workerOutput(record.AttemptID, true)
	l.open()
	g := nativeRecorder(l)
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	g.write("stdout", []byte(`{"text":"token `+secret[:12]))
	g.write("stdout", []byte(secret[12:]+`"}`+"\n"))
	g.end(nil)
	op := control.ReadWorkerOutput{Worker: control.Ref(record.ID), Attempt: control.Ref(record.AttemptID)}
	page, err := r.ReadWorkerOutput(t.Context(), op)
	if err != nil || len(page.Lines) != 1 || strings.Contains(fmt.Sprint(page.Lines), secret[4:]) || page.Ended {
		t.Fatalf("%+v %v", page, err)
	}
	if again, err := r.ReadWorkerOutput(t.Context(), op); err != nil || len(again.Lines) != 1 {
		t.Fatalf("a repeated read lost lines: %+v %v", again, err)
	}
	beyond := op
	beyond.After = page.Next + 1
	other := op
	other.Worker = "task-run-b"
	for name, op := range map[string]control.ReadWorkerOutput{"beyond the end": beyond, "another worker": other} {
		if _, err := r.ReadWorkerOutput(t.Context(), op); !errors.Is(err, model.ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	unknown := op
	unknown.Attempt = "ATTEMPT-none"
	if _, err := r.ReadWorkerOutput(t.Context(), unknown); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown attempt: %v", err)
	}
}

// After a restart the end of the output is read from disk, and never that of
// the task's next attempt.
func TestSavedWorkerOutputIsOfItsOwnAttempt(t *testing.T) {
	r, first := outputRuntime(t)
	root := r.ProjectRoot()
	save := func(at time.Time, text string, exit int) {
		group, err := savedOutputGroup(root, "run", "a")
		if err != nil {
			t.Fatal(err)
		}
		log, err := createGovernedOutput(group, at, "claude")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = log.Stdout().Write([]byte(text))
		if err := log.Finish(exit); err != nil {
			t.Fatal(err)
		}
	}
	save(first.StartedAt.Add(time.Second), "before the approval\n", 0)
	save(first.StartedAt.Add(2*time.Second), "first\n", 1)
	second := savedAttempt(t, root, "ATTEMPT-two", first.StartedAt.Add(time.Minute))
	third := savedAttempt(t, root, "ATTEMPT-three", first.StartedAt.Add(time.Hour))
	save(third.StartedAt.Add(time.Second), "third\n", 0)
	if newest, ok := NewestWorkerAttempt(root, "run", "a"); !ok || newest.AttemptID != third.AttemptID {
		t.Fatalf("newest: %+v", newest)
	}
	read := func(record NativeAgentRecord, after uint64) (control.WorkerOutput, error) {
		return r.ReadWorkerOutput(t.Context(), control.ReadWorkerOutput{Worker: control.Ref(record.ID), Attempt: control.Ref(record.AttemptID), After: after})
	}
	page, err := read(first, 0)
	if err != nil || len(page.Lines) != 2 || page.Lines[0] != "before the approval" || page.Lines[1] != "first" || !page.Ended || page.ExitCode == nil || *page.ExitCode != 1 {
		t.Fatalf("%+v %v", page, err)
	}
	if _, err := read(first, page.Next); err != nil {
		t.Fatal(err)
	}
	if _, err := read(first, 1); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("a place in the live output was taken for one on disk: %v", err)
	}
	if page, err := read(second, 0); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("an attempt without output shows %+v %v", page, err)
	}
}
