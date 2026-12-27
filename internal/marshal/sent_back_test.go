package marshal

import (
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// Work that was sent back waits once, in its last version, and the one before counts again
// when the last one is declined. A worker that ended with Marshal was not stopped by the user.
func TestLastVersionWaits(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder, state := t.TempDir(), t.TempDir()
	r, e := beginPlanning(t, folder, state)
	repository(t, git, folder)
	p, _ := startPage(t, r)
	runs := func() (first, second work.Run) {
		all, err := r.work.Runs() // the newest first
		if err != nil || len(all) != 2 {
			t.Fatalf("not two runs: %+v %v", all, err)
		}
		return all[1], all[0]
	}
	finished := func(n int) func() bool {
		return func() bool {
			all, _ := r.work.Runs()
			return len(all) == n && !slices.ContainsFunc(all, func(k work.Run) bool { return k.State != work.RunFinished })
		}
	}
	p.do("work", "build", map[string]any{"text": "Make made.txt"})
	soonTrue(t, "the first version", finished(1))
	all, _ := r.work.Runs()
	p.showsEnded(all[0].ID)
	p.do("work", "goon", map[string]any{"id": all[0].ID, "text": "Make it blue"})
	soonTrue(t, "the second version", finished(2))
	first, second := runs()
	p.showsEnded(second.ID)
	p.shows("which one is the last", rawHas(`"next":"`+second.ID+`"`))
	p.do("work", "decline", map[string]any{"id": second.ID, "decision": p.version(second.ID)})
	p.until("the first one again", func(f frame) bool { return !rawHas(`"next":"`+second.ID+`"`)(f) && rawHas(first.ID)(f) })

	p.do("work", "build", map[string]any{"text": "Stay at it"})
	next(t, e.begun)
	r.close()
	r, _ = beginPlanning(t, folder, state)
	defer r.close()
	all, err = r.work.Runs()
	if err != nil || len(all) != 3 || all[0].State == work.Running || !strings.Contains(all[0].Why, "Marshal was closed") {
		t.Fatalf("not ended with Marshal: %+v %v", all, err)
	}
}

// When the merge of some work was refused, declining what a worker made of it later ends the
// work, in both windows and after a restart. Work that was only sent back counts again; the
// page says so after a restart.
func TestDeclinedLaterVersion(t *testing.T) {
	git := gitHere(t)
	for name, refused := range map[string]bool{"repaired": true, "sent back": false} {
		t.Run(name, func(t *testing.T) {
			folder, state := t.TempDir(), t.TempDir()
			r, _ := beginBuilder(t, folder, state)
			repository(t, git, folder)
			p, _ := startPage(t, r)
			built := func(n int) string {
				t.Helper()
				soonTrue(t, "the work", func() bool {
					all, _ := r.work.Runs()
					return len(all) == n && all[0].State == work.RunFinished && len(r.work.Jobs()) == 0
				})
				all, _ := r.work.Runs()
				p.showsEnded(all[0].ID)
				return all[0].ID
			}
			p.do("work", "build", map[string]any{"text": "Greet"})
			first := built(1)
			if refused {
				own := filepath.Join(folder, "made.txt") // which the work has too
				if err := os.WriteFile(own, []byte("my own\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				p.ask("/api/do", map[string]any{"section": "work", "action": "accept", "id": first, "decision": p.version(first)})
				p.until("why it cannot be taken in", rawHas("No worker can repair that"))
				if all, _ := r.work.Runs(); all[0].State != work.RunFinished {
					t.Fatalf("it was merged: %+v", all[0])
				}
			}
			p.do("work", "goon", map[string]any{"id": first, "text": "Greet louder"})
			second := built(2)
			p.do("work", "decline", map[string]any{"id": second, "decision": p.version(second)})
			check := func(when string) {
				t.Helper()
				all, err := r.needsOfTerminal(nil).Work.Runs() // the newest first
				if err != nil || len(all) != 2 || all[0].State != terminal.RunDeclined || (all[1].State == terminal.RunDeclined) != refused || all[1].GoneOn != refused {
					t.Fatalf("%s in the terminal: %+v %v", when, all, err)
				}
			}
			soonTrue(t, "the decline", func() bool { all, _ := r.work.Runs(); return all[0].State == work.RunDeclined })
			check("the decline")
			r.close()

			r, _ = beginBuilderAgain(t, git, folder, state)
			defer r.close()
			check("the restart")
			visit(t, r).until("both versions", func(f frame) bool {
				runs := shownIn(f).Places.Work.Runs
				return len(runs) == 2 && runs[0].State == web.RunDeclined && !runs[0].Yours && runs[1].Yours == !refused
			})
		})
	}
}

// Finished work goes back to the worker with the user's words, from the page. This test
// starts git, and only git, in a temporary folder of its own.
func TestWorkGoesBack(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder := t.TempDir()
	r, engine := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	c := r.needsOfTerminal(nil).Work
	if _, err := saveTasks(c, "Task: Make the file\nDo: Write made.txt\nDone: It is there\n"); err != nil {
		t.Fatal(err)
	}
	tasks, _ := c.Tasks()
	var last terminal.Event
	for last = range c.Build(t.Context(), tasks[0], terminal.Choice{}) {
	}
	if last.Kind != terminal.Finished {
		t.Fatalf("not built: %+v", last)
	}
	o := next(t, engine.opened)
	own, err := filepath.EvalSymlinks(o.Folder)
	if err != nil {
		t.Fatal(err)
	}
	if o.Folder == r.opened.Folder || o.Services || len(o.Tools) != 2 || !slices.Contains(o.Tools[1].Args, own) || slices.Contains(o.Tools[1].Args, r.opened.Folder) {
		t.Fatalf("not a worker with the tools of its own copy: %+v", o)
	}
	next(t, engine.got)
	p.showsEnded(last.Job)
	p.do("work", "goon", map[string]any{"id": last.Job, "text": "Make it blue"})
	if m := next(t, engine.got); !strings.Contains(m.Text, "Make it blue") {
		t.Fatalf("the worker does not get the words: %q", m.Text)
	}
	if err := os.WriteFile(filepath.Join(folder, "own.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changes, err := c.Sources(t.Context())
	if err != nil || len(changes) == 0 {
		t.Fatalf("no changes of one's own: %+v %v", changes, err)
	}
	if got := p.get("/api/places/work?own=" + url.QueryEscape(changes[0].ID)); !strings.Contains(got, "own.txt") || !strings.Contains(got, "mine") {
		t.Fatalf("the page does not show the own change: %s", got)
	}
	p.until("the second run at its end", func(f frame) bool { return strings.Count(f.raw, "Build of “Make the file” finished.") >= 2 })
}

// showsEnded waits until the page itself shows that this work has ended, and nothing of it
// runs there any more. Only then has a user the button to send it back; the work branch
// knows of the end a moment earlier.
func (p *page) showsEnded(run string) {
	p.t.Helper()
	p.do("work", "reload", map[string]any{})
	p.until("the ended work on the page", func(f frame) bool {
		var d struct {
			Places struct {
				Work struct {
					Jobs []struct{ Run, State string }
					Runs []struct{ ID, State string }
				}
			}
		}
		_ = json.Unmarshal([]byte(f.raw), &d)
		for _, j := range d.Places.Work.Jobs {
			if j.Run == run && j.State == "running" {
				return false
			}
		}
		for _, k := range d.Places.Work.Runs {
			if k.ID == run {
				return k.State != web.RunRunning
			}
		}
		return false
	})
}

// Work that is sent back goes to the model that did it, by its ID, although the page
// knows it by its name.
func TestSentBackToItsModel(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	order := func() engines.Order { // of a worker; other sessions name no model
		t.Helper()
		for {
			if o := next(t, e.opened); o.Model != "" {
				return o
			}
		}
	}
	for _, with := range []map[string]any{{"engine": "claude", "model": "opus"}, {"engine": "claude", "model": "haiku"}} {
		with["text"] = "Greet with " + with["model"].(string)
		p.do("work", "build", with)
		if o := order(); o.Model != with["model"] {
			t.Fatalf("built with %q", o.Model)
		}
		var run string
		soonTrue(t, "the finished work", func() bool {
			all, _ := r.work.Runs()
			run = all[0].ID
			return len(r.work.Jobs()) == 0 && all[0].State != work.Running && all[0].Model == "Opus"
		})
		p.showsEnded(run)
		p.do("work", "goon", map[string]any{"id": run, "text": "Greet louder"})
		if o := order(); o.Model != with["model"] {
			t.Fatalf("sent back to %q instead of %q", o.Model, with["model"])
		}
		soonTrue(t, "the end", func() bool { return len(r.work.Jobs()) == 0 })
	}
}

// Work that was begun without a choice, in the terminal or on the page, is sent back to the
// engine that did it.
func TestSentBackWithoutAChoice(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	for i, begin := range []func(){
		func() {
			for range r.needsOfTerminal(nil).Work.Build(t.Context(), terminal.Task{Title: "Greet", Do: "Greet"}, terminal.Choice{}) {
			}
		},
		func() { p.do("work", "build", map[string]any{"text": "Greet again"}) },
	} {
		done := func(runs int) (first work.Run) {
			soonTrue(t, "finished work", func() bool {
				running := len(r.work.Jobs()) != 0 // before the runs: a worker can end in between
				all, _ := r.work.Runs()
				if len(all) != runs || running {
					return false
				}
				first = all[0]
				return true
			})
			if first.State != work.RunFinished {
				t.Fatalf("not finished: %+v", first)
			}
			return first
		}
		begin()
		before := done(2*i + 1)
		p.showsEnded(before.ID)
		for len(e.opened) > 0 {
			<-e.opened
		}
		p.do("work", "goon", map[string]any{"id": before.ID, "text": "Greet louder"})
		after := done(2*i + 2)
		if o := next(t, e.opened); o.Engine != "claude" || after.Ordered != before.Ordered || after.Model != "Opus" {
			t.Fatalf("sent back as %+v, %+v instead of %+v", o, after.Ordered, before.Ordered)
		}
	}
}
