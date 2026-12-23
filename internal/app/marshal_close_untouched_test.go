package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A delivery that was cut off can be given again only when the owner's checkout
// is proved to be as it was. In Manual his own changes to other files do not count.
func TestCutOffDeliveryLeftTheCheckoutUntouched(t *testing.T) {
	const partly = "may be partly updated"
	write := func(name, text string) func(*testing.T, string) {
		return func(t *testing.T, repo string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name       string
		edit       func(*testing.T, string)
		op         func(*marshal.LifecycleOperation)
		full, kept string // what the refusal says, "" when the delivery can be given again
	}{
		{name: "nothing changed"},
		{name: "his own change to another file", edit: write("own.txt", "mine\n"), full: partly},
		{name: "his own new file", edit: write("notes.txt", "mine\n"), full: partly},
		{name: "a new file of the delivery", edit: write("new.txt", "half"), full: partly + ": new.txt", kept: partly + ": new.txt"},
		{name: "a changed file of the delivery", edit: write("base.txt", "half"), full: partly + ": base.txt", kept: partly + ": base.txt"},
		{name: "not authorized yet", edit: write("base.txt", "half"), op: func(op *marshal.LifecycleOperation) { op.Authorized = false }},
		{name: "the delivery changes nothing", edit: write("own.txt", "mine\n"), op: func(op *marshal.LifecycleOperation) { op.After = op.Before }, full: partly},
		{name: "another branch is open", edit: func(t *testing.T, repo string) { marshalGit(t, repo, "checkout", "-q", "-b", "other") }},
		{name: "no branch is open", edit: func(t *testing.T, repo string) { marshalGit(t, repo, "checkout", "-q", "--detach") }},
		{name: "the branch has moved", edit: func(t *testing.T, repo string) { marshalGit(t, repo, "commit", "-q", "--allow-empty", "-m", "more") }, full: partly, kept: partly},
		{name: "the project folder is gone", edit: func(t *testing.T, repo string) {
			if err := os.Rename(repo, repo+"-away"); err != nil {
				t.Fatal(err)
			}
		}, full: "checkout unreadable", kept: "checkout unreadable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, repo := marshalFixture(t, 1)
			write("base.txt", "base\n")(t, repo)
			write("own.txt", "own\n")(t, repo)
			marshalGit(t, repo, "add", ".")
			marshalGit(t, repo, "commit", "-m", "files")
			op := &marshal.LifecycleOperation{ID: "close-1", Kind: "close", Target: "refs/heads/main", Authorized: true, Before: marshalGit(t, repo, "rev-parse", "HEAD")}
			marshalGit(t, repo, "checkout", "-q", "-b", "work")
			write("base.txt", "changed\n")(t, repo)
			write("new.txt", "new\n")(t, repo)
			marshalGit(t, repo, "add", ".")
			marshalGit(t, repo, "commit", "-m", "the delivery")
			op.After = marshalGit(t, repo, "rev-parse", "HEAD")
			marshalGit(t, repo, "checkout", "-q", "main")
			if tc.op != nil {
				tc.op(op)
			}
			if tc.edit != nil {
				tc.edit(t, repo)
			}
			for keepLocal, want := range map[bool]string{false: tc.full, true: tc.kept} {
				err := s.closeTargetUntouched(t.Context(), op, keepLocal)
				if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
					t.Errorf("own files kept %v: %v, want %q", keepLocal, err, want)
				}
			}
		})
	}
}

// A merge ordered for a hand-in stands when a review accepted that hand-in
// meanwhile. Nothing else does, and no other order.
func TestMergeStandsAfterAReviewOfTheSameHandIn(t *testing.T) {
	handed := marshal.Task{PlanTaskID: "order-1", State: marshal.HandedIn, ResultCommit: strings.Repeat("a", 40)}
	accepted := handed
	accepted.State = marshal.Accepted
	rebuilt := accepted
	rebuilt.ResultCommit = strings.Repeat("b", 40)
	seen := TaskCommandDigest(handed)
	for _, tc := range []struct {
		stage string
		task  marshal.Task
		want  bool
	}{
		{"merge", handed, true}, {"build", handed, true}, {"drop", handed, true},
		{"merge", accepted, true}, {"build", accepted, false}, {"drop", accepted, false},
		{"merge", rebuilt, false},
	} {
		if got := manualTaskStands(tc.stage, tc.task, seen); got != tc.want {
			t.Errorf("%s of a task that is %s with result %.4s stands: %v", tc.stage, tc.task.State, tc.task.ResultCommit, got)
		}
	}
}
