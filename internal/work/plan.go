package work

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/plain"
	"github.com/Zen1th53/marshal/internal/work/plan"
)

const (
	planKind = "work-plan"
	planKey  = "tasks"
)

// Plan lets an engine split an order into tasks. When the stream ends with
// Finished and was not stopped, the new tasks stand after those that were there,
// which stay as they are.
func (h *Head) Plan(ctx context.Context, o PlanOrder) <-chan Event {
	if strings.TrimSpace(o.Text) == "" && len(o.Files) == 0 {
		return refuse("There is no order to plan yet.")
	}
	return h.start(ctx, about{what: "plan", title: oneLine(o.Text, 80)}, func(ctx context.Context, j *job) Event {
		choice, err := h.settled(o.Engine)
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		answer, last := h.converse(ctx, j, Planner, h.needs.Folder, choice, Message{Text: plan.Brief(o.Text), Files: o.Files})
		if last.Kind == Failed || last.Stopped {
			return last
		}
		_, tasks := plan.Read(answer)
		if len(tasks) == 0 {
			return Event{Kind: Failed, Text: "The answer has no tasks in it, so your task list stays as it was."}
		}
		named := h.named(h.needs.Folder, "")
		for i, t := range tasks {
			tasks[i] = plan.Task{Title: plain.Text(t.Title, named), Do: plain.Text(t.Do, named), Done: plain.Text(t.Done, named)}
		}
		if err := h.addTasks(tasks); err != nil {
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

// addTasks puts tasks after those that are there. When those cannot be read,
// nothing is saved, so they are never lost to a new plan.
func (h *Head) addTasks(list []plan.Task) error {
	h.records.Lock()
	defer h.records.Unlock()
	tasks, err := h.Tasks()
	if err != nil {
		return errors.New(err.Error() + " The new tasks were not added.")
	}
	for _, t := range list {
		tasks = append(tasks, Task{ID: newID(), Title: t.Title, Do: t.Do, Done: t.Done})
	}
	return h.storeTasks(tasks)
}

// keepTasks saves a list in the place of the old one. A task whose title stayed keeps its ID.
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
	if err := h.storeTasks(tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

func (h *Head) storeTasks(tasks []Task) error {
	data, err := json.Marshal(tasks)
	if err == nil {
		err = h.needs.Store.Save(Record{Kind: planKind, Key: planKey, Data: data})
	}
	if err != nil {
		return errors.New("The task list could not be saved.")
	}
	return nil
}
