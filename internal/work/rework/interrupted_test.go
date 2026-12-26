package rework

import (
	"context"
	"strings"
	"testing"
)

func TestInterruptedConflictList(t *testing.T) {
	for _, status := range []int{0, 128} {
		git := func(_ context.Context, _ string, a ...string) (string, string, int) {
			if a[0] == "merge" {
				return "", "", 0
			}
			return "a\nb\x00", "{\"error\":true}", status
		}
		paths, err := Meet(t.Context(), git, "folder", "target")
		if status == 0 && (err != nil || len(paths) != 1 || paths[0] != "a\nb") || status != 0 && (err == nil || strings.Contains(err.Error(), "{")) {
			t.Fatal(paths, err)
		}
	}
}
