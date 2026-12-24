package work

import (
	"context"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/plain"
	"github.com/Zen1th53/marshal/internal/work/review"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

// Review lets a new engine session look at the work of a run. It gets the task
// and the diff and nothing of what the worker said. When the stream ends with
// Finished and was not stopped, the findings are in the run's Review.
func (h *Head) Review(ctx context.Context, o ReviewOrder) <-chan Event {
	k, err := h.ended(o.Run)
	if err != nil {
		return refuse(err.Error())
	}
	return h.start(ctx, false, func(ctx context.Context, j *job) Event {
		return h.review(ctx, j, k, o.Engine)
	})
}

func (h *Head) review(ctx context.Context, j *job, k kept, choice EngineChoice) Event {
	whole := context.WithoutCancel(ctx)
	fail := func(err error) Event { return Event{Kind: Failed, Text: err.Error()} }
	choice, err := h.settled(choice)
	if err != nil {
		return fail(err)
	}
	tip, err := deliver.Tip(whole, git.Run, k.Top, k.Branch)
	if err != nil {
		return fail(err)
	}
	patch, err := deliver.Patch(whole, git.Run, k.Top, k.Base, tip)
	if err != nil {
		return fail(err)
	}
	if patch == "" {
		return Event{Kind: Failed, Text: "This worker changed nothing, so there is nothing to review."}
	}
	files, err := deliver.Diff(whole, git.Run, k.Top, k.Base, tip)
	if err != nil {
		return fail(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}

	// A folder of its own: whatever the reviewer does there reaches no branch.
	h.folders.Lock()
	folder, err := h.workers.Show(whole, workers.Place{Top: k.Top, Sub: k.Sub}, j.id, tip)
	h.folders.Unlock()
	if err != nil {
		return fail(err)
	}
	defer func() {
		h.folders.Lock()
		defer h.folders.Unlock()
		h.workers.Drop(whole, k.Top, folder.Path)
	}()

	t := k.Task
	text := review.Brief(t.Title, t.Do, t.Done, patch, paths, "git diff "+k.Base+" "+tip)
	answer, last := h.converse(ctx, j, folder.Work, choice, Message{Text: text})
	if last.Kind == Failed || last.Stopped {
		return last
	}
	if strings.TrimSpace(answer) == "" {
		return Event{Kind: Failed, Text: "The reviewer ended without an answer."}
	}
	r := &Review{Engine: choice.Engine, Model: choice.Model, At: time.Now(), Findings: []Finding{}}
	if last.Facts.Engine != "" {
		r.Engine = last.Facts.Engine
	}
	if last.Facts.Model != "" {
		r.Model = last.Facts.Model
	}
	named := h.named(folder.Path, k.Sub)
	for _, f := range review.Read(answer) {
		r.Findings = append(r.Findings, Finding{Place: plain.Text(f.Place, named), Wrong: plain.Text(f.Wrong, named), Serious: f.Serious})
	}
	if err := h.change(k.ID, func(k *kept) { k.Review = r }); err != nil {
		return fail(err)
	}
	return last
}
