package marshal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// A build and its merge stand in Logs, and the merged task is not offered again. A declined
// result has a kind of its own there, so that nobody counts it as a merge.
// This test starts git, and only git, in a temporary folder of its own.
func TestBuildAndMergeAreLogged(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder := t.TempDir()
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)

	p := visit(t, r)
	c := r.needsOfTerminal(nil).Work
	if _, err := saveTasks(c, "Task: Make the file\nDo: Write made.txt\nDone: It is there\n"); err != nil {
		t.Fatal(err)
	}
	tasks, err := c.Tasks()
	if err != nil || len(tasks) != 1 {
		t.Fatalf("not one task: %+v %v", tasks, err)
	}
	for _, take := range []bool{false, true} {
		var last terminal.Event
		for last = range c.Build(t.Context(), tasks[0], terminal.Choice{}) {
		}
		if last.Kind != terminal.Finished || last.Stopped {
			t.Fatalf("not built: %+v", last)
		}
		deliver := c.Decline
		if take {
			deliver = func(ctx context.Context, run string) (terminal.Delivery, error) { return c.Accept(ctx, run, "") }
		}
		if _, err := c.Runs(); err != nil { // a click is for what the window shows
			t.Fatal(err)
		}
		if d, err := deliver(t.Context(), last.Job); err != nil || take != (d.Into == "main") {
			t.Fatalf("not delivered: %+v %v", d, err)
		}
		if left, err := c.Tasks(); err != nil || take != (len(left) == 0) {
			t.Fatalf("not the tasks to build: %+v %v", left, err)
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "made.txt")); err != nil {
		t.Fatal(err)
	}
	const of = " of “Make the file”"
	want := []string{"The work" + of + " was merged into main.", "Build" + of + " finished.", "Build" + of + " started.",
		"The work" + of + " was declined.", "Build" + of + " finished.", "Build" + of + " started."}
	f := p.until("the lines in Logs", func(f frame) bool {
		var texts []string
		for _, l := range f.Activity {
			texts = append(texts, l.Text)
		}
		return slices.Equal(texts, want)
	})
	if merged, declined := f.Activity[0].Kind, f.Activity[3].Kind; merged != "merge" || declined != "decline" {
		t.Fatalf("the merge is of the kind %q, what was declined %q", merged, declined)
	}
	for _, l := range r.needsOfInstall().LastLines() { // they go into a report
		if strings.Contains(l, "Make the file") {
			t.Fatalf("a report names the task: %q", l)
		}
	}
}

// When Git knows no name, the page has a button for it, and what is typed there is kept
// for this repository. This test starts git, and only git, as the one above does.
func TestGitNameIsAsked(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder := t.TempDir()
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p := visit(t, r)
	const step = `"step":"git-identity"`
	// No look is under way when it is asked: one that began before there was a repository, or
	// before the name was kept, can still tell the old state.
	looked := func() (page string, over bool) {
		page = p.get("/api/board")
		return page, strings.Contains(page, `"checking":false`)
	}
	soonTrue(t, "the button for the name", func() bool {
		page, over := looked()
		if over && !strings.Contains(page, step) {
			p.do("install", "check", map[string]any{})
		}
		return over && strings.Contains(page, step)
	})
	p.do("install", "identity", map[string]any{"name": "Test Person", "email": "person@example.org"})
	soonTrue(t, "the page without it", func() bool {
		page, over := looked()
		return over && !strings.Contains(page, step)
	})
	cmd := exec.Command(git, "config", "--local", "user.name")
	cmd.Dir = folder
	if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != "Test Person" {
		t.Fatalf("not kept: %q %v", out, err)
	}
}

// What the chat merged and declined has the same two kinds, and a reason that names files
// does not go into a report.
func TestChatDeclineIsNoMerge(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	for _, h := range []work.Happening{{What: "decline", Text: "finished"}, {What: "merge", Text: "finished"}, {What: "decline", Text: "failed: secret.txt is gone"}} {
		h.Chat, h.Title = true, "Greet"
		r.noteOrdered(h)
	}
	kinds := map[string]string{"Putting aside of “Greet” finished.": "decline", "Merge of “Greet” finished.": "merge",
		"Putting aside of “Greet” failed: secret.txt is gone": "decline"}
	p.until("the lines of the chat", func(f frame) bool {
		found := 0
		for _, l := range f.Activity {
			if kinds[l.Text] == l.Kind && l.Kind != "" {
				found++
			}
		}
		return found == len(kinds)
	})
	for _, l := range r.needsOfInstall().LastLines() {
		if strings.Contains(l, "secret") || strings.Contains(l, "Greet") {
			t.Fatalf("a report names it: %q", l)
		}
	}
}
