package work

import (
	"context"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/plain"
)

// Build gives a task to a new worker: a new engine session in a folder and on a
// branch of its own. Several can run at once. The Job of the events is the ID of
// the run. Nobody has to read the stream; the run goes on.
func (h *Head) Build(ctx context.Context, o BuildOrder) <-chan Event {
	task := o.Task
	task.Title, task.Do = strings.TrimSpace(task.Title), strings.TrimSpace(task.Do)
	if task.Title == "" {
		task.Title, _, _ = strings.Cut(task.Do, "\n")
		if r := []rune(task.Title); len(r) > 72 {
			task.Title = string(r[:71]) + "…"
		}
	}
	if task.Title == "" {
		return refuse("This task has no text yet.")
	}
	return h.start(ctx, true, func(ctx context.Context, j *job) Event {
		return h.build(ctx, j, task, o.Engine)
	})
}

func (h *Head) build(ctx context.Context, j *job, task Task, choice EngineChoice) Event {
	// What has begun is ended and saved also after a stop.
	whole := context.WithoutCancel(ctx)
	place, err := h.workers.Look(whole, h.needs.Folder)
	if err != nil {
		return Event{Kind: Failed, Text: err.Error()}
	}
	if choice, err = h.settled(choice); err != nil {
		return Event{Kind: Failed, Text: err.Error()}
	}
	lock, err := h.hold()
	if err != nil {
		return Event{Kind: Failed, Text: err.Error()}
	}
	k := kept{
		Run: Run{ID: j.id, Task: task, Engine: choice.Engine, Model: choice.Model, State: Running, Started: time.Now(), Into: place.Branch},
		Top: place.Top, Sub: place.Sub, Base: place.Base, Lock: lock,
	}
	if err := h.save(k); err != nil {
		return Event{Kind: Failed, Text: err.Error()}
	}
	j.step("folder", "Makes a folder and a branch for the worker", ActivityStarted)
	h.folders.Lock()
	folder, err := h.workers.Start(whole, place, j.id, task.Title)
	h.folders.Unlock()
	if err != nil {
		j.step("folder", "Makes a folder and a branch for the worker", ActivityFailed)
		return h.endRun(k, Event{Kind: Failed, Text: err.Error()})
	}
	j.step("folder", "Makes a folder and a branch for the worker", ActivityDone)
	if h.workers.Unsaved(whole, place) {
		j.step("unsaved", "Starts from your last commit; changes you have not committed are not in it", ActivityDone)
	}
	k.Branch, k.Path = folder.Branch, folder.Path
	if err := h.save(k); err != nil {
		return h.endRun(k, Event{Kind: Failed, Text: err.Error()})
	}

	report, last := h.converse(ctx, j, folder.Work, choice, Message{Text: brief(task)})
	k.Report = plain.Text(report, h.named(folder.Path, place.Sub))
	if last.Facts.Engine != "" {
		k.Engine = last.Facts.Engine
	}
	if last.Facts.Model != "" {
		k.Model = last.Facts.Model
	}
	if err := h.workers.Settle(whole, folder, task.Title); err != nil {
		last = Event{Kind: Failed, Text: err.Error()}
	}
	return h.endRun(k, last)
}

// endRun saves how a run ended and returns the last event of its stream.
func (h *Head) endRun(k kept, last Event) Event {
	k.Ended = time.Now()
	switch {
	case last.Kind == Failed:
		k.State, k.Why, k.Button = RunFailed, last.Text, last.Button
	case last.Stopped:
		k.State = RunStopped
	default:
		k.State = RunFinished
	}
	h.records.Lock()
	defer h.records.Unlock()
	if err := h.save(k); err != nil {
		return Event{Kind: Failed, Text: err.Error()}
	}
	return last
}

// named is how files are named in what an engine wrote: relative to the project,
// whether they are in the folder it worked in or in the user's own.
func (h *Head) named(top, sub string) []plain.Folder {
	return append(plain.Folders(top, sub, h.needs.Folder), plain.Folders(h.needs.Folder, "", h.needs.Folder)...)
}

// brief is what a worker is told.
func brief(t Task) string {
	text := `You do one task in a project. The folder you are in is a copy of the project made only for you, on its own Git branch. Work only in this folder and stay on this branch. You may commit; what you leave uncommitted is committed for you when you end. Do not push and do not merge.
Write in the language of the user's order; the task below is written in it.
End with a few plain sentences for the user: what you did, and what you did not do or could not check. Name files relative to the project's folder, and use no Markdown.

The task: ` + t.Title
	if t.Do != "" {
		text += "\nWhat is to be done: " + t.Do
	}
	if t.Done != "" {
		text += "\nIt is done when: " + t.Done
	}
	return text
}
