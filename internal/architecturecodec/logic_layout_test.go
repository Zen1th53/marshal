package architecturecodec

import (
	"reflect"
	"testing"
)

func TestLogicLayoutDeterminism(t *testing.T) {
	steps := []LogicStep{{"b", "worker", 2}, {"a", "owner", 1}, {"c", "worker", 1}}
	edges := []LogicTransition{{"return", "b", "a", "retry"}, {"loop", "c", "c", "wait"}}
	a, err := LogicLayout(steps, edges)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LogicLayout([]LogicStep{steps[2], steps[0], steps[1]}, []LogicTransition{edges[1], edges[0]})
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("unstable layout: %v", err)
	}
	if steps[0].ID != "b" {
		t.Fatal("mutated source")
	}
	for _, edge := range a.Edges {
		for _, p := range edge.Points {
			if p[0] < 0 || p[1] < 0 || p[0] > a.Width || p[1] > a.Height {
				t.Fatal("route outside canvas")
			}
		}
	}
	if _, err := LogicLayout(steps, []LogicTransition{{"bad", "missing", "a", ""}}); err == nil {
		t.Fatal("accepted missing endpoint")
	}
}
