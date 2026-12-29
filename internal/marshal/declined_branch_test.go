package marshal

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/work"
)

// Declined work takes the folder along that a click had grown for it, and no other.
func TestOnlyAGrownBranchGoesWithItsWork(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "node.json"), []byte(`{"address":"","does":"Serves the shop.","children":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	if _, err := r.mapped.GrowBranch(t.Context(), architecture.TreeBranch{Address: "coupon", Does: "Takes a coupon off."}); err != nil {
		t.Fatal(err)
	}
	there := func() bool { _, err := os.Stat(filepath.Join(folder, "coupon")); return err == nil }
	at := work.TreeHead{Head: "coupon", Folder: "coupon"}
	if gone, changed, err := r.dropBranch(t.Context(), at); err != nil || len(gone)+len(changed) > 0 || !there() {
		t.Fatal("a branch that nobody has grown by a click is gone: ", gone, changed, err)
	}
	if err := r.keepTree(treeGrown+"coupon", true); err != nil {
		t.Fatal(err)
	}
	if gone, changed, err := r.dropBranch(t.Context(), at); err != nil || len(gone) == 0 || len(changed) != 1 || there() {
		t.Fatal("it is still there: ", gone, changed, err)
	}
}
