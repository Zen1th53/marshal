package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

var measuredAt = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

func syntheticCheck(subject string, ran time.Duration) Measurement {
	return Measurement{Kind: MeasuredCheck, Subject: subject, At: measuredAt, Check: &CheckMeasurement{Purpose: "hand-in", Ran: ran, ExitZero: true}}
}

func syntheticWorker() Measurement {
	return Measurement{Kind: MeasuredWorker, Subject: "codex", At: measuredAt, Worker: &WorkerMeasurement{Model: "synthetic/model-1", Mode: "native", Finished: true,
		Printed: true, LongestSilence: time.Minute, EndSilence: time.Second, PeakMemory: 5 << 30, MemoryLooks: 4}}
}

func syntheticLimit() Measurement {
	return Measurement{Kind: MeasuredLimit, Subject: "claude", At: measuredAt, Limit: &LimitMeasurement{Waited: 3 * time.Hour, Within: time.Minute, By: "reading"}}
}

func recordMeasured(t *testing.T, s *Store, m Measurement) {
	t.Helper()
	if err := s.RecordMeasurement(t.Context(), "p", m); err != nil {
		t.Fatal(err)
	}
}

func readMeasured(t *testing.T, s *Store, kind MeasurementKind, subject string) []Measurement {
	t.Helper()
	got, err := s.Measurements(t.Context(), "p", kind, subject)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestMeasurementsSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	if err := os.WriteFile(path, migratedTemplate(t), 0o600); err != nil {
		t.Fatal(err)
	}
	s := openStoreFile(t, path)
	wanted := []Measurement{syntheticCheck("abc123", 90*time.Second), syntheticWorker(), syntheticLimit()}
	for _, m := range wanted {
		recordMeasured(t, s, m)
	}
	s = openStoreFile(t, path)
	for _, want := range wanted {
		want.Edition = map[bool]string{true: "default", false: "governed"}[marshal.ManualSafeguardsOptional]
		if got := readMeasured(t, s, want.Kind, ""); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Fatalf("read %+v, want %+v", got, want)
		}
	}
	if got := readMeasured(t, s, MeasuredWorker, "agy"); got == nil || len(got) != 0 {
		t.Fatalf("a provider without measurements: %+v", got)
	}
	if other, err := s.Measurements(t.Context(), "another", MeasuredWorker, ""); err != nil || len(other) != 0 {
		t.Fatalf("another project: %+v, %v", other, err)
	}
}

