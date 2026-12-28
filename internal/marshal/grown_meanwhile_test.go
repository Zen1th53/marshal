package marshal

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/project"
)

// Finished work gave price its first card. Before Accept a branch was ordered in price, so the
// project has a folder that this card does not name. Its own connection names it, and Accept
// refused the work for it.
func TestABranchOrderedMeanwhileIsNotOfTheWork(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"price/gift-wrap", "web/cart"} {
		if err := os.MkdirAll(filepath.Join(folder, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "web", "node.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &root{opened: &project.Project{}}
	r.opened.Folder = folder
	for _, c := range []struct {
		file, says string
		ofTheWork  bool
	}{
		{"price/node.json", "The card of price does not name its child gift-wrap.", false},
		{"price/node.json", "The card of price does not name its child tax.", true}, // the worker made it
		{"web/node.json", "The card of web does not name its child cart.", true},    // the card was there
	} {
		found := r.notOfWork(architecture.TreeCheck{Findings: []architecture.TreeFinding{{File: c.file, Line: 1, Text: c.says}}}, "price")
		if found.NeedsRepair() != c.ofTheWork {
			t.Errorf("%s: %+v", c.says, found.Findings)
		}
	}
	// The branch that the work is about has to be named.
	found := r.notOfWork(architecture.TreeCheck{Findings: []architecture.TreeFinding{{File: "price/node.json", Line: 1, Text: "The card of price does not name its child gift-wrap."}}}, "price/gift-wrap")
	if !found.NeedsRepair() {
		t.Error("work that its own father does not name")
	}
}
