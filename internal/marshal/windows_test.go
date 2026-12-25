package marshal

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// A second Web window, which shares nothing with the first but the root, gets the
// reply of a turn that the first one started, and can answer its question. The
// terminal window hears of the same turn.
func TestAnotherWindowFollows(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Begin")
	f = p.until("the first reply", ended(1))

	window, err := r.web.Serve(0, r.needsOfWeb())
	if err != nil {
		t.Fatal(err)
	}
	defer window.Close()
	other := visitWindow(t, window)
	g := other.until("an empty page", func(f frame) bool { return f.Conversation.ID != "" })
	other.conversation(g, "resume", other.conversation(g, "sessions", "").Sessions[0].ID)
	other.until("the first reply in the other window", ended(1))
	news := r.needsOfTerminal(nil).News(t.Context())

	p.say(f, "Please ask")
	g = other.until("the question in the other window", func(f frame) bool { return len(f.Thread.Turns) == 2 && f.Decision != nil })
	yes := g.Decision.Choices[0]
	other.act(g, "choice:"+yes.ID+"/"+yes.Value, map[string]any{"action": "decide", "choice": yes.ID, "value": yes.Value, "cardRevision": g.Decision.Revision, "planDigest": ""})
	for name, one := range map[string]*page{"first": p, "other": other} {
		last := one.until("the reply in the "+name+" window", ended(2)).Thread.Turns[1]
		text := ""
		for _, b := range last.Blocks {
			if b.Kind == "text" {
				text += b.Text
			}
		}
		if last.Prompt != "Please ask" || text != "You chose y.All done." {
			t.Fatalf("not the reply in the %s window: %+v", name, last)
		}
	}
	for _, kind := range []terminal.NewsKind{terminal.ReplyBegan, terminal.ReplyAsks, terminal.ReplyGoesOn, terminal.ReplyEnded} {
		if n := next(t, news); n.Kind != kind || n.Conversation == "" {
			t.Fatalf("the terminal window hears %+v, not %v", n, kind)
		}
	}
}

// A page that was open before a restart opens again with its button: Marshal is at
// the same address, knows the browser's key and gives it a link that works.
func TestPageOpensAgain(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, _ := begin(t, folder, state)
	old := visit(t, r)
	r.close()
	r, _ = begin(t, folder, state)
	defer r.close()
	key, _ := old.key.(string)
	link := (&page{t: t, base: old.base, bearer: key}).post("/api/again", nil).Link
	visitLink(t, old.base+link).until("the engines in the page that was opened again", func(f frame) bool { return f.Conversation.Facts.Model.Current == "opus" })
}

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
	if _, err := c.SaveTasks("Task: Make the file\nDo: Write made.txt\nDone: It is there\n"); err != nil {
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
			deliver = c.Accept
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
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	p := visit(t, r)
	p.do("install", "check", map[string]any{})
	p.until("the button for the name", rawHas(`"step":"git-identity"`))
	p.do("install", "identity", map[string]any{"name": "Test Person", "email": "person@example.org"})
	p.until("the page without it", func(f frame) bool { return !rawHas(`"step":"git-identity"`)(f) && rawHas(`"checking":false`)(f) })
	cmd := exec.Command(git, "config", "--local", "user.name")
	cmd.Dir = folder
	if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != "Test Person" {
		t.Fatalf("not kept: %q %v", out, err)
	}
}

// repository makes the folder a project with one commit.
func repository(t *testing.T, git, folder string) {
	t.Helper()
	t.Setenv("PATH", filepath.Dir(git))
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "Test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.org")
	}
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-q", "-m", "Begin"}} {
		cmd := exec.Command(git, args...)
		cmd.Dir = folder
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// What the root writes for the windows in words of its own.
func TestWords(t *testing.T) {
	toolTitle := newHeads().toolTitle
	if got := toolTitle("marshal-memory", "memory_remember", []byte(`{"title":"Schedule"}`)); got != "Remember: Schedule" {
		t.Errorf("not the title of a memory tool: %q", got)
	}
	if got := toolTitle("marshal-lookup", "project_overview", nil); got != "Look over the project" {
		t.Errorf("not the title of a lookup tool: %q", got)
	}
	if got := toolTitle("marshal-work", "work_build", nil); got != "Start a worker" {
		t.Errorf("not the title of a work tool: %q", got)
	}
	if got := toolTitle("other", "memory_remember", nil); got != "" {
		t.Errorf("a title for a tool without one: %q", got)
	}
	if got := limitWords([]engines.Limit{{Title: "Codex", Name: "5h limit", Used: 42}, {Title: "Codex", Name: "weekly limit", Used: 104}}); got != "Codex 5h limit 58% left · Codex weekly limit 0% left" {
		t.Errorf("not the limits: %q", got)
	}
	if e := toWebEngine(offer{engine: engines.Engine{Name: "antigravity"}}); e.ID != "agy" || fromWebWith(web.WorkWith{Engine: e.ID}).Engine != "antigravity" {
		t.Errorf("not the page's name of Antigravity: %+v", e)
	}
}

// limited is the played engine with limits whose names say already what they are for.
type limited struct{ *playedEngine }

func (l limited) Accounts() []engines.Account {
	all := l.playedEngine.Accounts()
	all[1].Limits = append(all[1].Limits, engines.Limit{Name: "Opus weekly", Pool: "Opus"}, engines.Limit{Name: "Extra usage: Monthly spend limit", Pool: "Extra usage"})
	return all
}

// The terminal window says whose limit it is, once.
func TestLimitIsNamedOnce(t *testing.T) {
	alone(t)
	r := beginWith(t, limited{&playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}}, t.TempDir(), t.TempDir())
	defer r.close()
	all, err := r.limitsOfTerminal(t.Context())
	if err != nil || len(all) != 3 || all[0].Name != "5h limit" || all[1].Name != "Opus weekly" || all[2].Name != "Extra usage: Monthly spend limit" {
		t.Fatalf("not the names: %+v %v", all, err)
	}
}

// silent is the played engine with one that was asked and tells no limits.
type silent struct{ *playedEngine }

func (s silent) Accounts() []engines.Account {
	return append(s.playedEngine.Accounts(), engines.Account{Engine: "antigravity", Usual: true, NoLimits: "Antigravity does not tell its limits.", TellsNone: true})
}

// The terminal window hears it only of an engine that was asked; "Not asked yet." alone
// would not say that it is about limits.
func TestOnlyAnAskedEngineTellsNoLimits(t *testing.T) {
	alone(t)
	r := beginWith(t, silent{&playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}}, t.TempDir(), t.TempDir())
	defer r.close()
	for id, want := range map[string]string{"codex": "", "antigravity": "Antigravity does not tell its limits."} {
		if got := r.toTerminalState(install.EngineState{ID: id}).NoLimits; got != want {
			t.Errorf("%s: %q", id, got)
		}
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
