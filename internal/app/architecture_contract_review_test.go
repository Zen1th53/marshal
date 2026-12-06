package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// A review built from a project contract carries the contract's own data and
// nothing written by Marshal code, except change metadata and "not described" where the page needs a
// text the contract has none for (connection labels).
func TestContractReviewContainsOnlyContractData(t *testing.T) {
	c := projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, ID: "hello-uz", Revision: 2, Purpose: "Print Salom, NAME!",
		Components: []projectcontext.Component{
			{ID: "cli", Responsibility: "Parse NAME and print the greeting", Paths: []string{"main.go"}, Dependencies: []string{"greet"}},
			{ID: "greet", Responsibility: "Format the greeting", Paths: []string{"greet.go", "greet_test.go"}},
		},
		Invariants: []string{"standard library only"}, ProhibitedChanges: []string{"no network access"}}
	seed, err := contractReviewSeedFor(c, "contract-digest", "Uzbek")
	if err != nil {
		t.Fatal(err)
	}
	var graph map[string]any
	if err := json.Unmarshal(seed.Architecture, &graph); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"title": "hello-uz", "purpose": "Print Salom, NAME!",
		"components": []any{
			map[string]any{"id": "cli", "name": "cli", "responsibility": "Parse NAME and print the greeting", "technology": "", "files": []any{"main.go"}, "dependencies": []any{"greet"}, "change": "new"},
			map[string]any{"id": "greet", "name": "greet", "responsibility": "Format the greeting", "technology": "", "files": []any{"greet.go", "greet_test.go"}, "dependencies": []any{}, "change": "new"},
		},
		"connections":        []any{map[string]any{"id": "cli--greet", "source": "cli", "target": "greet", "label": "not described", "protocol": "", "change": "new"}},
		"base_revision":      float64(0),
		"constraints":        []any{"standard library only"},
		"prohibited_changes": []any{"no network access"},
		"source_contract":    map[string]any{"id": "hello-uz", "revision": float64(2), "digest": "contract-digest"},
	}
	if !reflect.DeepEqual(graph, want) {
		t.Fatalf("contract review graph:\n got %#v\nwant %#v", graph, want)
	}
	var ui struct {
		Language   string `json:"language"`
		Components []struct {
			ID, Name, Responsibility string
		} `json:"components"`
		Connections []struct {
			ID, Label, Caption string
		} `json:"connections"`
	}
	if err := json.Unmarshal(seed.UI, &ui); err != nil {
		t.Fatal(err)
	}
	if ui.Language != "Uzbek" || len(ui.Components) != 2 || ui.Components[0].Name != "cli" || ui.Components[0].Responsibility != c.Components[0].Responsibility || ui.Components[1].Responsibility != c.Components[1].Responsibility {
		t.Fatalf("component display is not the contract's text: %+v", ui)
	}
	if len(ui.Connections) != 1 || ui.Connections[0].Label != "not described" || ui.Connections[0].Caption != "not described" {
		t.Fatalf("connection display invents a label: %+v", ui.Connections)
	}
	if seed.Source != (contractReviewSource{ID: "hello-uz", Revision: 2, Digest: "contract-digest"}) {
		t.Fatalf("source contract: %+v", seed.Source)
	}
	// Every non-empty text the graph shows comes from the contract.
	contractText := map[string]bool{c.ID: true, c.Purpose: true, "contract-digest": true, "cli--greet": true, "new": true, "not described": true}
	for _, v := range c.Components {
		contractText[v.ID], contractText[v.Responsibility] = true, true
		for _, s := range append(append([]string{}, v.Paths...), v.Dependencies...) {
			contractText[s] = true
		}
	}
	for _, s := range append(append([]string{}, c.Invariants...), c.ProhibitedChanges...) {
		contractText[s] = true
	}
	var strayText []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			if x != "" && !contractText[x] {
				strayText = append(strayText, x)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(graph)
	sort.Strings(strayText)
	if len(strayText) != 0 {
		t.Fatalf("contract review shows text the contract does not give: %q", strayText)
	}
}

