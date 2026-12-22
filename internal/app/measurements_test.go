package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/worker"
)

func measuredRows(t *testing.T, s *MarshalService, kind store.MeasurementKind) []store.Measurement {
	t.Helper()
	rows, err := s.Store.Measurements(t.Context(), s.ProjectID, kind, "")
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// measuredNativeRun is a project with one task whose worker is a real shell
// process. The edition without native workers skips.
func measuredNativeRun(t *testing.T, script string) *MarshalService {
	t.Helper()
	if !isExtremeBuild {
		t.Skip("the governed edition starts no native worker without its sandbox")
	}
	s, _ := marshalFixture(t, 1)
	fake := s.Model.(marshalFakeModel)
	fake.draft.Tasks[0].Mode = marshal.Native
	s.Model = fake
	s.Drivers["worker"] = driver.Native{Provider: "fake", Binary: "sh", Args: func(driver.Request) []string { return []string{"-c", script} },
		Parse: func([]byte) []marshal.CommandRecord { return nil }}
	startIntegrityRun(t, s, marshal.Budget{})
	return s
}

func TestMeasurementsOfANativeWorker(t *testing.T) {
	s := measuredNativeRun(t, "echo synthetic-private-output; sleep 1; echo more; printf done > a.txt")
	before, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(t.Context(), "run", "a", "brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(t.Context(), "run", d); err != nil {
		t.Fatal(err)
	}
	workers := measuredRows(t, s, store.MeasuredWorker)
	if len(workers) != 1 {
		t.Fatalf("workers %+v", workers)
	}
	w := workers[0]
	if w.Subject != "worker" || w.Worker.Mode != "native" || !w.Worker.Finished || !w.Worker.Printed ||
		w.Worker.LongestSilence < 900*time.Millisecond || w.Worker.LongestSilence > time.Minute {
		t.Fatalf("worker %+v", w.Worker)
	}
	found := false
	for _, c := range measuredRows(t, s, store.MeasuredCheck) {
		if c.Subject != checkSubject(s.ProjectID, "test -f a.txt") {
			t.Fatalf("subject %q", c.Subject)
		}
		found = found || c.Check.Purpose == "hand-in" && c.Check.ExitZero
	}
	if !found {
		t.Fatal("the hand-in's check was not measured")
	}
	raw, err := json.Marshal(append(workers, measuredRows(t, s, store.MeasuredCheck)...))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"synthetic-private-output", "a.txt", s.Repository} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("a measurement holds %q: %s", private, raw)
		}
	}
	if after, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID); err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("settings changed: %+v, %v; want %+v", after, err, before)
	}
}

// A worker that is not a process of its own has no silence or memory to
// measure; its checks are measured all the same.
func TestMeasurementsWithoutAWorkerProcess(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	startIntegrityRun(t, s, marshal.Budget{})
	d, err := s.Dispatch(t.Context(), "run", "a", "brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(t.Context(), "run", d); err != nil {
		t.Fatal(err)
	}
	if got := measuredRows(t, s, store.MeasuredWorker); len(got) != 0 {
		t.Fatalf("measured %+v", got)
	}
	if got := measuredRows(t, s, store.MeasuredCheck); len(got) == 0 {
		t.Fatal("no check was measured")
	}
}

// A governed attempt runs short commands of Marshal's own beside its worker.
func TestMeasurementsOfAGovernedWorkerProcess(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	ctx, m := s.measureWorker(context.WithValue(t.Context(), providerTurnKey{}, true), marshal.Governed)
	runner := &taskLaunchRunner{runtime: &Runtime{store: s.Store}, taskID: "TASK-synthetic", base: worker.New(time.Minute, time.Second, 1<<20)}
	sh := func(script string, beat func()) {
		t.Helper()
		res, err := runner.Run(ctx, adapter.Command{Path: "/bin/sh", Args: []string{"-c", script}, Dir: t.TempDir(), Heartbeat: beat, HeartbeatInterval: time.Second})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("%q: %+v, %v", script, res, err)
		}
	}
	sh("echo version 1", nil)
	sh("sleep 0.6", func() {})
	time.Sleep(3 * time.Second) // Marshal's own work on the result.
	sh("echo saved", nil)
	m.End()
	if r, ok := m.Result(); !ok || r.Printed || r.Trailing < 500*time.Millisecond || r.Trailing > 3*time.Second {
		t.Fatalf("a silent worker measured as %+v, %v", r, ok)
	}
	ctx, m = s.measureWorker(context.WithValue(t.Context(), providerTurnKey{}, true), marshal.Governed)
	sh("echo version 1", nil)
	m.End()
	if r, ok := m.Result(); ok {
		t.Fatalf("an attempt whose worker never started was measured: %+v", r)
	}
	ctx, m = s.measureWorker(context.WithValue(t.Context(), providerTurnKey{}, true), marshal.Governed)
	sh("sleep 0.6; echo done", func() {})
	m.End()
	if r, ok := m.Result(); !ok || !r.Printed || r.Longest < 500*time.Millisecond {
		t.Fatalf("a worker measured as %+v, %v", r, ok)
	}
}

