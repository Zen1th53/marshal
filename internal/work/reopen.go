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
func (h *Head) reopen(ctx context.Context, j *job, run string, p workers.Place, engine, title string) (f workers.Folder, key string) {
	if k, err := h.load(run); err == nil && k.reopens() && k.Choice.Engine == engine && h.needs.Engine.OpenFor != nil {
		if f, err = h.workers.Reuse(ctx, p, k.Path, j.id, title); err == nil {
			j.step("reopen", "Opens the worker's own session again", ActivityDone)
			return f, k.Key
		}
	}
	j.step("reopen", "The worker's own session cannot be opened again, so a new one gets its report", ActivityDone)
	return workers.Folder{}, ""
}
