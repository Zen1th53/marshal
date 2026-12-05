//go:build governed

package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A governed worker brief keeps an old owner-confirmed decision however many
// newer project rows exist.
func TestGovernedWorkerMemoryKeepsOldConfirmedUnderNewerRows(t *testing.T) {
	r, _ := memoryOperatorRuntime(t)
	old := writeOldConfirmedUnderNewerRows(t, r.store, r.ProjectID())
	s := &MarshalService{Store: r.store, ProjectID: r.ProjectID()}
	var bc BriefContext
	if err := s.addWorkerMemory(t.Context(), "", marshal.Run{}, marshal.Task{}, false, &bc); err != nil {
		t.Fatal(err)
	}
	if len(bc.Memory) == 0 || bc.Memory[0].ID != old.ID {
		t.Fatalf("governed worker brief dropped the old confirmed decision: %d records", len(bc.Memory))
	}
}