func TestMeasurementsThatCannotBeSavedChangeNothing(t *testing.T) {
	collect := func(broken bool) marshal.HandIn {
		path := filepath.Join(t.TempDir(), "state.db")
		s, _ := marshalFixture(t, 1, path)
		startIntegrityRun(t, s, marshal.Budget{})
		if broken {
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec("DROP TABLE local_measurements")
			if err := errors.Join(err, db.Close()); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Store.Measurements(t.Context(), s.ProjectID, store.MeasuredCheck, ""); err == nil {
				t.Fatal("measurements still work")
			}
		}
		d, err := s.Dispatch(t.Context(), "run", "a", "brief")
		if err != nil {
			t.Fatal(err)
		}
		handin, err := s.CollectHandIn(t.Context(), "run", d)
		if err != nil {
			t.Fatal(err)
		}
		return handin
	}
	want, got := collect(false), collect(true)
	if len(want.RuntimeObserved) == 0 || len(got.RuntimeObserved) != len(want.RuntimeObserved) || !reflect.DeepEqual(got.FilesTouched, want.FilesTouched) || got.ResultCommit == "" {
		t.Fatalf("hand-in %+v, want %+v", got, want)
	}
	for i := range got.RuntimeObserved {
		if got.RuntimeObserved[i].Command != want.RuntimeObserved[i].Command || got.RuntimeObserved[i].ExitCode != want.RuntimeObserved[i].ExitCode {
			t.Fatalf("check %+v, want %+v", got.RuntimeObserved[i], want.RuntimeObserved[i])
		}
	}
}

// measuredAttempt is an attempt of a worker that this Marshal launched and
// that has ended.
func measuredAttempt(t *testing.T, s *MarshalService, provider, model, home string) MarshalDispatch {
	h := driver.NewHandle(driver.Request{Task: marshal.Task{Worker: provider}, Model: model})
	_, m := s.measureWorker(t.Context(), marshal.Native)
	m.Started(processgroup.Reference{})
	h.Complete()
	m.follow(h)
	<-m.ended
	return MarshalDispatch{Handle: h, codexHomeID: home, measured: m}
}

func limitFixture(t *testing.T) *MarshalService {
	t.Helper()
	s, _ := marshalFixture(t, 1)
	s.ProjectID = localProjectID // As in the program: one project per store.
	s.runtime = &Runtime{store: s.Store}
	return s
}

func TestMeasurementOfALimit(t *testing.T) {
	s := limitFixture(t)
	first := measuredAttempt(t, s, "claude", "synthetic-model", "")
	s.measureLimitHit(first, marshal.HandIn{}, "usage limit reached")
	time.Sleep(20 * time.Millisecond)
	// An imported result shows nothing about the provider.
	s.measureLimitOver(t.Context(), MarshalDispatch{Handle: first.Handle}, marshal.HandIn{})
	// Nor does a worker that was running before the limit.
	s.measureLimitOver(t.Context(), first, marshal.HandIn{})
	s.measureLimitOver(t.Context(), measuredAttempt(t, s, "claude", "another-model", ""), marshal.HandIn{})
	if got := measuredRows(t, s, store.MeasuredLimit); len(got) != 0 {
		t.Fatalf("measured %+v", got)
	}
	s.measureLimitOver(t.Context(), measuredAttempt(t, s, "claude", "synthetic-model", ""), marshal.HandIn{})
	got := measuredRows(t, s, store.MeasuredLimit)
	if len(got) != 1 || got[0].Subject != "claude" || got[0].Limit.Model != "synthetic-model" || got[0].Limit.By != "worker" || got[0].Limit.Waited < 20*time.Millisecond {
		t.Fatalf("measured %+v", got)
	}
}