func TestMeasurementsAreBounded(t *testing.T) {
	s := openTestStore(t)
	recordMeasured(t, s, syntheticLimit())
	recordMeasured(t, s, syntheticCheck("rare", time.Hour))
	for i := range MaxMeasurementsPerSubject + 20 {
		recordMeasured(t, s, syntheticCheck("often", time.Duration(i)))
	}
	often := readMeasured(t, s, MeasuredCheck, "often")
	if len(often) != MaxMeasurementsPerSubject || often[0].Check.Ran != MaxMeasurementsPerSubject+19 || often[len(often)-1].Check.Ran != 20 {
		t.Fatalf("%d kept, newest %v", len(often), often[0].Check.Ran)
	}
	if len(readMeasured(t, s, MeasuredCheck, "rare")) != 1 || len(readMeasured(t, s, MeasuredLimit, "")) != 1 {
		t.Fatal("a check that runs often pushed out others")
	}
	// Many different checks are bounded together.
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
		INSERT INTO local_measurements SELECT 'p', 1000+i, 'check', 's'||i, d.data_json
		FROM n, local_measurements d WHERE d.kind='check' AND d.subject='rare'`, MaxMeasurementsPerKind); err != nil {
		t.Fatal(err)
	}
	recordMeasured(t, s, syntheticCheck("last", time.Second))
	if n := queryInt(t, s.db, "SELECT count(*) FROM local_measurements WHERE kind='check'"); n != MaxMeasurementsPerKind {
		t.Fatalf("%d checks kept", n)
	}
	if got := readMeasured(t, s, MeasuredCheck, ""); got[0].Subject != "last" {
		t.Fatalf("the newest was dropped: %+v", got[0])
	}
	if len(readMeasured(t, s, MeasuredLimit, "")) != 1 {
		t.Fatal("checks pushed out a limit")
	}
}

func TestMeasurementRefusesWhatDoesNotBelong(t *testing.T) {
	s := openTestStore(t)
	change := func(m Measurement, edit func(*Measurement)) Measurement { edit(&m); return m }
	const private = "/home/synthetic-person/secret"
	for name, m := range map[string]Measurement{
		"no part":          {Kind: MeasuredCheck, Subject: "a", At: measuredAt},
		"two parts":        change(syntheticCheck("a", 1), func(m *Measurement) { m.Limit = syntheticLimit().Limit }),
		"another kind":     change(syntheticCheck("a", 1), func(m *Measurement) { m.Kind = MeasuredWorker }),
		"no time":          change(syntheticCheck("a", 1), func(m *Measurement) { m.At = time.Time{} }),
		"a command":        syntheticCheck("go test ./...", 1),
		"a path":           syntheticCheck(private, 1),
		"an account":       syntheticCheck("person@example.com", 1),
		"a path as model":  change(syntheticWorker(), func(m *Measurement) { m.Worker.Model = private }),
		"negative":         syntheticCheck("a", -1),
		"impossibly long":  syntheticCheck("a", 400*24*time.Hour),
		"unknown cut":      change(syntheticCheck("a", 1), func(m *Measurement) { m.Check.Cut = private }),
		"memory, no look":  change(syntheticWorker(), func(m *Measurement) { m.Worker.MemoryLooks = 0 }),
		"look, no memory":  change(syntheticWorker(), func(m *Measurement) { m.Worker.PeakMemory = 0 }),
		"ended before hit": change(syntheticLimit(), func(m *Measurement) { m.Limit.Within = 4 * time.Hour }),
		"unknown proof":    change(syntheticLimit(), func(m *Measurement) { m.Limit.By = private }),
	} {
		if err := s.RecordMeasurement(t.Context(), "p", m); !errors.Is(err, model.ErrInvalid) || strings.Contains(err.Error(), "synthetic-person") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.RecordMeasurement(t.Context(), "", syntheticLimit()); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("no project: %v", err)
	}
	if n := queryInt(t, s.db, "SELECT count(*) FROM local_measurements"); n != 0 {
		t.Fatalf("%d refused measurements were kept", n)
	}
}

func TestMeasurementConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	if err := os.WriteFile(path, migratedTemplate(t), 0o600); err != nil {
		t.Fatal(err)
	}
	stores := []*Store{openStoreFile(t, path), openStoreFile(t, path), openStoreFile(t, path)}
	var wait sync.WaitGroup
	for i, s := range stores {
		wait.Go(func() {
			for range 15 {
				if err := s.RecordMeasurement(t.Context(), "p", syntheticCheck(fmt.Sprint("writer", i), time.Second)); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wait.Wait()
	if n := queryInt(t, stores[0].db, "SELECT count(*) FROM local_measurements"); n != 45 {
		t.Fatalf("%d of 45 kept", n)
	}
}

func TestMeasurementFailedWriteLeavesNothing(t *testing.T) {
	s := openTestStore(t)
	for range MaxMeasurementsPerSubject {
		recordMeasured(t, s, syntheticCheck("a", time.Second))
	}
	if _, err := s.db.Exec(`CREATE TRIGGER synthetic_failure BEFORE DELETE ON local_measurements BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordMeasurement(t.Context(), "p", syntheticCheck("a", time.Hour)); err == nil {
		t.Fatal("the failure was not reported")
	}
	if got := readMeasured(t, s, MeasuredCheck, "a"); len(got) != MaxMeasurementsPerSubject || got[0].Check.Ran != time.Second {
		t.Fatalf("half a write stayed: %d, %+v", len(got), got[0])
	}
}

// A project from a version without measurements keeps its settings, and its
// schema version, so that the older version can still open it.
func TestMeasurementUpgradeOfAnOldProject(t *testing.T) {
	s := openTestStore(t)
	marshalTestProject(t, s)
	settings := marshal.DefaultSettings()
	settings.ReworkLimit++
	if _, err := s.SetMarshalSettingsAs(t.Context(), "p", settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DROP TABLE local_measurements"); err != nil {
		t.Fatal(err)
	}
	before, err := s.GetMarshalSettings(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	ledger, audit := ledgerVersions(t, s), queryInt(t, s.db, "SELECT count(*) FROM audit_events")
	for range 2 {
		if err := s.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		recordMeasured(t, s, syntheticWorker())
	}
	if got := readMeasured(t, s, MeasuredWorker, ""); len(got) != 2 {
		t.Fatalf("a second start lost measurements: %+v", got)
	}
	after, err := s.GetMarshalSettings(t.Context(), "p")
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("settings changed: %+v, %v; want %+v", after, err, before)
	}
	if got := ledgerVersions(t, s); !reflect.DeepEqual(got, ledger) {
		t.Fatalf("schema ledger changed: %v, want %v", got, ledger)
	}
	if n := queryInt(t, s.db, "SELECT count(*) FROM audit_events"); n != audit {
		t.Fatalf("measuring wrote %d audit events", n-audit)
	}
}

func TestMeasurementOfANewerMarshal(t *testing.T) {
	s := openTestStore(t)
	recordMeasured(t, s, syntheticWorker())
	if _, err := s.db.Exec(`INSERT INTO local_measurements VALUES('p', 2, 'worker', 'codex', '{"format":2,"at":"changed type","worker":7}')`); err != nil {
		t.Fatal(err)
	}
	if got := readMeasured(t, s, MeasuredWorker, "codex"); len(got) != 1 || got[0].Worker == nil {
		t.Fatalf("read %+v", got)
	}
}
