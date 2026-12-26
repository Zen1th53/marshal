package marshal

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// committing is a played engine whose worker commits by itself, with the lines that tools add.
type committing struct {
	*playedEngine
	git string
}

const signedMessage = "Add the list\n\nIt is short.\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\n\n" +
	"Co-Authored-By: Claude Haiku 5.5 <noreply@anthropic.com>\nCo-Authored-By: Ann <ann@example.org>\n"

func (s committing) Send(ctx context.Context, session engines.Session, m engines.Message) <-chan engines.Event {
	if strings.HasPrefix(m.Text, "You do one task") {
		o := oldProject{git: s.git, folder: s.order.Folder}
		for _, args := range [][]string{{"mv", "main.go", "list.go"}, {"commit", "-q", "-m", signedMessage}} {
			cmd := exec.Command(o.git, args...)
			cmd.Dir = o.folder
			if out, err := cmd.CombinedOutput(); err != nil {
				failed := make(chan engines.Event, 1)
				failed <- engines.Event{Kind: engines.KindFailed, Failed: engines.Failed{Text: string(out)}}
				close(failed)
				return failed
			}
		}
	}
	return s.playedEngine.Send(ctx, session, m)
}

func (o oldProject) says(args ...string) string {
	o.t.Helper()
	cmd := exec.Command(o.git, args...)
	cmd.Dir = o.folder
	out, err := cmd.CombinedOutput()
	if err != nil {
		o.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return string(out)
}

// A worker commits with lines that name its tool. After Accept on the page the user's branch
// has the commit without them, and Marshal's own merge has none either. A person stays.
func TestNoToolIsNamedInTheUsersBranch(t *testing.T) {
	o := oldProject{t: t, git: gitHere(t), folder: t.TempDir()}
	alone(t)
	e := committing{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}, o.git}
	r := beginWith(t, e, o.folder, t.TempDir())
	defer r.close()
	repository(t, o.git, o.folder)
	p, _ := startPage(t, r)
	p.do("work", "build", map[string]any{"text": "Make the list", "engine": "claude"})
	var run work.Run
	p.until("the finished work", func(frame) bool {
		all, _ := r.work.Runs()
		if len(all) != 1 || all[0].State == work.Running || len(r.work.Jobs()) > 0 {
			return false
		}
		run = all[0]
		return true
	})
	if run.State != work.RunFinished {
		t.Fatalf("not finished: %+v", run)
	}
	p.showsEnded(run.ID)
	p.do("work", "accept", map[string]any{"id": run.ID})
	log := o.says("log", "--format=%an %ae %cn %ce%n%B", "main")
	for _, word := range []string{"claude", "anthropic", "generated with", "🤖"} {
		if strings.Contains(strings.ToLower(log), word) {
			t.Errorf("%q is in the user's branch:\n%s", word, log)
		}
	}
	for _, part := range []string{"Add the list\n\nIt is short.", "Co-Authored-By: Ann <ann@example.org>"} {
		if !strings.Contains(log, part) {
			t.Errorf("%q is gone:\n%s", part, log)
		}
	}
	if merges := strings.Fields(o.says("rev-list", "--merges", "main")); len(merges) != 1 {
		t.Errorf("not the one merge of Marshal: %q", merges)
	}
}

// A build that is ordered on the page runs in the mode of Settings for its engine, whatever
// the conversation stands on, and the page has the modes for its form. One that is chosen
// there is the one it runs in.
func TestOrderedBuildHasTheModeOfItsForm(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, f := startPage(t, r)
	p.say(f, "Begin") // in "asks", as the engine does by itself; Settings change after it
	f = p.until("the reply", ended(1))
	if o := next(t, e.opened); o.Mode != "asks" && o.Mode != "" || f.Conversation.Facts.Mode.Current != "asks" {
		t.Fatalf("the conversation began in %q, the page has %q", o.Mode, f.Conversation.Facts.Mode.Current)
	}
	p.do("settings", "set", map[string]any{"id": "permissions", "option": f.option(t, "permissions", "Edits")})

	type shown struct {
		Places struct {
			Work struct {
				Modes map[string]struct {
					Now     string
					Options []struct{ ID, Name string }
				}
				Jobs []struct{ Run, Mode string }
				Runs []struct{ ID, Mode string }
			}
		}
	}
	read := func(f frame) (s shown) {
		_ = json.Unmarshal([]byte(f.raw), &s)
		return s
	}
	f = p.until("the mode of Settings in the form", func(f frame) bool { return read(f).Places.Work.Modes["claude"].Now == "edits" })
	if list := read(f).Places.Work.Modes["claude"].Options; len(list) != 3 || list[2].Name != "Plans" {
		t.Errorf("not the modes of the engine: %+v", list)
	}
	if f.Conversation.Facts.Mode.Current != "asks" {
		t.Error("the conversation has changed its mode")
	}
	for i, one := range []struct{ chosen, id, name string }{{"", "edits", "Edits"}, {"plans", "plans", "Plans"}} {
		p.do("work", "build", map[string]any{"text": "Make it", "engine": "claude", "mode": one.chosen})
		if o := next(t, e.opened); o.Mode != one.id || o.Folder == folder {
			t.Errorf("with %q chosen the worker is opened in %q", one.chosen, o.Mode)
		}
		p.until("the run with its mode", func(f frame) bool {
			runs := read(f).Places.Work.Runs
			return len(runs) == i+1 && slices.ContainsFunc(runs, func(k struct{ ID, Mode string }) bool { return k.Mode == one.name }) && len(r.work.Jobs()) == 0
		})
	}
}

