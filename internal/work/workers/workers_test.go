package workers

import (
	"context"
	"strings"
	"testing"
)

func TestSettlementStopsOnAnotherBranch(t *testing.T) {
	w := Workers{Git: func(_ context.Context, _ string, args ...string) (string, string, int) {
		if strings.Join(args, " ") != "symbolic-ref --quiet HEAD" {
			t.Fatal(args)
		}
		return "refs/heads/release", "", 0
	}}
	if err := w.Settle(t.Context(), Folder{Path: "worker-folder", Branch: "marshal/task"}, "Task"); err == nil || !strings.Contains(err.Error(), "worker-folder") {
		t.Fatal(err)
	}
}
