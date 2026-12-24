package work

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/plan"
)

const (
	planKind = "work-plan"
	planKey  = "tasks"
)

// Plan lets an engine split an order into tasks. When the stream ends with
// Finished and was not stopped, the new list has taken the place of the old one.
func (h *Head) Plan(ctx context.Context, o PlanOrder) <-chan Event {
	if strings.TrimSpace(o.Text) == "" && len(o.Files) == 0 {
		return refuse("There is no order to plan yet.")
	}
	return h.start(ctx, false, func(ctx context.Context, j *job) Event {
		answer, last := h.converse(ctx, j, h.needs.Folder, o.Engine, Message{Text: plan.Brief(o.Text), Files: o.Files})
		if last.Kind == Failed || last.Stopped {
			return last
		}
		_, tasks := plan.Read(answer)
		if len(tasks) == 0 {
			return Event{Kind: Failed, Text: "The answer has no tasks in it, so your task list stays as it was."}
		}
		if _, err := h.keepTasks(tasks); err != nil {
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
	if found && json.Unmarshal(r.Data, &tasks) != nil {
		return nil, errors.New("The saved task list is damaged.")
	}
	return tasks, nil
}

// TasksText is the task list as plain text, for the user to edit.
func (h *Head) TasksText() (string, error) {
	tasks, err := h.Tasks()
	if err != nil {
		return "", err
	}
	var list []plan.Task
	for _, t := range tasks {
		list = append(list, plan.Task{Title: t.Title, Do: t.Do, Done: t.Done})
	}
	return plan.Write(list), nil
}

// SaveTasksText takes the edited text and returns the list it gives. Any text is
// good: what stands in no task becomes one, and an empty text empties the list.
func (h *Head) SaveTasksText(text string) ([]Task, error) {
	before, tasks := plan.Read(text)
	if before != "" {
		title, do, _ := strings.Cut(before, "\n")
		tasks = append([]plan.Task{{Title: strings.TrimSpace(title), Do: strings.TrimSpace(do)}}, tasks...)
	}
	return h.keepTasks(tasks)
}

// keepTasks saves a list. A task whose title stayed keeps its ID.
func (h *Head) keepTasks(list []plan.Task) ([]Task, error) {
	h.records.Lock()
	defer h.records.Unlock()
	known := map[string][]string{}
	old, _ := h.Tasks() // a damaged list is replaced
	for _, t := range old {
		known[t.Title] = append(known[t.Title], t.ID)
	}
	tasks := []Task{}
	for _, t := range list {
		id := newID()
		if ids := known[t.Title]; len(ids) > 0 {
			id, known[t.Title] = ids[0], ids[1:]
		}
		tasks = append(tasks, Task{ID: id, Title: t.Title, Do: t.Do, Done: t.Done})
	}
	data, err := json.Marshal(tasks)
	if err == nil {
		err = h.needs.Store.Save(Record{Kind: planKind, Key: planKey, Data: data})
	}
	if err != nil {
		return nil, errors.New("The task list could not be saved.")
	}
	return tasks, nil
}