func TestMeasurementTakesNoHungWorkerForALimit(t *testing.T) {
	s := limitFixture(t)
	s.measureLimitHit(measuredAttempt(t, s, "claude", "m", ""), marshal.HandIn{}, "Worker stalled: no output or worktree change for 10m0s")
	s.measureLimitOver(t.Context(), measuredAttempt(t, s, "claude", "m", ""), marshal.HandIn{})
	if got := measuredRows(t, s, store.MeasuredLimit); len(got) != 0 {
		t.Fatalf("measured %+v", got)
	}
}

func TestMeasurementOfALimitByTheProvidersReadings(t *testing.T) {
	s := limitFixture(t)
	jobs := []QuotaJob{{Provider: "codex", Home: "/homes/a"}, {Provider: "codex", Home: "/homes/b"}}
	poll := &PollingService{runtime: s.runtime}
	home := usage.CodexHomeID("/homes/a")
	s.measureLimitHit(measuredAttempt(t, s, "codex", "synthetic-model", home), marshal.HandIn{}, "usage limit reached")
	reading := func(left float64, resets time.Time) usage.Quota {
		return usage.Quota{Known: true, AsOf: time.Now(), Windows: []usage.Window{{Label: "wk", LeftPercent: left, ResetsAt: resets}}}
	}
	later := time.Now().Add(time.Hour)
	poll.measureLimitReading(jobs[0], reading(0, later))
	// The time it was to end has passed: nothing shows yet that it did.
	poll.measureLimitReading(jobs[0], reading(0, time.Now().Add(-time.Minute)))
	poll.measureLimitReading(jobs[1], reading(90, later)) // another account
	stale := reading(90, later)
	stale.Stale = true
	poll.measureLimitReading(jobs[0], stale)
	poll.measureLimitReading(jobs[0], usage.Quota{AsOf: time.Now(), Err: "no answer"})
	// A new report that still holds a figure from before the limit.
	mixed := reading(90, later)
	mixed.Windows[0].ObservedAt = time.Now().Add(-time.Hour)
	poll.measureLimitReading(jobs[0], mixed)
	time.Sleep(200 * time.Millisecond) // Saved beside the reading, not in it.
	if got := measuredRows(t, s, store.MeasuredLimit); len(got) != 0 {
		t.Fatalf("measured %+v", got)
	}
	poll.measureLimitReading(jobs[0], reading(100, later))
	waitFor(t, "the limit's measurement", func() bool { return len(measuredRows(t, s, store.MeasuredLimit)) == 1 })
	if got := measuredRows(t, s, store.MeasuredLimit)[0]; got.Subject != "codex" || got.Limit.By != "reading" || strings.Contains(got.Limit.Model+got.Subject, home) {
		t.Fatalf("measured %+v", got)
	}
}

// The whole way: a worker that stops at a limit starts the measurement.
func TestMeasurementStartsWhenAWorkerStopsAtALimit(t *testing.T) {
	s := measuredNativeRun(t, "echo 'Error: usage limit reached' >&2; exit 1")
	providerHealth.Reset()
	t.Cleanup(providerHealth.Reset)
	d, err := s.Dispatch(t.Context(), "run", "a", "brief")
	if err != nil {
		t.Fatal(err)
	}
	s.runtime = &Runtime{store: s.Store} // Keeps the open limits; it has no models to dispatch with.
	handin, _ := s.CollectHandIn(t.Context(), "run", d)
	if got := measuredRows(t, s, store.MeasuredWorker); len(got) != 1 || got[0].Worker.Finished {
		t.Fatalf("worker %+v", got)
	}
	s.measureLimitOver(t.Context(), measuredAttempt(t, s, "worker", measuredModel(d, handin), d.codexHomeID), marshal.HandIn{})
	if got := measuredRows(t, s, store.MeasuredLimit); len(got) != 1 {
		t.Fatalf("limit %+v", got)
	}
}
