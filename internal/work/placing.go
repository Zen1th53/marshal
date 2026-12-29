package work

import (
	"context"
	"slices"
	"time"
)

// Work of a tree needs its place there before a worker can begin, and the user can be asked for
// it. That work is among the jobs already, under the name that it keeps, so its question reaches
// every window and is answered like all others.

type placeKey struct{}

// PlaceAsker puts a question to the user and waits for the click. answered is false when the
// work was stopped meanwhile. Head names the question.
type PlaceAsker func(ctx context.Context, q Question) (choice string, answered bool)

// AsksPlace is how Resolve asks where the work belongs whose place it looks for. It is nil where
// nobody can be asked in the work itself, as for an order of the chat, or a merge.
func AsksPlace(ctx context.Context) PlaceAsker {
	ask, _ := ctx.Value(placeKey{}).(PlaceAsker)
	return ask
}

// asksPlace is the ctx for Resolve in a job that a window ordered.
func (h *Head) asksPlace(ctx context.Context, j *job) context.Context {
	if j.chat {
		return ctx
	}
	var ask PlaceAsker = func(asking context.Context, q Question) (string, bool) { return h.askPlace(asking, j, q) }
	return context.WithValue(ctx, placeKey{}, ask)
}

func (h *Head) askPlace(ctx context.Context, j *job, q Question) (choice string, answered bool) {
	if ctx.Err() != nil || j.ctx.Err() != nil {
		return "", false
	}
	q.ID, q.At = "place-"+newID(), time.Now()
	place := &unanswered{Question: q, click: make(chan string, 1)}
	j.mu.Lock()
	j.place, j.asked = place, []Question{q}
	j.mu.Unlock()
	j.tell(Event{Kind: Asked, Question: q})
	h.changed()
	select {
	case choice = <-place.click:
	case <-ctx.Done():
	case <-j.ctx.Done():
	}
	j.mu.Lock()
	j.place = nil
	if j.ctx.Err() == nil { // else as with every question that a stop leaves behind
		j.asked = nil
	}
	j.mu.Unlock()
	if answered = choice != "" && ctx.Err() == nil && j.ctx.Err() == nil; !answered { // a stop counts before a click
		choice = ""
		j.tell(Event{Kind: Withdrawn, Question: Question{ID: q.ID}})
	}
	h.changed()
	return choice, answered
}

// placed takes the answer to the question of askPlace. mine is false for another one.
func (j *job) placed(question, choice string) (mine bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.place == nil || j.place.ID != question || j.ended || j.ctx.Err() != nil || !slices.ContainsFunc(j.place.Choices, func(c Choice) bool { return c.ID == choice }) {
		return false
	}
	j.place.click <- choice // it has room for the one
	j.place, j.asked = nil, nil
	return true
}

// born says that the work has its place, so that from now on there is a run of it.
func (j *job) born() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.unborn = false
}

func (j *job) isUnborn() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.unborn
}

// unplaced are the tasks of the work that has no place yet. No run speaks for them.
func (h *Head) unplaced() (tasks []Task) {
	for _, j := range h.running() {
		if j.isUnborn() {
			tasks = append(tasks, j.task)
		}
	}
	return tasks
}