func TestContractReviewSeedCarriesWholeProjectChanges(t *testing.T) {
	base := projectcontext.Contract{ID: "project", Revision: 4, Purpose: "Keep the whole project", Invariants: []string{"Keep history"}, Components: []projectcontext.Component{
		{ID: "core", Responsibility: "Keep state", Paths: []string{"core"}, Dependencies: []string{"old"}},
		{ID: "old", Responsibility: "Old display", Paths: []string{"old"}},
	}}
	next := base
	next.Revision++
	next.Components = []projectcontext.Component{
		{ID: "core", Responsibility: "Keep state", Paths: []string{"core"}, Dependencies: []string{"new"}},
		{ID: "old", Responsibility: "Old display", Paths: []string{"old"}, Removed: true},
		{ID: "new", Responsibility: "New display", Paths: []string{"new"}},
	}
	seed, err := contractReviewSeedFor(next, "next-digest", "en", base)
	if err != nil {
		t.Fatal(err)
	}
	var graph struct {
		BaseRevision int64                         `json:"base_revision"`
		Components   []struct{ ID, Change string } `json:"components"`
		Connections  []struct{ ID, Change string } `json:"connections"`
	}
	if err := json.Unmarshal(seed.Architecture, &graph); err != nil {
		t.Fatal(err)
	}
	parts, edges := map[string]string{}, map[string]string{}
	for _, part := range graph.Components {
		parts[part.ID] = part.Change
	}
	for _, edge := range graph.Connections {
		edges[edge.ID] = edge.Change
	}
	if graph.BaseRevision != 4 || !reflect.DeepEqual(parts, map[string]string{"core": "existing", "old": "removed", "new": "new"}) || !reflect.DeepEqual(edges, map[string]string{"core--old": "removed", "core--new": "new"}) {
		t.Fatalf("revision changes: %s", seed.Architecture)
	}
}

func TestContractReviewSeedDisplaysConnectionAndLifecycleDetails(t *testing.T) {
	base := projectcontext.Contract{
		ID: "project", Revision: 1, Purpose: "Serve requests",
		Components: []projectcontext.Component{
			{ID: "api", Responsibility: "Handle requests", Paths: []string{"api"}, Dependencies: []string{"store"}},
			{ID: "store", Responsibility: "Persist records", Paths: []string{"store"}},
		},
		Connections: []projectcontext.Connection{{From: "api", To: "store", Carries: "records", Protocol: "SQL", Access: "R"}},
	}
	next := base
	next.Revision++
	next.Connections = []projectcontext.Connection{{From: "api", To: "store", Carries: "records", Protocol: "SQL", Access: "RW"}}
	next.Logic = []projectcontext.Lifecycle{{
		ID: "request", Component: "api", Source: "docs/flow.md",
		Steps: []projectcontext.LifecycleStep{{ID: "ready", Label: "Ready", Kind: "state", Lane: "API"}},
	}}
	seed, err := contractReviewSeedFor(next, "digest", "en", base)
	if err != nil {
		t.Fatal(err)
	}
	var graph struct {
		Components []struct {
			ID, Change string
			Logic      []projectcontext.Lifecycle
		}
		Connections []struct {
			Protocol, Access, Change string
			Before                   struct{ Access string }
		}
	}
	if err := json.Unmarshal(seed.Architecture, &graph); err != nil {
		t.Fatal(err)
	}
	edge := graph.Connections[0]
	api := graph.Components[0]
	if edge.Change != "changed" || edge.Protocol != "SQL" || edge.Access != "RW" || edge.Before.Access != "R" || api.ID != "api" || api.Change != "changed" || !reflect.DeepEqual(api.Logic, next.Logic) {
		t.Fatalf("contract review lost details: %s", seed.Architecture)
	}
}

