package work

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/goal"
	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/ownership"
	"github.com/Zen1th53/marshal/internal/work/plain"
	"github.com/Zen1th53/marshal/internal/work/plan"
)

const (
	planKind = "work-plan"
	planKey  = "tasks"
)

// ErrNotYet is in the answer to an Accept that merged nothing because the user has to choose
// something first or press once more. Nothing went wrong then.
var ErrNotYet = errors.New("Nothing was merged yet.")

// ErrConnectingAgain is in the answer to an Accept that merged nothing because the user's
// branch had changed: the connection is made again by itself, and nothing went wrong.
var ErrConnectingAgain = errors.New("The connection is made again.")

// ErrBranchDeferred tells Resolve callers the user chose to postpone this branch.
var ErrBranchDeferred = errors.New("This branch was left for later.")

// Plan lets an engine split an order into tasks. When the stream ends with
// Finished and was not stopped, the new tasks stand after those that were there,
// which stay as they are.
func (h *Head) Plan(ctx context.Context, o PlanOrder) <-chan Event {
	j, err := h.newPlan(ctx, o, false, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

// newPlan plans an order. With change the order is what is to change in the open
// tasks, and the answer takes their place.
func (h *Head) newPlan(ctx context.Context, o PlanOrder, change, chat bool) (*job, error) {
	if strings.TrimSpace(o.Text) == "" && len(o.Files) == 0 {
		return nil, errors.New("There is no order to plan yet.")
	}
	held, _, err := h.tree()
	if err != nil {
		return nil, err
	}
	var open []Task
	if change {
		var err error
		if open, err = h.openTasks(); err != nil {
			return nil, err
		}
		if len(open) == 0 {
			return nil, errors.New("There is no open task to change.")
		}
		if err = h.mayPlan(open); err != nil {
			return nil, err
		}
	}
	return h.begin(ctx, about{what: "plan", title: oneLine(o.Text, 80), chat: chat, terms: o.Terms.in(o.Mode)}, func(ctx context.Context, j *job) Event {
		choice, err := h.chosenFor(j, Planner, o.Engine)
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		g, _ := h.Goal()
		spoken := language.Of(o.Text)
		reply := h.replyLanguage(spoken)
		text := plan.Brief(o.Text, reply.Ask(), held) + h.toldNotes(g)
		if change {
			text += goal.Change(plan.Write(toPlan(open)))
		}
		answer, last := h.converse(ctx, j, Planner, h.needs.Folder, choice, reply, Message{Text: text, Files: o.Files})
		if last.Kind == Failed || last.Stopped {
			return last
		}
		_, tasks := plan.Read(answer)
		if len(tasks) == 0 {
			return Event{Kind: Failed, Text: "The answer has no tasks in it, so your task list stays as it was."}
		}
		named := h.named(h.needs.Folder, "")
		var resolved []Task
		deferred := make(map[string]bool)
		for _, t := range tasks {
			if held && !ownership.Valid(t.Head) {
				return Event{Kind: Failed, Text: "Each task needs one tree head. Your task list stays as it was."}
			}
			task := Task{Reference: o.Reference, Head: t.Head, Title: plain.Text(t.Title, named), Do: plain.Text(t.Do, named), Done: plain.Text(t.Done, named)}
			if held {
				if deferred[task.Head] {
					continue
				}
				scope, err := h.resolve(h.asksPlace(ctx, j), task)
				if ctx.Err() != nil {
					return Event{Kind: Finished, Stopped: true, Facts: last.Facts}
				}
				if errors.Is(err, ErrBranchDeferred) {
					deferred[task.Head] = true
					continue
				}
				if err != nil {
					return Event{Kind: Failed, Text: err.Error()}
				}
				task.Reference = scope.Reference
			} else {
				task.Head, task.Reference = "", ""
			}
			task.Said = j.began.UTC().Round(0)
			for _, old := range open { // the new plan was made of their words
				if old.Said.Before(task.Said) {
					task.Said = old.Said
				}
			}
			resolved = append(resolved, task)
		}
		if len(deferred) > 0 {
			j.tell(Event{Kind: TextPiece, Text: "\nTasks for postponed branches were left out."})
			if len(resolved) == 0 {
				return last
			}
		}
		if change {
			err = h.replaceOpen(open, resolved, spoken)
		} else if err = h.addTasks(resolved, spoken); err == nil {
			h.ordered(o.Text)
		}
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		return last
	})
}

// Tasks returns the task list. The text of an error is a sentence for the user,
// here and in every function of this branch.
func (h *Head) Tasks() ([]Task, error) {
	r, found, err := h.needs.Store.Load(planKind, planKey)
	if err != nil {
		return nil, errors.New("The task list could not be read.")
	}
	var tasks []Task
	if found && (json.Unmarshal(r.Data, &tasks) != nil || tasks == nil) {
		return nil, errors.New("The saved task list is damaged.")
	}
	seen := map[string]bool{}
	for _, task := range tasks {
		if task.ID == "" || seen[task.ID] {
			return nil, errors.New("The saved task list is damaged.")
		}
		seen[task.ID] = true
	}
	return tasks, nil
}

// TasksText returns editable text and the revision to send back with that edit.
func (h *Head) TasksText() (text, revision string, err error) {
	tasks, err := h.Tasks()
	if err != nil {
		return "", "", err
	}
	return plan.Write(toPlan(tasks)), taskRevision(tasks), nil
}

func taskRevision(tasks []Task) string {
	data, _ := json.Marshal(tasks)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// SaveTasksText replaces the list only if the original revision still matches. Any text is
// good: what stands in no task becomes one, and an empty text empties the list.
func (h *Head) SaveTasksText(text, revision string) ([]Task, error) {
	before, tasks := plan.Read(text)
	if before != "" {
		title, do, _ := strings.Cut(before, "\n")
		tasks = append([]plan.Task{{Title: strings.TrimSpace(title), Do: strings.TrimSpace(do)}}, tasks...)
	}
	return h.keepTasks(tasks, revision)
}

// addTasks puts tasks after those that are there. When those cannot be read,
// nothing is saved, so they are never lost to a new plan.
func (h *Head) addTasks(list []Task, spoken language.Language) error {
	unlock, lockErr := h.lockWork()
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	h.taskWrites.Lock()
	defer h.taskWrites.Unlock()
	tasks, err := h.Tasks()
	if err != nil {
		return errors.New(err.Error() + " The new tasks were not added.")
	}
	var ids []string
	for _, t := range list {
		t.ID = newID()
		if t.Said.IsZero() {
			t.Said = now()
		}
		ids = append(ids, t.ID)
		tasks = append(tasks, t)
	}
	h.keepLanguage(ids, spoken)
	return h.storeTasks(tasks)
}

// keepTasks saves a list in the place of the old one. A task whose title stayed keeps its ID.
func (h *Head) keepTasks(list []plan.Task, revision string) ([]Task, error) {
	unlock, lockErr := h.lockWork()
	if lockErr != nil {
		return nil, lockErr
	}
	defer unlock()
	defer h.wake()
	h.taskWrites.Lock()
	defer h.taskWrites.Unlock()
	known := map[string][]Task{}
	old, err := h.Tasks()
	if err != nil {
		return nil, err
	}
	if taskRevision(old) != revision {
		return nil, errors.New("The tasks changed while you were editing. Refresh the list before saving your changes.")
	}
	for _, t := range old {
		known[t.Title] = append(known[t.Title], t)
	}
	tasks := []Task{}
	for _, t := range list {
		id := newID()
		reference := ""
		if ids := known[t.Title]; len(ids) > 0 {
			id, known[t.Title] = ids[0].ID, ids[1:]
			if t.Head == ids[0].Head {
				reference = ids[0].Reference
			}
		}
		task := Task{ID: id, Reference: reference, Head: t.Head, Title: t.Title, Do: t.Do, Done: t.Done}
		task.Said = writtenAt(old, task)
		tasks = append(tasks, task)
	}
	if err := h.storeTasks(tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

func (h *Head) storeTasks(tasks []Task) error {
	if tasks == nil {
		tasks = []Task{}
	}
	data, err := json.Marshal(tasks)
	if err == nil {
		err = h.put(Record{Kind: planKind, Key: planKey, Data: data})
	}
	if err != nil {
		return errors.New("The task list could not be saved.")
	}
	return nil
}
