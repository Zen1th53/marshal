//go:build external

package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIdentity(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	if who := b.Identity(ctx); who != (Identity{}) {
		t.Errorf("%+v", who)
	}
	if b.SaveIdentity(ctx, "Somebody", "nowhere") == nil {
		t.Error("a wrong address was taken")
	}
	if err := b.SaveIdentity(ctx, "Somebody", "some@example.org"); err != nil || b.Identity(ctx) != (Identity{Name: "Somebody", Email: "some@example.org"}) {
		t.Errorf("%v %+v", err, b.Identity(ctx))
	}
}

// Where git knows no name, nothing that needs a commit is begun, and nobody is made up. The
// same order goes through once git has its settings.
func TestNobodyIsMadeUp(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	done := b.build("Say hello") // while git had a name
	base := filepath.Dir(b.repo)
	count := func() int { all, _ := b.SavedRuns(); return len(all) }
	opened, runs, branches, tip := len(b.play.folders), count(), b.git("branch", "--list"), b.git("rev-parse", "trunk")
	for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		os.Unsetenv(name) // newBench has set it, so it is put back after the test
	}
	put(t, b.repo, "a.txt", "mine\n")

	const both = "Git does not know your name and your email address, which every commit needs: set user.name and user.email in the settings of Git, then try again."
	refused := func(what, did, why string) {
		t.Helper()
		if want := "Nothing was " + did + ", because " + why; what != want {
			t.Errorf("%q, not %q", what, want)
		}
	}
	order := BuildOrder{Task: Task{Title: "Say it again"}}
	refused(b.read(b.Build(ctx, order)).Text, "started", both)
	refused(b.read(b.Rework(ctx, ReworkOrder{Run: done.ID, Solve: true})).Text, "started", both)
	refused(b.read(b.ReviewChanges(ctx, Source{Kind: "folder"}, EngineChoice{}, Mode{})).Text, "started", both)
	_, err := b.Accept(ctx, done.ID)
	refused(err.Error(), "merged", both)
	if len(b.play.folders) != opened || count() != runs || b.git("branch", "--list") != branches || b.git("rev-parse", "trunk") != tip {
		t.Error("something was begun")
	}
	if k, _ := b.load(done.ID); k.State != RunFinished || k.Refused {
		t.Errorf("%+v", k)
	}
	plain, repo := filepath.Join(base, "plain"), b.repo
	os.Mkdir(plain, 0o700)
	b.needs.Folder = plain
	refused(b.Prepare(ctx).Error(), "prepared", both)
	if _, err := os.Stat(filepath.Join(plain, ".git")); err == nil {
		t.Error("a repository was begun")
	}

	settings(t, base, "[user]\n\tuseConfigOnly = true\n\tname = Ann\n")
	refused(b.Prepare(ctx).Error(), "prepared", "Git does not know your email address, which every commit needs: set user.email in the settings of Git, then try again.")
	settings(t, base, "[user]\n\tuseConfigOnly = true\n\tname = Ann\n\temail = ann@example.org\n")
	if err := b.Prepare(ctx); err != nil {
		t.Error(err)
	}
	b.needs.Folder = repo
	if last := b.read(b.Build(ctx, order)); last.Kind != Finished {
		t.Errorf("%+v", last)
	}
	if _, err := b.Accept(ctx, done.ID); err != nil {
		t.Error(err)
	}
	if who := b.git("log", "-1", "--format=%an <%ae> %cn <%ce>", "trunk"); strings.Count(who, "Ann <ann@example.org>") != 2 {
		t.Errorf("the merge is by %s", who)
	}
}

func TestIdentityLostWhileWorking(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.says(func(folder string, _ EngineChoice) []Event {
		put(t, folder, "draft", "kept")
		for _, key := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
			os.Unsetenv(key)
		}
		return []Event{{Kind: Finished}}
	})
	last := b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Write"}}))
	k, err := b.load(last.Job)
	if err != nil || last.Kind != Failed || k.Why != last.Text || !strings.HasPrefix(last.Text, "The worker's changes remain in its folder without a commit, because Git does not know") || strings.Contains(last.Text, k.Path) {
		t.Fatalf("%+v %v", last, err)
	}
	if data, err := os.ReadFile(filepath.Join(k.Path, "draft")); err != nil || string(data) != "kept" {
		t.Fatalf("%q %v", data, err)
	}
}

func TestPrepareAs(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	for _, key := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		os.Unsetenv(key)
	}
	for _, folder := range []string{"plain", "begun"} {
		b.repo = filepath.Join(filepath.Dir(b.repo), folder)
		b.needs.Folder = b.repo
		if err := os.Mkdir(b.repo, 0700); err != nil {
			t.Fatal(err)
		}
		if err := b.PrepareAs(ctx, "Somebody", "bad"); err == nil {
			t.Fatal("invalid address accepted")
		}
		if _, err := os.Stat(filepath.Join(b.repo, ".git")); !os.IsNotExist(err) {
			t.Fatal("repository created")
		}
		if folder == "begun" {
			b.git("init", "-q")
		}
		if offer := b.Functions(ctx)[1].Prepare; offer == nil || !offer.NeedsIdentity {
			t.Fatalf("missing identity in %s: %+v", folder, offer)
		}
		if err := b.PrepareAs(ctx, "Somebody", "some@example.org"); err != nil {
			t.Fatal(err)
		}
		if got := b.git("log", "-1", "--format=%an <%ae>"); got != "Somebody <some@example.org>" {
			t.Error(got)
		}
		if err := b.PrepareAs(ctx, "Other", "other@example.org"); err != nil || b.Identity(ctx).Name != "Somebody" {
			t.Fatal("changed a ready repository")
		}
	}
}