func TestProjectContractReplacesLegacyGoalView(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	c := projectcontext.Contract{ID: "project", Revision: 1, Purpose: "The whole project", Invariants: []string{"Keep history"}, Components: []projectcontext.Component{{ID: "core", Responsibility: "Keep state", Paths: []string{"internal"}}}}
	seed, err := contractReviewSeedFor(c, "digest", "en")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(directory, "state.json")
	if err := os.WriteFile(file, []byte(`{"architecture":{"title":"Old isolated goal"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceSupersededContractReview(directory, seed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("an old goal view still shadows the project contract")
	}
	saved, _ := filepath.Glob(filepath.Join(directory, "superseded-*.json"))
	if len(saved) != 1 {
		t.Fatal("the previous view was not preserved")
	}
	state, _ := json.Marshal(map[string]any{"architecture": seed.Architecture})
	if err := os.WriteFile(file, state, 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceSupersededContractReview(directory, seed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("an unchanged project review was discarded", err)
	}
}

func TestContractReviewRetainsSavedLegacyConnectionChange(t *testing.T) {
	base := projectcontext.Contract{ID: "project", Revision: 1, Purpose: "Store requests", Components: []projectcontext.Component{
		{ID: "api", Responsibility: "Receive requests", Paths: []string{"api"}, Dependencies: []string{"db"}},
		{ID: "db", Responsibility: "Store requests", Paths: []string{"db"}},
	}, Connections: []projectcontext.Connection{{From: "api", To: "db", Carries: "requests"}}}
	next := base
	next.Revision++
	next.Connections = []projectcontext.Connection{{From: "api", To: "db", Carries: "validated requests"}}
	seed, err := contractReviewSeedFor(next, "digest", "en", base)
	if err != nil {
		t.Fatal(err)
	}
	var graph map[string]json.RawMessage
	if err := json.Unmarshal(seed.Architecture, &graph); err != nil {
		t.Fatal(err)
	}
	graph["connections"] = json.RawMessage(`[{"id":"api--db","source":"api","target":"db","label":"validated requests","protocol":"","change":"changed","before":{"from":"api","to":"db","carries":"requests"}}]`)
	saved, err := json.Marshal(map[string]any{"architecture": graph, "revision": 3, "digest": "saved-browser-digest"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "state.json")
	if err := os.WriteFile(file, saved, 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceSupersededContractReview(dir, seed); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != string(saved) {
		t.Fatalf("same revision discarded its saved review: %v", err)
	}
}

func TestContractReviewUsesDeclaredConnectionLabels(t *testing.T) {
	longLabel := "validates stored review state and generic layout geometry"
	c := projectcontext.Contract{
		FormatVersion: projectcontext.FormatVersion,
		ID:            "review-fixes",
		Revision:      1,
		Purpose:       "Render labeled edges",
		Components: []projectcontext.Component{
			{ID: "architecturereview", Responsibility: "Serve browser review", Paths: []string{"internal/architecturereview"}, Dependencies: []string{"architecturecodec"}, Covers: []string{"Edge labels appear in review"}},
			{ID: "architecturecodec", Responsibility: "Encode state and layouts", Paths: []string{"internal/architecturecodec"}},
		},
		Connections: []projectcontext.Connection{
			{From: "architecturereview", To: "architecturecodec", Carries: longLabel},
		},
		Invariants: []string{"standard library"},
	}
	seed, err := contractReviewSeedFor(c, "contract-digest", "English")
	if err != nil {
		t.Fatalf("contractReviewSeedFor failed on long connection label: %v", err)
	}
	var graph struct {
		Connections []struct {
			ID, Source, Target, Label, Protocol string
		} `json:"connections"`
	}
	if err := json.Unmarshal(seed.Architecture, &graph); err != nil {
		t.Fatal(err)
	}
	if len(graph.Connections) != 1 || graph.Connections[0].Label != longLabel || graph.Connections[0].Protocol != "" {
		t.Fatalf("graph connections = %+v", graph.Connections)
	}
	var ui struct {
		Connections []struct {
			ID, Label, Caption string
		} `json:"connections"`
	}
	if err := json.Unmarshal(seed.UI, &ui); err != nil {
		t.Fatal(err)
	}
	if len(ui.Connections) != 1 || ui.Connections[0].Label != longLabel || ui.Connections[0].Label == contractNotGiven {
		t.Fatalf("UI connection label = %+v", ui.Connections)
	}
	if len([]rune(ui.Connections[0].Caption)) != 28 || !strings.HasSuffix(ui.Connections[0].Caption, "…") {
		t.Fatalf("UI connection caption not truncated to 28 runes: %q", ui.Connections[0].Caption)
	}
}

// A compiled contract says so on the review page, so the page reads its
// parts under the exact scope; a legacy contract's page is unchanged.
func TestContractReviewMarksACompiledContract(t *testing.T) {
	c := projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, ID: "hello", Revision: 1, Purpose: "Print a greeting",
		Components: []projectcontext.Component{{ID: "cli", Responsibility: "Print the greeting", Paths: []string{"*"}}},
		Invariants: []string{"standard library only"}, ExplicitDependencies: true}
	graphOf := func(c projectcontext.Contract) map[string]any {
		seed, err := contractReviewSeedFor(c, "digest", "English")
		if err != nil {
			t.Fatal(err)
		}
		var graph map[string]any
		if err := json.Unmarshal(seed.Architecture, &graph); err != nil {
			t.Fatal(err)
		}
		return graph
	}
	if _, marked := graphOf(c)["compiled"]; marked {
		t.Fatal("a legacy contract's page was marked compiled")
	}
	c.Compiled = &projectcontext.Compiled{Engine: 1, Snapshot: "sha256:abc"}
	mark, _ := graphOf(c)["compiled"].(map[string]any)
	if mark["engine"] != float64(1) || mark["snapshot"] != "sha256:abc" {
		t.Fatalf("compiled mark on the page = %v", mark)
	}
}

// One compiled contract with an import and a stated connection on the same
// pair, a planned dependency and a stated connection with no dependency goes
// through every reader: the quality rule, the canonical form, the change
// comparison, the review page and the workspace details. Each pair is drawn
// once and says where it comes from.
func TestCompiledContractIsDrawnWithItsOrigins(t *testing.T) {
	c := projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, ID: "shop", Revision: 2, Purpose: "Sell things",
		Project: projectcontext.ProjectBinding{CanonicalID: "shop", StorageID: "shop"},
		Components: []projectcontext.Component{
			{ID: "api", Responsibility: "HTTP", Paths: []string{"internal/api"}, Dependencies: []string{"store"}, SourceFiles: 3},
			{ID: "store", Responsibility: "Data", Paths: []string{"internal/store"}, SourceFiles: 2},
			{ID: "web", Responsibility: "Pages", Paths: []string{"web"}, PlannedDependencies: []string{"api"}},
		},
		Connections: []projectcontext.Connection{
			{From: "api", To: "store", Carries: "DB, Open", Protocol: "import", Kind: projectcontext.ConnectionImport},
			{From: "api", To: "store", Carries: "rows", Protocol: "SQL", Access: "RW", Kind: projectcontext.ConnectionRuntime},
			{From: "store", To: "web", Carries: "change events", Protocol: "queue", Kind: projectcontext.ConnectionRuntime},
		},
		Invariants: []string{"standard library only"}, ExplicitDependencies: true, Compiled: &projectcontext.Compiled{Engine: 1, Snapshot: "sha256:abc"}}
	if err := ValidateContractQuality(c, nil); err != nil {
		t.Fatalf("quality: %v", err)
	}
	if _, err := c.Canonical(); err != nil {
		t.Fatalf("canonical: %v", err)
	}
	if err := ValidateContractDrawable(c); err != nil {
		t.Fatalf("drawable: %v", err)
	}
	seed, err := contractReviewSeedFor(c, "digest", "English")
	if err != nil {
		t.Fatal(err)
	}
	var graph struct {
		Components []struct {
			ID      string   `json:"id"`
			Planned []string `json:"planned_dependencies"`
			Sources int      `json:"source_files"`
		} `json:"components"`
		Connections []struct {
			ID, Source, Target, Label, Protocol, Access, Origin, Imports string
			Stated                                                       bool
		} `json:"connections"`
	}
	if err := json.Unmarshal(seed.Architecture, &graph); err != nil {
		t.Fatal(err)
	}
	var drawn []string
	for _, e := range graph.Connections {
		drawn = append(drawn, fmt.Sprintf("%s origin=%s label=%q protocol=%q imports=%q stated=%v", e.ID, e.Origin, e.Label, e.Protocol, e.Imports, e.Stated))
	}
	want := []string{
		`api--store origin=extracted label="rows" protocol="SQL" imports="DB, Open" stated=true`,
		`store--web origin=stated label="change events" protocol="queue" imports="" stated=true`,
		`web--api origin=planned label="planned" protocol="" imports="" stated=false`,
	}
	if strings.Join(drawn, "\n") != strings.Join(want, "\n") {
		t.Fatalf("review page connections:\n%s\nwant\n%s", strings.Join(drawn, "\n"), strings.Join(want, "\n"))
	}
	for _, v := range graph.Components {
		if v.ID == "web" && strings.Join(v.Planned, ",") != "api" || v.ID == "api" && v.Sources != 3 {
			t.Fatalf("component %s = %+v", v.ID, v)
		}
	}
	// The accepted architecture's details panel keeps Marshal's words apart
	// from the model's.
	snapshot, err := architectureworkspace.Project(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := snapshot.Connections["api--store"]; got.Origin != "extracted" || got.Imports != "DB, Open" || got.Carries != "rows" || !got.Stated {
		t.Fatalf("api--store detail = %+v", got)
	}
	if got := snapshot.Connections["web--api"]; got.Origin != "planned" || got.Stated || got.Carries != "" {
		t.Fatalf("web--api detail = %+v", got)
	}
	if got := snapshot.Connections["store--web"]; got.Origin != "stated" || !got.Stated || got.Imports != "" {
		t.Fatalf("store--web detail = %+v", got)
	}
	if len(snapshot.Connections) != 3 {
		t.Fatalf("connections drawn = %d", len(snapshot.Connections))
	}
}
