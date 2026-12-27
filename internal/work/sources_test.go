package work

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/changes"
)

func TestTreeCommitsStayOutOfOutsideChanges(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	defer h.Close()
	git := func(_ context.Context, _ string, args ...string) (string, string, int) {
		if args[0] != "log" {
			t.Fatal(args)
		}
		return "c\t3\tb\tConnect the branch\x00b\t2\ta\tUpdate the project tree\x00a\t1\t\tUpdate the project tree diagram\x00", "", 0
	}
	list := changes.Recent(t.Context(), git, ".", 15, 200, h.ownCommit())
	if len(list) != 1 || list[0].Title != "Update the project tree diagram" {
		t.Fatal(list)
	}
}
