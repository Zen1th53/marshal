package architectureworkspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecturecodec"
)

func TestFunctionsExplicitOwnershipAndUnknownStatus(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	raw := `features:
 - id: mapped
   name: Mapped function
   component: api
   status: partial
 - id: missing
   component: deleted
   status: works
 - id: unspecified
 - id: future
   status: future
`
	if err := os.WriteFile(filepath.Join(root, "docs", "features.yaml"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	s := Snapshot{Layouts: map[string]architecturecodec.Layout{"architecture": {Nodes: []architecturecodec.Node{{ID: "api"}}}}}
	if err := LoadFunctions(root, &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Functions["api"]) != 1 || s.Functions["api"][0].Status != "partial" {
		t.Fatal(s.Functions)
	}
	if len(s.Functions[""]) != 3 || s.Functions[""][1].Status != "unknown" || s.Functions[""][2].Status != "unknown" {
		t.Fatal(s.Functions)
	}
}
func TestFindingListKeepsPlannedAndGroupsAreas(t *testing.T) {
	f := Finding{ID: "one", Title: "Mismatch", Status: "planned", Severity: "warning"}
	s := Snapshot{Areas: map[string][]Finding{"API": {f, f}}, Findings: map[string][]Finding{"api": {f}}}
	text := FindingList(s)
	if !strings.Contains(text, "API\n  [warning / planned]") || strings.Contains(text, "verified") || strings.Count(text, "Mismatch") != 1 {
		t.Fatal(text)
	}
}
