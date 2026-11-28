package store

import (
	"encoding/json"
	"path/filepath"
	"testing"

	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func workspaceContract() projectcontext.Contract {
	return projectcontext.Contract{ID: "system", Components: []projectcontext.Component{
		{ID: "service", Paths: []string{"src"}}, {ID: "api", Parent: "service", Paths: []string{"src/api"}}, {ID: "data", Parent: "service", Paths: []string{"src/data"}},
	}, Connections: []projectcontext.Connection{{From: "api", To: "data", Carries: "queries"}}}
}
func TestWorkspaceUpgradeReopenAndAliases(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// Exercise the additive upgrade against a database predating this table.
	if _, err = st.db.Exec("DROP TABLE architecture_workspace_records"); err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec("DELETE FROM schema_migrations WHERE version=115"); err != nil {
		t.Fatal(err)
	}
	if err = st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	c := workspaceContract()
	before, _ := json.Marshal(c)
	r, err := st.SeedArchitectureWorkspace(ctx, "p", c)
	if err != nil {
		t.Fatal(err)
	}
	api, _ := r.Resolve("api")
	edge, _ := r.Resolve(projectcontext.ContractConnections(c)[0].ID())
	if api.ID == "" || edge.ID == "" || api.ID == edge.ID {
		t.Fatal(r)
	}
	r, err = st.RenameArchitectureElement(ctx, "p", api.ID, "gateway", r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	newEdge := projectcontext.Connection{From: "gateway", To: "data", Carries: "queries"}
	r, err = st.RenameArchitectureElement(ctx, "p", edge.ID, newEdge.ID(), r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	c.Components[1].ID = "gateway"
	c.Connections[0].From = "gateway"
	r, err = st.SeedArchitectureWorkspace(ctx, "p", c)
	if err != nil {
		t.Fatal(err)
	}
	renamed, _ := r.Resolve("gateway")
	alias, _ := r.Resolve("api")
	if renamed.ID != api.ID || alias.ID != api.ID || renamed.Tombstone {
		t.Fatal("identity lost", r)
	}
	renamedEdge, _ := r.Resolve(newEdge.ID())
	if renamedEdge.ID != edge.ID || renamedEdge.Tombstone {
		t.Fatal("edge identity lost")
	}
	r, err = st.AddArchitectureNote(ctx, "p", "retained-note", api.ID, "Keep historical context", r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	c.Components = c.Components[:1]
	c.Connections = nil
	r, err = st.SeedArchitectureWorkspace(ctx, "p", c)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Elements[api.ID].Tombstone || !r.Elements[edge.ID].Tombstone {
		t.Fatal("removed identities lost")
	}
	raw, _ := json.Marshal(r)
	st.Close()
	st, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err = st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	reopened, err := st.ReadArchitectureWorkspace(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(reopened)
	if string(raw) != string(after) {
		t.Fatal("reopen changed records")
	}
	original, _ := json.Marshal(workspaceContract())
	if string(before) != string(original) {
		t.Fatal("contract changed")
	}
}
func TestWorkspaceMembershipFindingAndNoteValidation(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()
	r, err := st.SeedArchitectureWorkspace(ctx, "p", workspaceContract())
	if err != nil {
		t.Fatal(err)
	}
	api, _ := r.Resolve("api")
	area, _ := r.Resolve("area:service")
	a := r.Areas[area.ID]
	if len(a.Members) < 3 {
		t.Fatal("hierarchy and edge members missing", a)
	}
	for _, members := range [][]aw.Member{{{Kind: "element", ID: "missing"}}, {{Kind: "path", ID: "../secret"}}, {{Kind: "step", ID: api.ID}}, {{Kind: "geometry", ID: "rectangle"}}} {
		if _, err = st.EditArchitectureArea(ctx, "p", area.ID, r.Revision, members); err == nil {
			t.Fatal("invalid members accepted", members)
		}
	}
	r, err = st.EditArchitectureArea(ctx, "p", area.ID, r.Revision, []aw.Member{{Kind: "element", ID: api.ID}, {Kind: "package", ID: "src/api"}})
	if err != nil {
		t.Fatal(err)
	}
	r, err = st.SeedArchitectureWorkspace(ctx, "p", workspaceContract())
	if err != nil || len(r.Areas[area.ID].Members) != 2 {
		t.Fatal("edited members replaced", err)
	}
	f := aw.Finding{ID: "finding", Kind: "boundary", Severity: "warning", Status: "planned", Source: "check", Anchors: []string{api.ID}, Evidence: "src/api/a.go"}
	r, err = st.UpsertArchitectureFinding(ctx, "p", f)
	if err != nil {
		t.Fatal(err)
	}
	revision := r.Revision
	r, err = st.UpsertArchitectureFinding(ctx, "p", f)
	if err != nil || r.Revision != revision {
		t.Fatal("upsert not idempotent", err)
	}
	if r.Findings[f.ID].Status != "planned" {
		t.Fatal("planned became verified")
	}
	f.Anchors = []string{"missing"}
	if _, err = st.UpsertArchitectureFinding(ctx, "p", f); err == nil {
		t.Fatal("invalid anchor accepted")
	}
	r, err = st.AddArchitectureNote(ctx, "p", "request", area.ID, "Check boundary", revision)
	if err != nil {
		t.Fatal(err)
	}
	r, err = st.AddArchitectureNote(ctx, "p", "request", area.ID, "Check boundary", revision)
	if err != nil || len(r.Notes) != 1 {
		t.Fatal("note replay", err)
	}
	if _, err = st.AddArchitectureNote(ctx, "p", "request", area.ID, "Different note", revision); err == nil {
		t.Fatal("request identity reused")
	}
	if _, err = st.AddArchitectureNote(ctx, "p", "second", "missing", "Bad anchor", r.Revision); err == nil {
		t.Fatal("invalid note anchor")
	}
	if _, err = st.AddArchitectureNote(ctx, "p", "second", api.ID, "Stale note", revision); err == nil {
		t.Fatal("stale note accepted")
	}
}
func TestWorkspaceObservationReplay(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()
	c := workspaceContract()
	observations := []aw.Finding{{Title: "boundary", Part: "api", Source: "conformance"}, {Title: "outside", Evidence: "README.md", Source: "conformance"}}
	r, err := st.ObserveArchitectureWorkspace(ctx, "p", c, observations)
	if err != nil {
		t.Fatal(err)
	}
	revision := r.Revision
	r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, observations)
	if err != nil || r.Revision != revision || len(r.Findings) != 2 {
		t.Fatal("observation replay changed records", err, r.Revision, revision)
	}
	for _, f := range r.Findings {
		if f.Part == "api" {
			f.Status = "planned"
			r, err = st.UpsertArchitectureFinding(ctx, "p", f)
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, observations)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Findings {
		if f.Part == "api" && f.Status != "planned" {
			t.Fatal("observation reset disposition")
		}
	}
}

func TestWorkspaceNestedMembershipIsMaterialized(t *testing.T) {
	st := openTestStore(t)
	c := workspaceContract()
	c.Components = append(c.Components, projectcontext.Component{ID: "handler", Parent: "api", Paths: []string{"src/api/handler"}})
	r, err := st.SeedArchitectureWorkspace(t.Context(), "p", c)
	if err != nil {
		t.Fatal(err)
	}
	scope, _ := r.Resolve("area:service")
	handler, _ := r.Resolve("handler")
	element, path := false, false
	for _, m := range r.Areas[scope.ID].Members {
		element = element || (m.Kind == "element" && m.ID == handler.ID)
		path = path || (m.Kind == "path" && m.ID == "src/api/handler")
	}
	if !element || !path {
		t.Fatal("descendant membership was not materialized", r.Areas[scope.ID])
	}
}

func TestWorkspaceFindingLifecycleCASAndReobservation(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err = st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	c := workspaceContract()
	observation := aw.Finding{Kind: "mismatch", Title: "Boundary", Source: "reviewer", Part: "api", Severity: "warning", Status: "open"}
	r, err := st.ObserveArchitectureWorkspace(ctx, "p", c, []aw.Finding{observation})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for key := range r.Findings {
		id = key
	}
	stale := r.Revision
	for _, status := range []string{"planned", "fixing", "fixed", "verified", "open"} {
		evidence := ""
		if status == "fixed" || status == "verified" {
			evidence = "checks/api.log"
		}
		r, err = st.SetArchitectureFindingStatus(ctx, "p", id, status, evidence, r.Revision)
		if err != nil {
			t.Fatal(err)
		}
		r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, []aw.Finding{observation})
		if err != nil || r.Findings[id].Status != status {
			t.Fatalf("lost %s: %+v %v", status, r, err)
		}
		if evidence != "" && r.Findings[id].Evidence != evidence {
			t.Fatal("closure evidence overwritten")
		}
	}
	if _, err = st.SetArchitectureFindingStatus(ctx, "p", id, "planned", "", stale); err == nil {
		t.Fatal("stale revision accepted")
	}
	for _, status := range []string{"verified", "fixed", "invalid"} {
		if _, err = st.SetArchitectureFindingStatus(ctx, "p", id, status, "", r.Revision); err == nil {
			t.Fatalf("accepted %s without evidence", status)
		}
	}
}
