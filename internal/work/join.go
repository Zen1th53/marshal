package work

import (
	"context"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

// JoinTree is the Connect click. It prepares a result for a later Accept.
func (h *Head) JoinTree(ctx context.Context, run string) <-chan Event {
	return h.joinTree(ctx, run, "")
}

// JoinTreeAt starts a connection only for the Run.Decision shown by the window.
func (h *Head) JoinTreeAt(ctx context.Context, run, decision string) <-chan Event {
	if decision == "" {
		return refuse(staleDecision.Error())
	}
	return h.joinTree(ctx, run, decision)
}

func (h *Head) joinTree(ctx context.Context, run, decision string) <-chan Event {
	k, err := h.ended(run)
	if err != nil {
		return refuse(err.Error())
	}
	if decision != "" && k.decision() != decision {
		return refuse(staleDecision.Error())
	}
	if len(k.Join) == 0 || k.Commit == "" || k.Scope.Folder == "" || k.State == RunAccepted || k.State == RunDeclined || k.JoinJob != "" || k.ConnectBranch != nil && !*k.ConnectBranch {
		return refuse("There is no branch waiting to be connected.")
	}
	j, err := h.begin(ctx, about{what: "join", run: run, title: k.Task.Title, terms: k.Terms.in(k.Mode)}, func(ctx context.Context, j *job) Event {
		if err := h.setJoin(k, j.id, ""); err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		k.JoinJob, k.ConnectBranch = j.id, new(true)
		joined, last := h.prepareJoin(ctx, j, k)
		if ctx.Err() != nil {
			joined = ""
			last = Event{Kind: Finished, Stopped: true}
		}
		id := j.id
		if joined == "" {
			id = ""
		}
		if err := h.setJoin(k, id, joined); err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		return last
	})
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

// UndoJoin reopens either choice. An outstanding reply can no longer publish.
func (h *Head) UndoJoin(run string) error {
	k, err := h.ended(run)
	if err != nil {
		return err
	}
	if k.ConnectBranch == nil {
		return staleDecision
	}
	if err = h.setJoin(k, "", ""); err == nil && k.JoinJob != "" {
		h.Stop(k.JoinJob)
	}
	return err
}

func (h *Head) setJoin(k kept, jobID, result string) error {
	unlock, err := h.projectLock()
	if err != nil {
		return err
	}
	defer unlock()
	// A replacement is recorded on another run. The original record
	// alone cannot tell whether this result still represents the task.
	if jobID != "" && k.JoinJob == "" {
		all, err := h.everyRun()
		if err != nil {
			return err
		}
		for _, r := range all {
			if r.ID == k.ID && r.Newer != "" {
				return staleDecision
			}
		}
	}
	saved := false
	err = h.change(k.ID, func(now *kept) {
		if now.decision() != k.decision() || now.State == RunAccepted || now.State == RunDeclined || now.PendingSource != "" {
			return
		}
		if jobID == "" {
			now.JoinJob, now.Joined, now.ConnectBranch = "", "", nil
		} else {
			now.JoinJob, now.Joined, now.ConnectBranch = jobID, result, new(true)
		}
		saved = true
	})
	if err == nil && !saved {
		return staleDecision
	}
	return err
}

func (h *Head) prepareJoin(ctx context.Context, j *job, k kept) (string, Event) {
	fail := func(err error) (string, Event) { return "", Event{Kind: Failed, Text: err.Error()} }
	held, _, err := h.tree()
	if err != nil {
		return fail(err)
	}
	if !held || h.needs.CheckTree == nil || h.needs.Engine.OpenFor == nil {
		return fail(errors.New("Marshal cannot check a connection here. You can keep the branch separate."))
	}
	choice, err := h.chosenFor(j, Worker, k.Choice)
	if err != nil {
		return fail(err)
	}
	git := h.workers.Git
	tip, err := deliver.Tip(ctx, deliver.Git(git), k.Top, k.Branch)
	if err != nil || tip != k.Commit {
		return fail(deliver.SourceChanged)
	}
	h.folders.Lock()
	f, err := h.workers.Show(ctx, workers.Place{Top: k.Top, Sub: k.Sub}, j.id, tip)
	h.folders.Unlock()
	if f.Path != "" {
		defer func() {
			h.folders.Lock()
			defer h.folders.Unlock()
			h.workers.Drop(context.WithoutCancel(ctx), k.Top, f.Path)
		}()
	}
	if err != nil {
		return fail(err)
	}
	message := "Connect the branch at " + k.Scope.Folder + " to existing code. Edit only the named existing files outside that branch, in this copy. Do not commit or switch branches. Apply these requests in order:\n" + strings.Join(k.Join, "\n")
	_, last := h.converse(ctx, j, Worker, f.Work, choice, k.Language, Message{Text: message})
	if last.Kind != Finished || last.Stopped || ctx.Err() != nil {
		return "", last
	}
	joined, err := connect.Save(ctx, connect.Git(git), f.Path, tip)
	if err != nil {
		return fail(err)
	}
	if err = h.checkJoin(ctx, k, tip, joined); err != nil {
		return fail(err)
	}
	unclear, err := h.needs.CheckTree(ctx, TreeChange{Scope: k.Scope, Repository: k.Top, Sub: k.Sub, Base: k.Base, BeforeJoin: tip, Result: joined, Joining: true})
	if err != nil {
		return fail(err)
	}
	if unclear != "" {
		j.tell(Event{Kind: TextPiece, Text: "\n" + unclear})
	}
	return joined, last
}

func (h *Head) checkJoin(ctx context.Context, k kept, before, after string) error {
	return connect.Check(ctx, connect.Git(h.workers.Git), k.Top, k.Sub, k.Scope.Folder, before, after, k.Join)
}

func (h *Head) applyJoin(ctx context.Context, k kept, combined string) (string, error) {
	result, err := connect.Apply(ctx, connect.Git(h.workers.Git), k.Top, combined, k.Joined)
	if err != nil {
		return "", err
	}
	return result, h.checkJoin(ctx, k, combined, result)
}