func (f frame) told() []string {
	var all []string
	for _, n := range f.Told {
		all = append(all, strings.Join(append([]string{n.Text}, n.Lines...), "\n"))
	}
	slices.Sort(all)
	return all
}

// What was said of a project of 1.0.8 is said again at every start, with its buttons, until it
// is put away in one of the windows or is over.
func TestNoticesOfTheOldMarshalStay(t *testing.T) {
	o := newOldProject(t)
	o.branch("marshal/RUN-1/hours", "hours.txt")
	o.branch("marshal/RUN-1/prices", "prices.txt")
	o.base(`{"work_mode":"auto"}`, `{"State":"reviewing","Settings":{"work_mode":"auto"},"Tasks":[{"Branch":"marshal/RUN-1/hours"}]}`)
	state := t.TempDir()
	r := o.opened(state)
	defer func() { r.close() }()
	p := visit(t, r)
	// The mode, the run, its work, the memories and the settings.
	first := p.until("all of them", func(f frame) bool { return len(f.Told) == 5 })
	again := func(notices int) frame {
		t.Helper()
		r.close()
		r = o.opened(state)
		p = visit(t, r)
		if all := strings.Split(r.before.said(), "\n"); len(all) != notices {
			t.Errorf("%d notices are told, not %d: %q", len(all), notices, all)
		}
		return p.until("the notices on the page", func(f frame) bool { return len(f.Told) == notices })
	}
	f := again(5)
	if !slices.Equal(f.told(), first.told()) {
		t.Fatalf("not the same after a restart:\n%q\n%q", first.told(), f.told())
	}
	if _, button := f.notice("Make hours.txt"); button != "Look at it tasks/branches" {
		t.Errorf("the button is %q", button)
	}
	if _, button := f.notice("your settings of the earlier Marshal"); button != "Open Settings settings/" {
		t.Errorf("the button is %q", button)
	}

	// One is put away on the page, one in the terminal.
	for _, n := range f.Told {
		if strings.HasPrefix(n.Text, "This is what became of your settings") {
			p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "close-told", "value": n.Number, "request": "close"})
		}
	}
	window := r.needsOfTerminal(nil)
	says := window.Says(t.Context())
	for {
		if s := next(t, says); strings.HasPrefix(s.Text, "Auto is locked") {
			window.PutAway(t.Context(), s.ID)
			break
		}
	}
	p.until("the other three", func(f frame) bool { return len(f.Told) == 3 })
	f = again(3)
	if all := strings.Join(f.told(), "\n"); strings.Contains(all, "Auto is locked") || strings.Contains(all, "your settings") {
		t.Errorf("not the three that nobody put away: %q", all)
	}

	// Work that was merged meanwhile is not told, and what is left still is.
	r.close()
	o.run("merge", "-q", "--no-edit", "marshal/RUN-1/hours")
	r = o.opened(state)
	p = visit(t, r)
	p.until("what is left", func(f frame) bool {
		text, button := f.notice("Make prices.txt")
		return len(f.Told) == 3 && text == workIsLeft+"\nMake prices.txt" && button == "Look at it tasks/branches"
	})

	// An older Marshal that is open names its work as held, and nothing twice.
	r.close()
	end := o.opens()
	defer func() { end() }()
	r = o.opened(state)
	p = visit(t, r)
	p.until("that it is open", func(f frame) bool {
		is, _ := f.notice("has this folder open too")
		held, _ := f.notice("prices.txt")
		return is != "" && held != ""
	})
	if all := r.before.said(); strings.Contains(all, workIsLeft) || strings.Contains(all, "not continued here") || strings.Count(all, "prices.txt") != 1 {
		t.Errorf("not once, and as held: %q", all)
	}
	end()
	end = func() {}
	p.until("the same three when it has ended", func(f frame) bool {
		text, button := f.notice("Make prices.txt")
		return len(f.Told) == 3 && strings.HasPrefix(text, workIsLeft) && button != ""
	})
	r.close()
	o.run("merge", "-q", "--no-edit", "marshal/RUN-1/prices")
	r = o.opened(state)
	if all := r.before.said(); strings.Contains(all, "prices.txt") {
		t.Errorf("merged work is told: %q", all)
	}
}

// The terminal says why the work of an older Marshal is not in its list, too.
func TestTerminalSaysWhyOlderWorkIsHeld(t *testing.T) {
	o := newOldProject(t)
	o.branch("marshal/RUN-1/hours", "hours.txt")
	o.base(`{"work_mode":"manual"}`, `{"State":"dispatching","Settings":{"work_mode":"manual"},"Tasks":[{"Branch":"marshal/RUN-1/hours","State":"handed_in","Title":"Make the hours","ResultCommit":"c1"}]}`)
	o.run("branch", "mine", "marshal/RUN-1/hours")
	o.run("checkout", "-q", "mine")
	o.write(filepath.Join(o.folder, "more.txt"), "more\n")
	o.run("add", "more.txt")
	o.run("commit", "-q", "-m", "More")
	o.run("checkout", "-q", "main")
	end := o.opens()
	r := o.opened(t.TempDir())
	defer r.close()
	list := r.needsOfTerminal(nil).Work.Branches
	names := func(all []terminal.Branch) []string {
		return convert(all, func(b terminal.Branch) string { return b.Name })
	}
	all, err := list(t.Context())
	if err == nil || !strings.Contains(err.Error(), "of the older Marshal waits") || !slices.Equal(names(all), []string{"mine"}) {
		t.Errorf("held: %q %v", names(all), err)
	}
	end()
	soonTrue(t, "the list without a reason", func() bool {
		all, err = list(t.Context())
		return err == nil && slices.Contains(names(all), "marshal/RUN-1/hours")
	})
}
