package architectureworkspace

import (
	"reflect"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestKnownTaskLogic(t *testing.T) {
	c := projectcontext.Contract{Components: []projectcontext.Component{{ID: "tasks", Paths: []string{"internal/model/task.go"}}}}
	v := projectLogic(c)
	if len(v.Layouts) != 8 || len(v.Links["tasks"]) != 2 {
		t.Fatal("missing lifecycle cross-link")
	}
	if !reflect.DeepEqual(v, projectLogic(c)) {
		t.Fatal("nondeterministic projection")
	}
	found := false
	for _, e := range v.Layouts["Task state machine · qa"].Edges {
		if e.ID == "task:transition:qa:qa:ready_to_merge" {
			found = true
			if e.Caption != "qa · R0/R1 only · matching commit" {
				t.Fatal(e.Caption)
			}
		}
		if e.ID == "task:transition:developer:merged:working" {
			t.Fatal("terminal state has outgoing transition")
		}
	}
	if !found {
		t.Fatal("missing guarded transition")
	}
	var r Records
	r.Seed(c)
	for key := range v.Kinds {
		e, ok := r.Resolve(key)
		if !ok || e.Tombstone {
			t.Fatalf("missing overlay identity %s", key)
		}
	}
	c.Components = nil
	if len(projectLogic(c).Layouts) != 0 {
		t.Fatal("invented behavior")
	}
	r.Seed(c)
	e, _ := r.Resolve("task:state:ready")
	if !e.Tombstone {
		t.Fatal("removed source remains live")
	}
}
