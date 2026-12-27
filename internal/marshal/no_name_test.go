package marshal

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// A computer on which Git does not know the user: what needs a commit is refused in both
// windows with one plain sentence, nothing is begun, and the same order goes through once
// Git has its two settings.

const (
	noName  = "because Git does not know your name and your email address, which every commit needs: set user.name and user.email in the settings of Git, then try again."
	hasName = "\tname = Ann\n\temail = ann@example.org\n"
)

// nobody takes the name away that repository has given to Git.
func nobody(t *testing.T) {
	t.Helper()
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		for _, what := range []string{"NAME", "EMAIL"} {
			t.Setenv("GIT_"+who+"_"+what, "") // for the end of the test
			os.Unsetenv("GIT_" + who + "_" + what)
		}
	}
}

func TestOrderWithoutANameInGit(t *testing.T) {
	folder := t.TempDir()
	g, r, over := inTerminal(t, folder, t.TempDir())
	g.sees("Ready")
	nobody(t)
	o := oldProject{t: t, git: gitHere(t), folder: folder}
	all := func() string {
		return o.says("for-each-ref") + o.says("worktree", "list") + o.says("status", "--porcelain")
	}
	before := all()
	p := visit(t, r)
	p.until("the played engine", usesModel("large"))
	order := func() {
		p.do("work", "build", map[string]any{"text": "Write a page", "engine": "played", "mode": "worker"})
	}
	order()
	p.until("the sentence on the page", rawHas("Nothing was started, "+noName))

	click := func() {
		g.click("[ Functions ]")
		g.click("  Build ")
		g.sees("What is to be built?")
		_, _ = io.WriteString(g.keys, "Write a page")
		g.sees("Write a page")
		g.click("[ Give it to a worker ]")
	}
	click()
	g.sees("Nothing was started, because Git does not know your name")
	g.sees("set user.name and user.email in the settings of Git, then try again.")

	runs, err := r.work.Runs()
	if err != nil || len(runs) != 0 || len(r.work.Jobs()) != 0 || all() != before {
		t.Fatalf("something was begun: %+v %v %s", runs, err, all())
	}

	settingsOfGit(t, hasName)
	order()
	soonTrue(t, "the finished work", func() bool {
		runs, _ = r.work.Runs()
		return len(runs) == 1 && runs[0].State == work.RunFinished
	})
	if who := o.says("log", "-1", "--format=%an <%ae> %cn <%ce>", runs[0].Branch); who != "Ann <ann@example.org> Ann <ann@example.org>\n" {
		t.Errorf("the commit is by %s", who)
	}
	g.click("[ Back to the conversation ]")
	click()
	g.waits("the worker of the terminal", func() bool { return len(r.work.Jobs()) == 1 })
	g.click("[ Quit ]")
	g.click("[ Stop everything and quit ]")
	if err := next(t, over); err != nil {
		t.Fatal(err)
	}
}

// Work that is finished is not merged without a name either, and the user's own files that are
// in its way stay as they are.
func TestMergeWithoutANameInGit(t *testing.T) {
	const mine = "mine\n2\n3\n4\n5\n6\n7\n"
	w := beginInTheWay(t, mine)
	defer w.r.close()
	nobody(t)
	w.offers(true)
	before := w.o.says("for-each-ref")
	for _, press := range []string{"accept", "settle"} {
		if status, text := w.press(press, false); status != "refused" || strings.TrimSpace(text) != "Nothing was merged, "+noName {
			t.Errorf("%s on the page: %q %q", press, status, text)
		}
	}
	if _, err := w.window.Work.Runs(); err != nil { // the refusals on the page are in the list of the terminal
		t.Fatal(err)
	}
	if _, err := w.window.Work.Accept(t.Context(), w.run, ""); err == nil || err.Error() != "Nothing was merged, "+noName {
		t.Errorf("Accept in the terminal: %v", err)
	}
	for _, aside := range []bool{false, true} {
		if _, said, err := w.window.Work.AcceptPast(t.Context(), w.run, "", []string{"list.txt"}, aside); said != "" || err == nil || err.Error() != "Nothing was merged, "+noName {
			t.Errorf("AcceptPast in the terminal: %q %v", said, err)
		}
	}
	if w.file("list.txt") != mine || w.o.says("for-each-ref") != before {
		t.Fatal("something was done")
	}

	settingsOfGit(t, hasName)
	if status, text := w.press("settle", false); status != "done" {
		t.Fatalf("not merged: %q %q", status, text)
	}
	if who := w.o.says("log", "-2", "--first-parent", "--format=%an %cn", "main"); who != "Ann Ann\nAnn Ann\n" {
		t.Errorf("the merge and the commit before it are by %s", who)
	}
}

// A folder is not prepared for workers without a name, and no repository is begun in it.
func TestPrepareWithoutANameInGit(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	onlyGit(t, git)
	nobody(t)
	p, window := visit(t, r), r.needsOfTerminal(nil).Work
	prepare := func() (status, text any) {
		got := p.ask("/api/do", map[string]any{"section": "work", "action": "prepare"})
		return got["status"], got["text"]
	}
	if status, text := prepare(); status != "refused" || text != "Nothing was prepared, "+noName {
		t.Errorf("on the page: %v %v", status, text)
	}
	if err := window.Prepare(t.Context()); err == nil || err.Error() != "Nothing was prepared, "+noName {
		t.Errorf("in the terminal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(folder, ".git")); err == nil {
		t.Fatal("a repository was begun")
	}
	settingsOfGit(t, hasName)
	if status, text := prepare(); status != "done" {
		t.Fatalf("not prepared: %v %v", status, text)
	}
	if all := window.Functions(t.Context()); !slices.ContainsFunc(all, func(f terminal.Function) bool { return strings.EqualFold(f.Name, "Build") && f.Ready }) {
		t.Errorf("no worker can start: %+v", all)
	}
}
