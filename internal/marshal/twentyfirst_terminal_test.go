package marshal

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// The engine's own list stands with its reply in the terminal after a restart too.
func TestToDoAfterARestartInTheTerminal(t *testing.T) {
	alone(t)
	folder, state := t.TempDir(), t.TempDir()
	engine := stepping{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{}, 2)}
	engine.goOn <- struct{}{}
	engine.goOn <- struct{}{}
	r, id := beginWith(t, engine, folder, state), ""
	for e := range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "Begin"}) {
		id = e.Conversation
	}
	r.close()

	r = beginWith(t, engine, folder, state)
	defer r.close()
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), id)
	if err != nil || len(past) != 2 {
		t.Fatalf("not the conversation: %+v %v", past, err)
	}
	if want := []terminal.ToDoStep{{Text: "Look", State: terminal.ActivityDone}, {Text: "Change"}}; !slices.Equal(past[1].Steps, want) {
		t.Fatalf("not the list: %+v", past[1].Steps)
	}
}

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

// The reviews of the user's own changes come to the terminal, under the ID of what they are of.
func TestOwnReviewsInTheTerminal(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	if err := os.WriteFile(filepath.Join(folder, "mine.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	window := r.needsOfTerminal(nil).Work
	of, err := window.Sources(t.Context())
	if err != nil || len(of) == 0 {
		t.Fatalf("no changes: %+v %v", of, err)
	}
	e.look <- struct{}{}
	for range window.ReviewChanges(t.Context(), of[0].ID, terminal.Choice{}) {
	}
	if all, err := window.OwnReviews(); err != nil || len(all) != 1 || all[0].ID != of[0].ID || all[0].Review.At.IsZero() {
		t.Fatalf("not kept: %+v %v", all, err)
	}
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
