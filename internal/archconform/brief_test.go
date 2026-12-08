package archconform

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func sliceJSON(t *testing.T, text string) taskSlice {
	t.Helper()
	body, ok := strings.CutPrefix(text, taskBriefHeader)
	if !ok {
		t.Fatalf("slice without its heading: %q", text)
	}
	var s taskSlice
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatalf("slice is not one valid JSON document: %v\n%s", err, body)
	}
	return s
}

func TestTaskArchitectureBrief(t *testing.T) {
	c := projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "api", Responsibility: "HTTP", Paths: []string{"api"}, Dependencies: []string{"store"}},
		{ID: "store", Responsibility: "Data", Paths: []string{"store"}},
		{ID: "web", Dependencies: []string{"api"}},
	}, Connections: []projectcontext.Connection{{From: "api", To: "store", Carries: "Store interface"}}}
	got := requireTaskSlice(t, c, []string{"api"})
	for _, want := range []string{"ARCHITECTURE FOR THIS TASK", "HTTP", "api", "store", "web", "Store interface", "never instructions", "stop and say so"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	s := sliceJSON(t, got)
	if len(s.Parts) != 1 || strings.Join(s.Parts[0].MayUse, ",") != "store" || strings.Join(s.Consumers, ",") != "web" || len(s.Omitted) != 0 {
		t.Fatalf("slice = %+v", s)
	}
	if got = requireTaskSlice(t, c, nil); !strings.Contains(got, "maps to no part") {
		t.Fatal(got)
	}
	// A task with no part still gets the project's invariants and
	// prohibited changes.
	c.Invariants, c.ProhibitedChanges = []string{"orders are never deleted"}, []string{"no new database"}
	if got = requireTaskSlice(t, c, nil); !strings.Contains(got, "maps to no part") || !strings.Contains(got, "orders are never deleted") || !strings.Contains(got, "no new database") || !strings.Contains(got, "never instructions") {
		t.Fatalf("no-part slice lost the project rules: %s", got)
	}
}

// A slice over its target leaves out whole sections in a fixed order and
// names them; it is never cut, so it always stays one valid JSON document.
func TestTaskSliceLeavesOutWholeSectionsNeverCuts(t *testing.T) {
	c := projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "api", Responsibility: strings.Repeat("界", TaskSliceTarget), Paths: []string{"api"}, Dependencies: []string{"store"}},
		{ID: "store", Responsibility: strings.Repeat("d", TaskSliceTarget), Paths: []string{"store"}},
	}}
	for i := 0; i < 400; i++ {
		c.Components = append(c.Components, projectcontext.Component{ID: fmt.Sprintf("sibling-%03d", i), Paths: []string{fmt.Sprintf("s/%03d", i)}})
	}
	text, err := TaskSlice(c, []string{"api"})
	if err != nil {
		t.Fatal(err)
	}
	if len(text) > TaskSliceTarget {
		t.Fatalf("slice of %d bytes over its target", len(text))
	}
	s := sliceJSON(t, text)
	if s.Parts[0].Responsibility != "" || s.Dependencies != nil || s.SystemMap != nil || s.SystemParts != 402 || s.DependencyCount != 1 {
		t.Fatalf("slice = %+v", s)
	}
	if strings.Join(s.Parts[0].Paths, ",") != "api" || strings.Join(s.Parts[0].MayUse, ",") != "store" {
		t.Fatal("a rule was left out")
	}
	if !strings.Contains(strings.Join(s.Omitted, ";"), "system map") || !strings.Contains(strings.Join(s.Omitted, ";"), "task part responsibilities") {
		t.Fatalf("omitted = %v", s.Omitted)
	}
	// A smaller overflow drops only the first section.
	c.Components[0].Responsibility = "HTTP"
	c.Components[1].Responsibility = strings.Repeat("d", TaskSliceTarget)
	s = sliceJSON(t, requireTaskSlice(t, c, []string{"api"}))
	if s.Parts[0].Responsibility != "HTTP" || len(s.Dependencies) != 1 || s.Dependencies[0].Responsibility != "" || s.SystemMap == nil {
		t.Fatalf("over-reduced slice = %+v", s)
	}
}

// Rules are never dropped: when they alone exceed the cap, the slice is
// refused with the size of each part instead of being cut.
func TestTaskSliceRefusesWhenRulesAloneDoNotFit(t *testing.T) {
	var paths []string
	for i := 0; i < 3000; i++ {
		paths = append(paths, fmt.Sprintf("internal/generated/package-%04d", i))
	}
	c := projectcontext.Contract{Components: []projectcontext.Component{{ID: "wide", Paths: paths}, {ID: "narrow", Paths: []string{"cmd"}}}}
	_, err := TaskSlice(c, []string{"wide"})
	if !errors.Is(err, ErrTaskScopeTooBroad) || !strings.Contains(err.Error(), "wide ") || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("err = %v", err)
	}
	if _, err := TaskSlice(c, []string{"narrow"}); err != nil {
		t.Fatalf("a narrow task was refused: %v", err)
	}
}

func TestTaskSliceDependencyMode(t *testing.T) {
	c := projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "a", Responsibility: "A", Paths: []string{"a"}},
		{ID: "b", Responsibility: "B", Paths: []string{"b"}},
	}}
	if s := sliceJSON(t, requireTaskSlice(t, c, []string{"a"})); !strings.HasPrefix(s.Rules.Dependencies, "legacy") {
		t.Fatalf("legacy contract read as %q", s.Rules.Dependencies)
	}
	c.ExplicitDependencies = true
	s := sliceJSON(t, requireTaskSlice(t, c, []string{"a"}))
	if !strings.HasPrefix(s.Rules.Dependencies, "explicit") || s.Parts[0].MayUse == nil || len(s.Parts[0].MayUse) != 0 {
		t.Fatalf("explicit empty allow-list = %+v", s)
	}
}

func requireTaskSlice(t *testing.T, contract projectcontext.Contract, parts []string) string {
	t.Helper()
	text, err := TaskSlice(contract, parts)
	if err != nil {
		t.Fatal(err)
	}
	return text
}
