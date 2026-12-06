package architectureworkspace

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func fixture() projectcontext.Contract {
	return projectcontext.Contract{FormatVersion: 1, Revision: 1, Project: projectcontext.ProjectBinding{CanonicalID: "repository", StorageID: "repository"}, Invariants: []string{"Preserve boundaries"}, ID: "system", Purpose: "Serve requests", Components: []projectcontext.Component{
		{ID: "service", Responsibility: "serve", Paths: []string{"src"}},
		{ID: "api", Parent: "service", Responsibility: "requests", Paths: []string{"src/api"}, Dependencies: []string{"data"}},
		{ID: "data", Parent: "service", Responsibility: "storage", Paths: []string{"src/data"}},
	}, Connections: []projectcontext.Connection{{From: "api", To: "data", Carries: "queries"}}}
}
func TestProjectionAnchorsAndRollups(t *testing.T) {
	c := fixture()
	edge := projectcontext.ContractChanges(c, c).Connections[0].ID()
	file := Finding{Title: "file issue", Evidence: "src/api/main.go:12", Source: "reviewer"}
	observations := []Finding{file, file, {Title: "edge issue", Edge: edge}, {Title: "area issue", Area: "service"}, {Title: "unknown", Evidence: "elsewhere.go"}}
	got, err := Project(c, observations)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Findings["api"]) != 1 || len(got.Findings[edge]) != 1 || len(got.Areas[""]) != 1 || len(got.Findings[""]) != 0 {
		t.Fatalf("anchors: %#v", got.Findings)
	}
	if len(got.Areas["service"]) != 3 {
		t.Fatalf("rollup double counts: %#v", got.Areas)
	}
	if len(got.Layouts) != 2 {
		t.Fatalf("missing hierarchy views: %#v", got.Layouts)
	}
}

func TestProjectCompoundContractWithLifecycle(t *testing.T) {
	c := fixture()
	c.Connections[0].Protocol, c.Connections[0].Access = "SQL", "R"
	c.Logic = []projectcontext.Lifecycle{{
		ID: "query", Component: "api", Source: "docs/query.md",
		Steps: []projectcontext.LifecycleStep{
			{ID: "ready", Label: "Ready", Kind: "state", Lane: "API", Order: 0},
			{ID: "read", Label: "Run query", Kind: "step", Lane: "API", Order: 1},
		},
		Transitions: []projectcontext.LifecycleEdge{{ID: "run", From: "ready", To: "read", Guard: "Valid filter"}},
	}}
	c, err := c.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Project(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if edges := s.Layouts["sub:service"].Edges; len(edges) != 1 || edges[0].Caption != "queries · SQL · R" {
		t.Fatalf("connection detail lost: %#v", edges)
	}
	v := s.Logic
	if links := v.Links["api"]; len(links) != 1 || links[0] != "query" || v.Sources["query"] != "docs/query.md" {
		t.Fatalf("missing Hybrid link or lifecycle source: %#v", v)
	}
	layout := v.Layouts["query"]
	if len(layout.Nodes) != 2 || len(layout.Edges) != 1 || layout.Edges[0].Caption != "Valid filter" || v.Labels[layout.Nodes[1].ID] != "Run query" {
		t.Fatalf("lifecycle detail lost: %#v", layout)
	}
	if ends := v.Ends[layout.Edges[0].ID]; ends != [2]string{"logic:query:step:ready", "logic:query:step:read"} {
		t.Fatalf("transition ends lost: %#v", v.Ends)
	}
}

// Every details field goes through the redactor; element IDs stay keys.
func TestRedactDetailsCoversEveryDetailField(t *testing.T) {
	c := fixture()
	c.Components[1].Responsibility = "calls with key SECRET-VALUE"
	c.Components[1].Paths = []string{"src/api/SECRET-VALUE"}
	c.Connections[0].Carries = "SECRET-VALUE rows"
	c.Logic = []projectcontext.Lifecycle{{ID: "query", Component: "api", Source: "docs/query.md",
		Steps:       []projectcontext.LifecycleStep{{ID: "a", Label: "A", Kind: "state", Lane: "API"}, {ID: "b", Label: "B", Kind: "state", Lane: "API", Order: 1}},
		Transitions: []projectcontext.LifecycleEdge{{ID: "go", From: "a", To: "b"}}}}
	c, err := c.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Project(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.RedactDetails(func(text string) string { return strings.ReplaceAll(text, "SECRET-VALUE", "[redacted]") })
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), "SECRET-VALUE") {
		t.Fatalf("secret left in the snapshot: %s", raw)
	}
	if got := s.Parts["api"]; got.Purpose != "calls with key [redacted]" || got.Files[0] != "src/api/[redacted]" {
		t.Fatalf("part not redacted: %#v", got)
	}
	marked := 0
	s.RedactDetails(func(text string) string { marked++; return text })
	if marked == 0 || len(s.Logic.Ends) == 0 {
		t.Fatalf("logic ends not passed through the redactor")
	}
}

