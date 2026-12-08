package app

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

func TestManualRunBranchCheckRefusesOtherBranchAndDetachedHead(t *testing.T) {
	repo := testgit.New(t)
	s := &MarshalService{Repository: repo.Path()}
	run := marshal.Run{TargetRef: "refs/heads/main"}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo.Path()}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := manualRunBranchCheck(t.Context(), s, "r1", run); err != nil {
		t.Fatalf("on the bound branch: %v", err)
	}
	git("checkout", "-q", "-b", "other")
	if err := manualRunBranchCheck(t.Context(), s, "r1", run); err == nil || !strings.Contains(err.Error(), "Switch to main") {
		t.Fatalf("other branch allowed: %v", err)
	}
	git("checkout", "-q", "--detach")
	if err := manualRunBranchCheck(t.Context(), s, "r1", run); err == nil || !strings.Contains(err.Error(), "not on any branch") {
		t.Fatalf("detached HEAD allowed: %v", err)
	}
}
