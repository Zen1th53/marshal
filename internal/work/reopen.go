package work

import (
	"context"

	"github.com/Zen1th53/marshal/internal/work/leftover"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

// reopens reports whether the session of an ended worker can be opened again: an engine
// may keep a session by the folder it was in, so that has to be there still.
func (k kept) reopens() bool { return k.Key != "" && leftover.There(k.Path) }

// reopen gives the folder of an ended worker to the next one, on a branch of its own, so
// that the branch before it stays as it was. key is empty when that cannot be; then the
// next worker begins as any other. Its caller holds the folders.
func (h *Head) reopen(ctx context.Context, j *job, next *kept, run string, p workers.Place, engine, account, title string) (f workers.Folder, key string) {
	if k, err := h.load(run); err == nil && k.reopens() && h.workers.Owns(ctx, k.folder()) && k.Choice.Engine == engine && k.Account == account { // an account has its own sessions
		planned := h.workers.Plan(ctx, p, j.id, title)
		next.Path, next.Branch = k.Path, planned.Branch
		if h.save(*next) == nil {
			if f, err = h.workers.Reuse(ctx, p, k.Path, planned.Branch); err == nil {
				_ = h.change(run, func(old *kept) { old.Path = "" }) // the next one has it now, and nobody else gets it too
				j.mu.Lock()
				j.key = k.Key // it is still the one to open when this fails
				j.mu.Unlock()
				j.step("reopen", "Opens the worker's own session again", ActivityDone)
				return f, k.Key
			}
		}
	}
	j.step("reopen", "The worker's own session cannot be opened again, so a new one gets its report", ActivityDone)
	return workers.Folder{}, ""
}
