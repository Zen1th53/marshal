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

func TestSettlementRefusals(t *testing.T) {
	for _, cut := range []string{"add", "rev-parse", "diff", "commit"} {
		w := Workers{Git: func(_ context.Context, _ string, args ...string) (string, string, int) {
			if args[0] == cut {
				return "", "fatal: {\"detail\":123}\ntrace", 128
			}
			if args[0] == "symbolic-ref" {
				return "refs/heads/work", "", 0
			}
			if args[0] == "diff" || args[0] == "rev-parse" {
				return "", "", 1
			}
			return "", "", 0
		}}
		if err := w.Settle(t.Context(), Folder{Path: "worker", Branch: "work"}, "Task"); err == nil || strings.ContainsAny(err.Error(), "{\n") || !strings.HasSuffix(err.Error(), ".") {
			t.Fatal(cut, err)
		}
	}
}
