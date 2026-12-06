package app

import (
	"encoding/json"
	"slices"
	"testing"
)

// A Manual tasks stage with no accepted architecture failed every time: the
// planner filled the required components field with free text ("todo JSON
// persistence") and the whole draft was refused as an invalid architecture
// part. Such names are dropped; real part ids are kept once each.
func TestDraftDropsComponentsThatAreNotPartIDs(t *testing.T) {
	var proposal marshalTaskProposal
	raw := `{"tasks":[{"id":"persist","title":"Save and load the list","worker":"codex","mode":"native","type":"change",
	  "criteria":["Save writes the list to a file and Load reads it back"],"paths":["todo.go","todo_test.go"],"depends_on":[],
	  "components":["todo JSON persistence","store","store",""],
	  "checks":[{"command":"go test ./...","criteria":["Save writes the list to a file and Load reads it back"]}],
	  "instructions":"","expected_output":"","control":"free"}]}`
	if err := json.Unmarshal([]byte(raw), &proposal); err != nil {
		t.Fatal(err)
	}
	m := &MarshalCLI{ProjectID: "PROJECT-0123456789abcdef0123456789abcdef"}
	draft, err := m.materialize(proposal, "", 1, []string{"codex"})
	if err != nil {
		t.Fatalf("draft refused over its components: %v", err)
	}
	if got := draft.Tasks[0].Components; !slices.Equal(got, []string{"store"}) {
		t.Fatalf("components = %q, want only the part id once", got)
	}
}
