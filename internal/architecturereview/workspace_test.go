package architecturereview

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestReviewWorkspaceReadOnlyProjection(t *testing.T) {
	proposal := json.RawMessage(`{"title":"Workspace","purpose":"Inspect work","components":[
		{"id":"area","name":"Area","responsibility":"Group the task lifecycle","technology":"","files":[]},
		{"id":"model","name":"Model","responsibility":"Track task state","technology":"Go","files":["internal/model"],"parent":"area"},
		{"id":"store","name":"Store","responsibility":"Persist work","technology":"Go","files":["internal/store"],"parent":"area"}],
		"connections":[{"id":"persist","source":"model","target":"store","label":"Task state","protocol":""}],
		"constraints":[]}`)
	layouts, err := GenericLayouts(proposal)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "features.yaml"), []byte("features:\n- id: task-state\n  name: Track task state\n  component: model\n  status: works\n"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	r, err := New(Config{
		Context: t.Context(), Project: "fixture", ArchitectureID: "architecture-fixture",
		StateDir: filepath.Join(root, "state"), CodeRoot: root, Proposal: proposal, Layouts: layouts,
		History: func(_ context.Context, revision int64) (json.RawMessage, error) {
			return json.Marshal(map[string]any{"revision": revision, "architecture": proposalFixture()})
		},
		WorkspaceEvidence: func(_ context.Context, c projectcontext.Contract) ([]aw.Finding, aw.Records, string) {
			calls++
			var records aw.Records
			records.Seed(c)
			reviewer := aw.Reviewer([]string{"internal/model/task.go:42:model: check guard"})[0]
			reviewer.Status = "fixing"
			f, err := records.Observe(reviewer)
			if err != nil {
				t.Fatal(err)
			}
			records.Findings[f.ID] = f
			checks := aw.Conformance([]archconform.Finding{{Kind: "outside_task", File: "internal/store/state.go", Part: "store"}})
			checks = append(checks, aw.Finding{Title: "Check payload", Edge: "model--store", Source: "reviewer", Severity: "info"})
			return checks, records, ""
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	before := mustState(r)
	digest := stateFixture(t, r)["digest"]
	const token = "fixture-token-for-workspace"
	handler := r.Handler(token)
	request := func(method, path, authorization string, code int) *httptest.ResponseRecorder {
		t.Helper()
		q := httptest.NewRequest(method, path, nil)
		q.Host = "localhost"
		if authorization != "" {
			q.Header.Set("Authorization", authorization)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, q)
		if out.Code != code {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, out.Code, code, out.Body)
		}
		return out
	}
	request(http.MethodGet, "/api/workspace?token="+token, "", http.StatusForbidden)
	request(http.MethodGet, "/api/workspace", token, http.StatusForbidden)
	request(http.MethodPost, "/api/workspace", "Bearer "+token, http.StatusMethodNotAllowed)
	request(http.MethodGet, "/api/workspace?revision=0", "Bearer "+token, http.StatusBadRequest)
	if calls != 0 {
		t.Fatal("a denied request read live evidence")
	}
	live := request(http.MethodGet, "/api/workspace", "Bearer "+token, http.StatusOK)
	var view workspaceView
	if err := json.Unmarshal(live.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Digest != digest || view.Revision != 0 || len(view.Logic.Layouts["Task actor lanes"].Nodes) == 0 || len(view.Logic.Layouts["Task state machine · developer"].Edges) == 0 || len(view.Logic.Links["model"]) == 0 {
		t.Fatalf("workspace drawing: %+v", view.Logic)
	}
	if f := view.Findings["model"]; len(f) != 1 || f[0].Source != "reviewer" || f[0].Evidence != "internal/model/task.go:42" || f[0].Status != "fixing" {
		t.Fatalf("model findings: %+v", f)
	}
	if len(view.Findings["persist"]) != 1 || len(view.Findings["model--store"]) != 0 || len(view.Findings["store"]) != 1 || len(view.Areas["area"]) != 3 {
		t.Fatalf("edge, block and area findings: %+v, %+v", view.Findings, view.Areas)
	}
	if f := view.Functions["model"]; len(f) != 1 || f[0].Status != "works" {
		t.Fatalf("functions: %+v", f)
	}
	archived := request(http.MethodGet, "/api/workspace?revision=1", "Bearer "+token, http.StatusOK)
	view = workspaceView{}
	if err := json.Unmarshal(archived.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Revision != 1 || len(view.Logic.Layouts) != 0 || len(view.Findings) != 0 || len(view.Areas) != 0 || len(view.Functions) != 0 || calls != 1 || mustState(r) != before {
		t.Fatalf("history or read-only binding: %+v, evidence reads = %d", view, calls)
	}
	if err := os.Remove(filepath.Join(root, "docs", "features.yaml")); err != nil {
		t.Fatal(err)
	}
	live = request(http.MethodGet, "/api/workspace", "Bearer "+token, http.StatusOK)
	view = workspaceView{}
	if err := json.Unmarshal(live.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Functions) != 0 || view.Notice != "" {
		t.Fatalf("missing optional inventory: functions = %+v, notice = %q", view.Functions, view.Notice)
	}
}

func TestReviewWorkspaceProjectsDeclaredLifecycle(t *testing.T) {
	proposal := json.RawMessage(`{"title":"Workspace","purpose":"Inspect work","components":[
		{"id":"api","name":"API","responsibility":"Receive requests","technology":"Go","files":["api"],"logic":[
			{"id":"retry","component":"api","source":"docs/flow.md","steps":[
				{"id":"pending","label":"Pending","kind":"state","lane":"API","order":0}],
				"transitions":[{"id":"again","from":"pending","to":"pending","guard":"Original request failed"}]}]}],
		"connections":[],"constraints":[]}`)
	layouts, err := GenericLayouts(proposal)
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(Config{
		Context: t.Context(), Project: "fixture", ArchitectureID: "architecture-fixture",
		StateDir: filepath.Join(t.TempDir(), "state"), Proposal: proposal, Layouts: layouts,
		History: func(context.Context, int64) (json.RawMessage, error) {
			return json.Marshal(map[string]any{"architecture": proposal})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range []int64{0, 1} {
		view, err := r.workspace(t.Context(), revision)
		if err != nil {
			t.Fatal(err)
		}
		edges := view.Logic.Layouts["retry"].Edges
		if view.Logic.Sources["retry"] != "docs/flow.md" || !slices.Equal(view.Logic.Links["api"], []string{"retry"}) ||
			len(edges) != 1 || edges[0].Caption != "Original request failed" {
			t.Fatalf("revision %d lost declared lifecycle: %+v", revision, view.Logic)
		}
	}
}

func TestReviewWorkspaceRedactsFindingEvidence(t *testing.T) {
	const (
		privatePath = "fixtures/restricted.go"
		credential  = "example-password"
	)
	proposal := proposalFixture()
	layouts, err := GenericLayouts(proposal)
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(Config{
		Context: t.Context(), Project: "fixture", ArchitectureID: "architecture-fixture",
		StateDir: filepath.Join(t.TempDir(), "state"), Proposal: proposal, Layouts: layouts,
		KnownSecrets: func() []string { return []string{privatePath} },
		WorkspaceEvidence: func(_ context.Context, c projectcontext.Contract) ([]aw.Finding, aw.Records, string) {
			var records aw.Records
			records.Seed(c)
			reviewer := aw.Reviewer([]string{privatePath + ":17:missing: password=" + credential})[0]
			f, err := records.Observe(reviewer)
			if err != nil {
				t.Fatal(err)
			}
			records.Findings[f.ID] = f
			live := aw.Finding{Title: "MARSHAL PROTOCOL fixture excerpt", Evidence: privatePath, Source: "reviewer"}
			return []aw.Finding{live}, records, ""
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	const token = "fixture-token-for-redaction"
	q := httptest.NewRequest(http.MethodGet, "/api/workspace", nil)
	q.Host = "localhost"
	q.Header.Set("Authorization", "Bearer "+token)
	out := httptest.NewRecorder()
	r.Handler(token).ServeHTTP(out, q)
	if out.Code != http.StatusOK {
		t.Fatalf("GET /api/workspace: %d: %s", out.Code, out.Body)
	}
	for _, value := range []string{privatePath, credential, "fixture excerpt"} {
		if strings.Contains(out.Body.String(), value) {
			t.Errorf("workspace exposed %q", value)
		}
	}
	var view workspaceView
	if err := json.Unmarshal(out.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	var stored, live *workspaceFinding
	for i := range view.Areas[""] {
		f := &view.Areas[""][i]
		if f.ID != "" {
			stored = f
		} else {
			live = f
		}
	}
	if stored == nil || !strings.Contains(stored.Title, "password: [REDACTED]") || !strings.HasSuffix(stored.Evidence, ":17") || !strings.Contains(stored.Evidence, "[REDACTED]") {
		t.Fatalf("stored mismatch redaction: %+v", stored)
	}
	if live == nil || live.Title != "[REDACTED]" || !strings.Contains(live.Evidence, "[REDACTED]") {
		t.Fatalf("live finding redaction: %+v", live)
	}
}

func TestReviewWorkspaceKeepsReopenedFindingOpen(t *testing.T) {
	contract := projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "processing"}, {ID: "worker", Parent: "processing", Paths: []string{"worker"}},
	}}
	live := aw.Conformance([]archconform.Finding{{Kind: "undeclared_dependency", File: "worker/task.go", Part: "worker"}})[0]
	for _, status := range []string{"fixed", "verified"} {
		t.Run(status, func(t *testing.T) {
			var records aw.Records
			records.Seed(contract)
			closed := live
			closed.Status = status
			closed, err := records.Observe(closed)
			if err != nil {
				t.Fatal(err)
			}
			records.Findings[closed.ID] = closed
			observations := []aw.Finding{live}
			snapshot := aw.ProjectDiagram(contract, observations)
			mergeWorkspaceFindings(&snapshot, contract, observations, records, nil)
			for _, findings := range [][]aw.Finding{snapshot.Findings["worker"], snapshot.Areas["processing"]} {
				if len(findings) != 1 || findings[0].Status != "open" {
					t.Fatalf("reappearing dependency should be open: %+v", findings)
				}
			}
			if len(snapshot.Areas[""]) != 0 || records.Findings[closed.ID].Status != status {
				t.Fatalf("the live projection retained a closed badge or changed the stored status: %+v", snapshot.Areas)
			}
		})
	}
}

func TestReviewWorkspaceRollsUpFindingsByProposalMembership(t *testing.T) {
	accepted := projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "processing"}, {ID: "delivery", Parent: "group"}, {ID: "group"},
		{ID: "worker", Parent: "processing"}, {ID: "queue", Parent: "processing"}, {ID: "sender", Parent: "delivery"},
	}}
	var records aw.Records
	records.Seed(accepted)
	for _, f := range []aw.Finding{
		{Title: "Worker finding", Part: "worker"},
		{Title: "Processing finding", Area: "processing"},
	} {
		f, err := records.Observe(f)
		if err != nil {
			t.Fatal(err)
		}
		records.Findings[f.ID] = f
	}
	proposal := accepted
	proposal.Components = slices.Clone(accepted.Components)
	proposal.Components[3].Parent = "delivery"
	snapshot := aw.ProjectDiagram(proposal, nil)
	mergeWorkspaceFindings(&snapshot, proposal, nil, records, nil)
	for _, findings := range [][]aw.Finding{snapshot.Findings["worker"], snapshot.Areas["delivery"], snapshot.Areas["group"]} {
		if len(findings) != 1 || findings[0].Title != "Worker finding" {
			t.Fatalf("expected the worker finding on its block and new ancestors: %+v", findings)
		}
	}
	if items := snapshot.Areas["processing"]; len(items) != 1 || items[0].Title != "Processing finding" {
		t.Fatalf("old area should retain only its directly anchored finding: %+v", items)
	}
}
