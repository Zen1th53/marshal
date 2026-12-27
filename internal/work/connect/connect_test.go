package connect

import (
	"context"
	"testing"
)

func TestNamedFilesStillRespectBranchLimits(t *testing.T) {
	for _, edit := range []struct{ status, file string }{
		{"M", "src/basket/basket.go"},
		{"A", "src/extra.go"},
		{"A", "src/catalog/node.json"},
		{"D", "src/node.json"},
		{"A", "../node.json"},
	} {
		git := func(context.Context, string, ...string) (string, string, int) {
			return edit.status + "\x00shop/" + edit.file + "\x00", "", 0
		}
		if Check(t.Context(), git, ".", "shop/", "src/basket", "worker", "joined", []string{edit.file + " change"}) == nil {
			t.Error("allowed", edit)
		}
	}
}
