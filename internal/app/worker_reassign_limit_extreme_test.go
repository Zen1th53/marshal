//go:build !governed

package app

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// D2-2/live check: a plan's task is never assigned to a provider Marshal
// knows is out of limit while another installed provider has limit left.
func TestLimitedDraftWorkersMoveToAProviderWithLimitLeft(t *testing.T) {
	defer func(old []string) { workerFallbackOrder = old }(workerFallbackOrder)
	workerFallbackOrder = []string{"codex", "claude", "agy"}
	draft := MarshalDraft{Tasks: []marshal.Task{{PlanTaskID: "upper", Worker: "codex"}, {PlanTaskID: "lower", Worker: "Codex"}, {PlanTaskID: "doc", Worker: "claude"}}}
	out := map[string]bool{"codex": true}
	var moves []string
	err := reassignLimitedDraftWorkers(&draft, func(p string) bool { return out[p] }, func(p string) bool { return p != "agy" }, func(task, from, to string) error {
		moves = append(moves, task+":"+from+"->"+to)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"claude", "claude", "claude"} {
		if draft.Tasks[i].Worker != want {
			t.Fatalf("task %s worker = %s (moves %v)", draft.Tasks[i].PlanTaskID, draft.Tasks[i].Worker, moves)
		}
	}
	if len(moves) != 2 {
		t.Fatalf("moves = %v", moves)
	}
	// Every provider out: the task keeps its worker; dispatch decides.
	out["claude"] = true
	draft = MarshalDraft{Tasks: []marshal.Task{{PlanTaskID: "upper", Worker: "codex"}}}
	if err := reassignLimitedDraftWorkers(&draft, func(p string) bool { return out[p] }, func(string) bool { return true }, func(string, string, string) error { return nil }); err != nil || draft.Tasks[0].Worker != "agy" {
		t.Fatalf("worker = %s, %v", draft.Tasks[0].Worker, err)
	}
	out["agy"] = true
	draft = MarshalDraft{Tasks: []marshal.Task{{PlanTaskID: "upper", Worker: "codex"}}}
	if err := reassignLimitedDraftWorkers(&draft, func(p string) bool { return out[p] }, func(string) bool { return true }, func(string, string, string) error { return nil }); err != nil || draft.Tasks[0].Worker != "codex" {
		t.Fatalf("worker = %s, %v", draft.Tasks[0].Worker, err)
	}
}

func TestRuntimeReadsTheBoardLimits(t *testing.T) {
	r := &Runtime{}
	if r.workerOutOfLimit("codex-test-none", time.Now()) {
		t.Fatal("no reading must not count as out")
	}
	r.SetQuotaReader(func(p string) (int, bool) {
		if p == "codex-test-none" {
			return 0, true
		}
		return 40, true
	})
	if !r.workerOutOfLimit("codex-test-none", time.Now()) || r.workerOutOfLimit("claude-test", time.Now()) {
		t.Fatal("the Board's reading was not used")
	}
}
