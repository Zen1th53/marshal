package marshal

import (
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// A worker that waits for its first yes is told as waiting, and a paused one as paused.
func TestStandingWorkerInTheTerminal(t *testing.T) {
	r, _ := orders(t)
	defer r.close()
	window := r.needsOfTerminal(nil)
	soonTrue(t, "the models", r.modelsRead)
	for e := range window.Send(t.Context(), terminal.Message{Text: "builder", Engine: "played", Model: "middle", Effort: "medium"}) {
		if e.Kind == terminal.Question {
			_ = window.AnswerIn(t.Context(), e.Conversation, e.QuestionID, e.Choices[0].ID)
		}
	}
	var j terminal.WorkJob
	soonTrue(t, "the worker that asks", func() bool {
		for _, j = range window.Work.Jobs() {
			return j.Asks != "" && j.Waits != ""
		}
		return false
	})
	if err := window.Work.Pause(j.ID); err != nil {
		t.Fatal(err)
	}
	if all := window.Work.Jobs(); len(all) != 1 || !all[0].Paused {
		t.Fatalf("not paused: %+v", all)
	}
	if n := window.Work.ResumeAll(); n != 1 {
		t.Errorf("%d go on", n)
	}
	if all, err := window.Work.Runs(); err != nil || len(all) != 1 || all[0].Paused || !all[0].Asks {
		t.Errorf("%+v %v", all, err)
	}
	r.work.StopAll()
}

// An ended worker's own session is opened again with the user's words, and stays open until
// it may finish.
func TestReopenFromTheTerminal(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	window := r.needsOfTerminal(nil).Work
	for range window.Build(t.Context(), terminal.Task{Title: "Make made.txt", Do: "Make made.txt"}, terminal.Choice{}) {
	}
	all, err := window.Runs()
	if err != nil || len(all) != 1 || !all[0].Reopens {
		t.Fatalf("not to be opened again: %+v %v", all, err)
	}
	events, second := window.Reopen(t.Context(), all[0].ID, "And why?"), ""
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for range events {
		}
	}()
	soonTrue(t, "the open session", func() bool {
		all, _ := window.Runs()
		for _, k := range all {
			if k.State == terminal.RunRunning && k.Open {
				second = k.ID
			}
		}
		return second != ""
	})
	if err := window.LetFinish(second); err != nil {
		t.Fatal(err)
	}
	<-ended
	soonTrue(t, "the end", func() bool {
		all, _ := r.work.Runs()
		return !slices.ContainsFunc(all, func(k work.Run) bool { return k.State == work.Running })
	})
}

// A worker is held with a press on the page and goes on with another, one or all.
func TestPauseOnThePage(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	for i, press := range []string{"pause", "pauseall"} {
		p.do("work", "build", map[string]any{"text": "Stay at it"})
		next(t, e.begun)
		run := ""
		is := func(state string, paused bool) func() bool {
			return func() bool {
				for _, k := range p.board().Work.Runs {
					if (run == "" || k.ID == run) && k.State == state && k.Paused == paused {
						run = k.ID
						return true
					}
				}
				return false
			}
		}
		soonTrue(t, "the worker on the page", is("running", false))
		p.do("work", press, map[string]any{"id": run, "on": true})
		soonTrue(t, press, is("running", true))
		p.do("work", press, map[string]any{"id": run, "on": false})
		soonTrue(t, "that it goes on to its end", is("finished", false))
		if all := p.board().Work.Runs; len(all) != i+1 {
			t.Fatalf("not the same worker: %+v", all)
		}
	}
}

// An ended worker is spoken to in its own session from the page, until it may finish.
func TestReopenOnThePage(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	p.do("work", "build", map[string]any{"text": "Make made.txt"})
	first, second := "", ""
	soonTrue(t, "the ended worker", func() bool {
		for _, k := range p.board().Work.Runs {
			if k.State == "finished" && k.Reopens {
				first = k.ID
			}
		}
		return first != ""
	})
	p.do("work", "reopen", map[string]any{"id": first, "text": "And why?"})
	soonTrue(t, "the open session", func() bool {
		for _, k := range p.board().Work.Runs {
			if k.ID != first && k.State == "running" && k.Talk {
				second = k.ID
			}
		}
		return second != ""
	})
	p.do("work", "talk", map[string]any{"id": second, "on": false})
	soonTrue(t, "its end", func() bool {
		all, _ := r.work.Runs()
		return !slices.ContainsFunc(all, func(k work.Run) bool { return k.State == work.Running })
	})
}
