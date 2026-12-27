package marshal

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// The place on the map that goes with a task is what the user saw at the click. When work that
// was accepted since has added or changed a file there, a worker that has not begun yet begins
// with the place as it is now. Once it has begun, a change there is asked about at Accept.

// chosenKind keeps what was chosen by its reference, and nowKind the reference that has taken
// its place.
const chosenKind, nowKind = "chosen-place", "chosen-place-now"

type chosenPlace struct {
	Selection architecture.Selection
	Branches  []string
}

// resolvePlace is ResolvePlace, and remembers what was chosen.
func (r *root) resolvePlace(ctx context.Context, s architecture.Selection, words string) (architecture.Pointed, error) {
	at, err := r.mapped.ResolvePlace(ctx, s, words)
	if err == nil {
		if data, bad := json.Marshal(chosenPlace{s, at.Branches}); bad == nil { // without it the place has to be chosen again
			_ = r.opened.Put(project.Record{Kind: chosenKind, Key: at.Reference, Bytes: data, Time: time.Now()})
		}
	}
	return at, err
}

// chosenAs is what was chosen on the map under this reference. An engine can name others.
func (r *root) chosenAs(reference string) (was chosenPlace, known bool) {
	one, found, err := r.opened.Get(chosenKind, reference)
	known = err == nil && found && json.Unmarshal(one.Bytes, &was) == nil
	return was, known
}

// placeNow is the reference that counts for this one.
func (r *root) placeNow(reference string) string {
	if reference == "" {
		return ""
	}
	if one, found, err := r.opened.Get(nowKind, reference); err == nil && found {
		return string(one.Bytes)
	}
	return reference
}

// seenAnew gives a place that has changed the reference of what it is now, for work that has not
// begun. It is false when the place is gone or lies in another branch now, and while finished work
// of that place waits for the user: its Accept asks about the change.
func (r *root) seenAnew(ctx context.Context, reference string) (now string, ok bool) {
	runs, err := r.work.SavedRuns()
	if err != nil || slices.ContainsFunc(runs, func(k work.Run) bool {
		return k.Task.Reference == reference && k.Branch != "" && k.Next == "" && !k.Empty &&
			k.State != work.Running && k.State != work.RunAccepted && k.State != work.RunDeclined
	}) {
		return "", false
	}
	was, known := r.chosenAs(r.placeNow(reference))
	if !known {
		return "", false
	}
	m, err := r.mapped.Map()
	if err != nil {
		return "", false
	}
	was.Selection.Revision, was.Selection.Digest = m.Revision, m.Digest
	at, err := r.resolvePlace(ctx, was.Selection, "")
	if err != nil || !slices.Equal(at.Branches, was.Branches) {
		return "", false
	}
	return at.Reference, r.opened.Put(project.Record{Kind: nowKind, Key: reference, Bytes: []byte(at.Reference), Time: time.Now()}) == nil
}

// headToBegin is treeHead for work that is about to begin. The task keeps its own reference.
func (r *root) headToBegin(ctx context.Context, address, reference string) (architecture.TreeHead, error) {
	head, err := r.treeHead(ctx, address, r.placeNow(reference))
	if errors.Is(err, architecture.ErrPlaceChanged) && reference != "" {
		if now, ok := r.seenAnew(ctx, reference); ok {
			head, err = r.treeHead(ctx, address, now)
		}
	}
	if err == nil && reference != "" {
		head.Reference = reference
	}
	return head, err
}

// toolsInBranch are the lookup tools of a worker that begins now.
func (r *root) toolsInBranch(ctx context.Context, program, folder, reference string) (architecture.Launch, error) {
	start, err := r.mapped.ToolsFor(ctx, program, folder, r.placeNow(reference))
	if errors.Is(err, architecture.ErrPlaceChanged) {
		if now, ok := r.seenAnew(ctx, reference); ok {
			start, err = r.mapped.ToolsFor(ctx, program, folder, now)
		}
	}
	return start, err
}
