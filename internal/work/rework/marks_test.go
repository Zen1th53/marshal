package rework

import (
	"context"
	"testing"
)

func TestGrepChecksEveryBatch(t *testing.T) {
	for _, status := range []int{-1, 128, 1, 0} {
		calls := 0
		git := func(_ context.Context, _ string, a ...string) (string, string, int) {
			calls++
			if calls == 1 {
				return "", "", 1
			}
			return "tip:a\x00", "", status
		}
		found, err := Marked(t.Context(), git, "", "tip", make([]string, 33))
		if calls != 2 || (err != nil) != (status != 0 && status != 1) || (len(found) > 0) != (status == 0) {
			t.Fatal(status, found, err)
		}
	}
}
