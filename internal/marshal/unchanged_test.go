package marshal

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/work"
)

// Work that was sent back and came to the same commit left the earlier work as it was.
func TestUnchangedWork(t *testing.T) {
	first := work.Run{ID: "first", Commit: "one"}
	for commit, want := range map[string]bool{"one": true, "two": false, "": false} {
		again := work.Run{ID: "again", From: "first", Commit: commit}
		if got := unchanged(again, []work.Run{again, first}); got != want {
			t.Errorf("with the commit %q it is %v", commit, got)
		}
	}
	if unchanged(first, []work.Run{first}) {
		t.Error("the first version counts as sent back")
	}
}
