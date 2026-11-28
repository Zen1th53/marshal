package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// Both paths read the same persisted fixture; no generated snapshot is used as
// the expectation. Reopening also catches accidental dependence on live state.
func TestQuerySnapshotSavedFixtureParity(t *testing.T) {
	ctx := t.Context()
	var fixture struct {
		Run     marshal.Run
		Profile model.HarnessProfile
		Memory  model.MemoryRecordV2
		Goal    model.GoalContract
	}
	data, err := os.ReadFile("testdata/control_queries.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "queries.db")
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = st.InitProject(ctx, model.Project{ID: "queries", Repository: "/queries", DefaultBranch: "main", PackVersion: "6.0.0"}); err != nil {
		t.Fatal(err)
	}
	fixture.Run.Settings = marshal.DefaultSettings()
	for _, err := range []error{
		st.SaveMarshalState(ctx, "queries", "run-queries", fixture.Run, 0, nil, nil, 0),
		st.SaveHarnessProfile(ctx, fixture.Profile), st.WriteMemoryV2(ctx, fixture.Memory), st.SaveGoalContract(ctx, fixture.Goal, 0),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.SetMarshalHandIn(ctx, "run-queries", "task-a", 1, marshal.HandIn{Provider: "codex", Claims: []string{"saved evidence is visible"}, ResultCommit: "saved"}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.SetMarshalReview(ctx, "run-queries", "task-a", 1, marshal.Review{Verdict: marshal.VerdictReturn, Reviewer: "marshal", Reasons: []string{"needs evidence"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.Append(ctx, events.Event{ID: "query-egress", Type: events.EventTypeNetworkEgressAttempt, Subject: "queries", RunID: "run-queries", At: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), Data: map[string]any{"endpoint": "example.com:443", "reason": "outside manifest"}}); err != nil {
		t.Fatal(err)
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	client := NewStoreControlAdapter(nil, st)
	limits := viewdata.MemoryOverviewLimits{Queue: 20, Recalls: 8}
	queryParity(t, client, control.MemoryOverview{ProjectID: "queries", Limits: limits}, func() (viewdata.MemoryOverview, error) { return st.MemoryOverview(ctx, "queries", limits) }, func(s control.Snapshot) viewdata.MemoryOverview { return s.MemoryOverview })
	queryParity(t, client, control.MemoryRecord{ProjectID: "queries", ID: fixture.Memory.ID}, func() (model.MemoryRecordV2, error) { return st.GetMemoryV2(ctx, "queries", fixture.Memory.ID) }, func(s control.Snapshot) model.MemoryRecordV2 { return s.MemoryRecord })
	at := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	queryParity(t, client, control.ProviderOverview{ProjectID: "queries", At: at}, func() ([]viewdata.ProviderStatus, error) { return st.ProviderOverview(ctx, "queries", at) }, func(s control.Snapshot) []viewdata.ProviderStatus { return s.ProviderOverview })
	for _, id := range []string{"run-queries", "missing", ""} {
		t.Run("run="+id, func(t *testing.T) {
			queryParity(t, client, control.PlanOverview{RunID: id}, func() (viewdata.PlanOverview, error) { return st.PlanOverview(ctx, id) }, func(s control.Snapshot) viewdata.PlanOverview { return s.PlanOverview })
			queryParity(t, client, control.VerifyOverview{RunID: id}, func() (viewdata.VerifyOverview, error) { return st.VerifyOverview(ctx, id) }, func(s control.Snapshot) viewdata.VerifyOverview { return s.VerifyOverview })
			queryParity(t, client, control.SecurityOverview{ProjectID: "queries", RunID: id}, func() (viewdata.SecurityOverview, error) { return st.SecurityOverview(ctx, "queries", id) }, func(s control.Snapshot) viewdata.SecurityOverview { return s.SecurityOverview })
		})
	}
	queryParity(t, client, control.ActiveGoal{SessionID: fixture.Goal.SessionID}, func() (model.GoalContract, error) { return st.GetActiveGoalContract(ctx, fixture.Goal.SessionID) }, func(s control.Snapshot) model.GoalContract { return s.ActiveGoal })
	queryParity(t, client, control.GoalRevision{ID: fixture.Goal.ID, Revision: 1}, func() (model.GoalContract, error) { return st.GetGoalContract(ctx, fixture.Goal.ID, 1) }, func(s control.Snapshot) model.GoalContract { return s.GoalRevision })
	// Mutating a returned nested map/slice must never change future reads.
	first, err := client.Snapshot(ctx, control.MemoryOverview{ProjectID: "queries", Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	first.MemoryOverview.Counts.ByKindLife["semantic"]["candidate"] = 99
	again, err := client.Snapshot(ctx, control.MemoryOverview{ProjectID: "queries", Limits: limits})
	if err != nil || again.MemoryOverview.Counts.ByKindLife["semantic"]["candidate"] != 1 {
		t.Fatalf("aliased memory: %+v %v", again.MemoryOverview, err)
	}
}

func queryParity[T any](t *testing.T, client control.Client, q control.Query, legacy func() (T, error), selectResult func(control.Snapshot) T) {
	t.Helper()
	want, wantErr := legacy()
	snapshot, gotErr := client.Snapshot(t.Context(), q)
	if !reflect.DeepEqual(selectResult(snapshot), want) {
		t.Fatalf("%T snapshot differs:\ngot %#v\nwant %#v", q, selectResult(snapshot), want)
	}
	if (wantErr == nil) != (gotErr == nil) || wantErr != nil && wantErr.Error() != gotErr.Error() {
		t.Fatalf("%T errors: got %v want %v", q, gotErr, wantErr)
	}
	for _, sentinel := range []error{model.ErrNotFound, model.ErrInvalid, context.Canceled} {
		if errors.Is(gotErr, sentinel) != errors.Is(wantErr, sentinel) {
			t.Fatalf("%T lost error identity: %v", q, gotErr)
		}
	}
}

func TestQueryProviderCatalogIsolation(t *testing.T) {
	binary := "fixture-query-provider"
	key := "codex\x00" + binary
	catalog := providers.Catalog{Default: "saved-model", Models: []providers.Model{{ID: "saved-model", Efforts: []string{"high"}}}}
	providerModelsCache.Lock()
	providerModelsCache.rows[key] = providerModelsRow{at: time.Now(), catalog: catalog}
	providerModelsCache.Unlock()
	t.Cleanup(func() {
		providerModelsCache.Lock()
		delete(providerModelsCache.rows, key)
		providerModelsCache.Unlock()
	})
	client := NewControlAdapter(nil)
	q := control.NativeProviderModels{Name: "codex", Binary: binary}
	first, err := client.Snapshot(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.NativeProviderModels, catalog) {
		t.Fatalf("catalog parity: %#v", first.NativeProviderModels)
	}
	first.NativeProviderModels.Models[0].Efforts[0] = "changed"
	next, err := client.Snapshot(t.Context(), q)
	if err != nil || next.NativeProviderModels.Models[0].Efforts[0] != "high" {
		t.Fatalf("aliased provider cache: %#v %v", next.NativeProviderModels, err)
	}
}
