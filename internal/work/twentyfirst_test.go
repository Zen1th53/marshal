package work

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/git"
)

const (
	byTool  = "\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\n\nCo-Authored-By: Claude Haiku 5.5 <noreply@anthropic.com>\nClaude-Session: https://claude.ai/code/session_01\n"
	byHuman = "Co-Authored-By: Ann <ann@example.org>"
)

// commits makes one in a folder, as an engine does it.
func commits(t *testing.T, folder, file, message string) {
	t.Helper()
	put(t, folder, file, file+"\n")
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "--author", "Eve <eve@example.org>", "--date", "2026-01-02T03:04:05+0600", "-m", message}} {
		if _, says, code := git.Run(context.Background(), folder, args...); code != 0 {
			t.Errorf("git %v: %s", args, says)
		}
	}
}

func (b *bench) unsigned(branch string) {
	b.t.Helper()
	log := b.git("log", "--format=%B", branch)
	for _, word := range []string{"claude", "anthropic", "generated with", "🤖", "session"} {
		if strings.Contains(strings.ToLower(log), word) {
			b.t.Errorf("%q is in the log of %s:\n%s", word, branch, log)
		}
	}
}

// Whatever an engine writes under its commits, neither the offered work nor the user's
// branch says which tool made them. Everything else of the commits stays.
func TestCommitsNameNoTool(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.play.write = func(folder string) {
		commits(t, folder, "one.txt", "Add one\n\n"+byHuman)
		commits(t, folder, "two.txt", "Add two"+byTool+byHuman)
		commits(t, folder, "three.txt", "Add three")
		commits(t, folder, "four.txt", strings.TrimSpace(byTool))
		put(t, folder, "five.txt", "in no commit\n")
	}
	r := b.build("Count" + byTool)
	b.unsigned(r.Branch)
	if r.Files != 5 || b.git("rev-parse", r.Branch) != r.Commit || r.Commit == "" {
		t.Errorf("%+v", r)
	}
	const want = "Count||\nCount|Eve|2026-01-02T03:04:05+06:00\nAdd three|Eve|2026-01-02T03:04:05+06:00\nAdd two|Eve|2026-01-02T03:04:05+06:00\nAdd one|Eve|2026-01-02T03:04:05+06:00"
	got := b.git("log", "--format=%s|%an|%aI", "trunk.."+r.Branch)
	first, rest, _ := strings.Cut(got, "\n")
	if _, others, _ := strings.Cut(want, "\n"); !strings.HasPrefix(first, "Count|") || rest != others {
		t.Error(got)
	}
	k, _ := b.load(r.ID)
	if out, says, _ := git.Run(ctx, k.Path, "status", "--porcelain"); out != "" || says != "" {
		t.Errorf("the worker's folder: %s%s", out, says)
	}
	if _, err := b.Accept(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	b.unsigned("trunk")
	if n := strings.Count(b.git("log", "--format=%B", "trunk"), byHuman); n != 2 {
		t.Errorf("the co-author who is a person is there %d times", n)
	}
}

// Work of an earlier version is cleaned at Accept, with the work that it goes on from. The
// user's own commits stay the same ones, whatever they say.
func TestOldCommitsNameNoTool(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	soil := func(r Run) string {
		k, _ := b.load(r.ID)
		commits(t, k.Path, "late-"+r.ID+".txt", "Late"+byTool)
		return b.git("rev-parse", r.Branch)
	}
	b.play.write = func(folder string) { commits(t, folder, "one.txt", "Add one") }
	one := b.build("One")
	b.play.write = func(folder string) { put(t, folder, "two.txt", "two\n") }
	commits(t, b.repo, "mine.txt", "Mine"+byTool)
	mine := b.git("rev-parse", "trunk")
	two := b.run(b.read(b.Rework(ctx, ReworkOrder{Run: one.ID, Solve: true})).Job)
	if two.State != RunFinished || b.git("merge-base", mine, two.Branch) != mine {
		t.Fatalf("%+v", two)
	}
	was := soil(two)
	if _, err := b.Accept(ctx, two.ID); err != nil {
		t.Fatal(err)
	}
	if now := b.run(two.ID); now.Commit == was || b.git("rev-parse", two.Branch) != now.Commit || b.run(one.ID).State != RunAccepted {
		t.Errorf("%+v", now)
	}
	b.git("merge-base", "--is-ancestor", mine, "trunk")
	if log := b.git("log", "--format=%B", "trunk", "^"+mine); strings.Contains(log, "Claude") {
		t.Error(log)
	}

	// Two runs that an earlier version left, the later one with the commits of the first.
	three := b.build("Three")
	soil(three)
	b.git("branch", "-q", "-f", "kept", three.Branch)
	four := b.run(b.read(b.Rework(ctx, ReworkOrder{Run: three.ID})).Job)
	b.git("update-ref", "refs/heads/"+three.Branch, "kept") // as if nobody had cleaned it
	soil(four)
	if _, err := b.Accept(ctx, four.ID); err != nil {
		t.Fatal(err)
	}
	if b.run(three.ID).State != RunAccepted {
		t.Error("the earlier run is not accepted with the later one")
	}
	if log := b.git("log", "--format=%B", "trunk", "^"+mine); strings.Contains(log, "Claude") {
		t.Error(log)
	}

	// A branch of the user is taken in as it is.
	b.git("checkout", "-q", "-b", "own")
	commits(t, b.repo, "own.txt", "Own"+byTool)
	own := b.git("rev-parse", "own")
	b.git("checkout", "-q", "trunk")
	r, err := b.Bring(ctx, "own")
	if err == nil {
		_, err = b.Accept(ctx, r.ID)
	}
	if err != nil || b.git("rev-parse", "own") != own || b.git("merge-base", own, "trunk") != own {
		t.Errorf("the user's branch: %v", err)
	}
}

// What came from elsewhere into a worker's branch is not written anew.
func TestFetchedCommitsStay(t *testing.T) {
	b := newBench(t)
	b.git("checkout", "-q", "-b", "far")
	commits(t, b.repo, "far.txt", "Far"+byTool)
	far := b.git("rev-parse", "far")
	b.git("checkout", "-q", "trunk")
	b.git("update-ref", "refs/remotes/origin/far", far)
	b.git("branch", "-q", "-D", "far")
	b.play.write = func(folder string) {
		if _, says, code := git.Run(context.Background(), folder, "merge", "-q", "--no-ff", "-m", "Bring far"+byTool, "origin/far"); code != 0 {
			t.Error(says)
		}
	}
	r := b.build("Fetch")
	if b.git("merge-base", far, r.Branch) != far || strings.Contains(b.git("log", "--format=%B", r.Branch, "^"+far), "Claude") {
		t.Error(b.git("log", "--format=%H %B", r.Branch))
	}
}

// A worker runs in the mode of its order; without one in that of the settings for its
// engine, whatever the conversation has. The mode is known before the session is open.
func TestModeOfAnOrder(t *testing.T) {
	w, ctx := newTalks(t), context.Background()
	w.needs.Engine.Mode = func(s Session) Mode { all := w.opens(); return all[len(all)-1].Mode }
	plan, usual := Mode{"plan", "Plan"}, Mode{"claude-usual", "Usual"}
	claude := EngineChoice{Engine: "claude"}
	ran := func(events <-chan Event, want Mode) Run {
		t.Helper()
		told, id := Mode{}, ""
		for e := range events {
			if id = e.Job; e.Kind == ModeIs {
				told = e.Mode
			}
		}
		all := w.opens()
		if got := all[len(all)-1].Mode; got != want || told != want {
			t.Errorf("opened in %+v, told %+v, not %+v", got, told, want)
		}
		if all[len(all)-1].Role != Worker {
			return Run{}
		}
		r := w.run(id)
		if r.Mode != want {
			t.Errorf("%+v", r)
		}
		return r
	}
	one := ran(w.Build(ctx, BuildOrder{Task: Task{Title: "One"}, Engine: claude}), usual)
	two := ran(w.Build(ctx, BuildOrder{Task: Task{Title: "Two"}, Engine: claude, Mode: plan}), plan)
	ran(w.Rework(ctx, ReworkOrder{Run: two.ID}), plan)
	ran(w.Rework(ctx, ReworkOrder{Run: two.ID, Engine: EngineChoice{Engine: "codex"}}), Mode{"codex-usual", "Usual"})
	ran(w.Rework(ctx, ReworkOrder{Run: one.ID, Mode: plan}), plan)
	ran(w.Plan(ctx, PlanOrder{Text: "Plan it", Engine: claude, Mode: plan}), plan)
	ran(w.Design(ctx, PlanOrder{Text: "Design it", Engine: claude, Mode: plan}), plan)
	ran(w.Review(ctx, ReviewOrder{Run: one.ID, Engine: claude, Mode: plan}), plan)
	w.AddTask(Task{Title: "Task"})
	ran(w.ReviewPlan(ctx, claude, plan), plan)
	ran(w.ReviewChanges(ctx, Source{Kind: "commit", Key: w.git("rev-parse", "trunk")}, "", claude, plan), plan)

	// One that waits has its mode already, and keeps it when it is ordered again.
	w.needs.Rules = func() Rules { return Rules{AtOnce: 1} }
	w.taken["other"] = "claude"
	waiting, stop := context.WithCancel(ctx)
	events := w.Rework(waiting, ReworkOrder{Run: one.ID, Mode: plan})
	until(t, "the wait", func() bool { return len(w.Jobs()) == 1 && w.Jobs()[0].Waits != "" })
	id := w.Jobs()[0].ID
	if j, r := w.Jobs()[0], w.run(id); j.Mode != plan || r.Mode != plan {
		t.Errorf("%+v %+v", j, r)
	}
	stop()
	for range events {
	}
	delete(w.taken, "other")
	ran(w.Rework(ctx, ReworkOrder{Run: id}), plan)
}
