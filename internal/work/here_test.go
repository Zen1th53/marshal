//go:build external

package work

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/git"
)

func TestRepository(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	asked, number := 0, 7
	b.askPull = func(context.Context, string) (int, bool) { asked++; return number, true }
	put(t, b.repo, "a.txt", "one\ntwo\n")
	put(t, b.repo, "new.txt", "new\n")
	if r, there := b.Repository(ctx); !there || r.Commit == "" || r != (Repository{Branch: "trunk", Commit: r.Commit, Dirty: 2, Added: 1}) {
		t.Errorf("%+v", r)
	}
	if b.PullRequest(ctx) != 0 || asked != 0 {
		t.Error("GitHub was asked about a repository that is only here")
	}
	b.git("remote", "add", "origin", "nowhere")
	b.PullRequest(ctx)
	number = 8
	if b.PullRequest(ctx) != 7 || asked != 1 {
		t.Errorf("asked %d times", asked)
	}
	if r, _ := b.Repository(ctx); r.PullRequest != 7 {
		t.Errorf("%+v", r)
	}
	b.git("checkout", "-q", "-b", "other")
	if r, _ := b.Repository(ctx); r.Branch != "other" || r.PullRequest != 0 || b.PullRequest(ctx) != 8 {
		t.Errorf("%+v", r)
	}
	b.git("checkout", "-q", "--detach")
	if r, there := b.Repository(ctx); !there || r.Branch != "" || r.Commit == "" || r.PullRequest != 0 || b.PullRequest(ctx) != 0 {
		t.Errorf("%+v", r)
	}

	fresh := New()
	fresh.Connect(Needs{Folder: t.TempDir()})
	if r, there := fresh.Repository(ctx); there || r != (Repository{}) {
		t.Errorf("%+v", r)
	}
	git.Run(ctx, fresh.needs.Folder, "init", "-q", "-b", "begin")
	if r, there := fresh.Repository(ctx); !there || r != (Repository{Branch: "begin"}) {
		t.Errorf("%+v", r)
	}
}