// The details panel of a selected element reads purpose, files, kind and the
// ends of each connection from the snapshot.
func TestProjectionCarriesElementDetails(t *testing.T) {
	c := fixture()
	s, err := Project(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	api := s.Parts["api"]
	if api.Kind != "component" || api.Purpose != "requests" || len(api.Files) != 1 || api.Files[0] != "src/api" || api.Parent != "service" {
		t.Fatalf("part details: %#v", api)
	}
	if s.Parts["service"].Kind != "area" {
		t.Fatalf("parent part is not an area: %#v", s.Parts["service"])
	}
	edge := c.Connections[0].ID()
	if got := s.Connections[edge]; got.From != "api" || got.To != "data" || got.Carries != "queries" {
		t.Fatalf("connection details: %#v", s.Connections)
	}
}
func TestConformanceAndReviewer(t *testing.T) {
	findings := Conformance([]archconform.Finding{{Kind: "outside_task", Part: "data", File: "src/data/a.go"}})
	findings = append(findings, Reviewer([]string{"src/api/a.go:api: wrong boundary"})...)
	got, err := Project(fixture(), findings)
	if err != nil {
		t.Fatal(err)
	}
	if got.Findings["data"][0].Source != "conformance" || got.Findings["api"][0].Source != "reviewer" {
		t.Fatal(got)
	}
}

func TestLegacyContractDigestGolden(t *testing.T) {
	c := fixture()
	before, err := c.CanonicalDigest()
	if err != nil {
		t.Fatal(err)
	}
	if before != "sha256:aeb76599b716b9767065cfe738ca7a3742fb270da905644fd5413e139cc18a50" {
		t.Fatalf("legacy digest: %s", before)
	}
	if _, err := Project(c, []Finding{{Title: "issue", Part: "api"}}); err != nil {
		t.Fatal(err)
	}
	after, err := c.CanonicalDigest()
	if err != nil || after != before {
		t.Fatal("projection mutated contract", after, err)
	}
}

func TestReviewerLineEvidenceAndMissingPart(t *testing.T) {
	observations := Reviewer([]string{"src/api/a.go:12:api: boundary mismatch", "src/data/a.go:missing: another mismatch"})
	got, err := Project(fixture(), observations)
	if err != nil {
		t.Fatal(err)
	}
	if got.Findings["api"][0].Evidence != "src/api/a.go:12" {
		t.Fatal(got)
	}
	if len(got.Findings["data"]) != 1 {
		t.Fatal("file ownership was lost", got)
	}
}

func TestAreaOwnershipAndMembership(t *testing.T) {
	got, err := Project(fixture(), []Finding{{Title: "area file", Evidence: "src/README.md"}, {Title: "root", Evidence: "README.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Areas["service"]) != 1 || len(got.Areas[""]) != 1 || len(got.Findings) != 0 || len(got.Members["service"]) != 2 {
		t.Fatal(got)
	}
}

func TestNestedAreasAndRootFallback(t *testing.T) {
	c := fixture()
	c.Components = append(c.Components,
		projectcontext.Component{ID: "clients", Paths: []string{"clients"}},
		projectcontext.Component{ID: "web", Parent: "clients", Paths: []string{"clients/web"}},
		projectcontext.Component{ID: "mobile", Parent: "clients", Paths: []string{"clients/mobile"}},
		projectcontext.Component{ID: "worker", Parent: "service", Paths: []string{"src/worker"}},
		projectcontext.Component{ID: "jobs", Parent: "worker", Paths: []string{"src/worker/jobs"}},
	)
	edge := projectcontext.ContractConnections(c)[0].ID()
	got, err := Project(c, []Finding{
		{Title: "component", Evidence: "clients/web/app.ts"},
		{Title: "edge", Edge: edge},
		{Title: "area", Evidence: "src/worker/README.md"},
		{Title: "explicit nested area", Part: "worker"},
		{Title: "root", Evidence: "README.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Findings["web"]) != 1 || len(got.Findings[edge]) != 1 || len(got.Areas["worker"]) != 2 || len(got.Areas["service"]) != 3 || len(got.Areas[""]) != 1 {
		t.Fatal(got)
	}
	if len(got.Members["clients"]) != 2 || len(got.Members["worker"]) != 1 {
		t.Fatal(got.Members)
	}
	for id := range got.Areas {
		if _, ok := got.Members[id]; !ok {
			t.Fatalf("area %q has no explicit membership", id)
		}
	}
}

// A compiled architecture's details say where each statement comes from:
// what Marshal extracted and what a model stated. The labels pass through
// redaction; the imported names are redacted like any other text.
func TestCompiledDetailsKeepTheirLabelsThroughRedaction(t *testing.T) {
	c := projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, ID: "shop", Revision: 1, Purpose: "A shop", ExplicitDependencies: true,
		Project:  projectcontext.ProjectBinding{CanonicalID: "repository", StorageID: "repository"},
		Compiled: &projectcontext.Compiled{Engine: 1, Snapshot: "sha256:x"}, Invariants: []string{"orders are never lost"},
		Components: []projectcontext.Component{
			{ID: "web", Responsibility: "Serve pages", Paths: []string{"web"}, Dependencies: []string{"store"}, SourceFiles: 3},
			{ID: "store", Responsibility: "Keep orders", Paths: []string{"store"}, SourceFiles: 2},
			{ID: "mail", Responsibility: "Send receipts", Paths: []string{"mail"}, SourceFiles: 1},
		},
		Connections: []projectcontext.Connection{
			{From: "web", To: "store", Carries: "SaveOrder, SECRET-VALUE", Protocol: "import", Kind: projectcontext.ConnectionImport},
			{From: "store", To: "mail", Carries: "receipt requests", Protocol: "queue", Access: "W", Kind: projectcontext.ConnectionRuntime},
		}}
	c, err := c.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	s := ProjectDiagram(c, nil)
	s.RedactDetails(func(text string) string { return strings.ReplaceAll(text, "SECRET-VALUE", "[redacted]") })
	if got := s.Connections["web--store"]; got.Origin != projectcontext.OriginExtracted || got.Imports != "SaveOrder, [redacted]" || got.Stated || got.Carries != "" {
		t.Fatalf("extracted connection lost its label: %#v", got)
	}
	if got := s.Connections["store--mail"]; got.Origin != projectcontext.OriginStated || !got.Stated || got.Carries != "receipt requests" || got.Imports != "" {
		t.Fatalf("stated connection lost its label: %#v", got)
	}
	if got := s.Parts["web"]; !got.Compiled || got.SourceFiles != 3 {
		t.Fatalf("part lost the compiled mark: %#v", got)
	}
}
