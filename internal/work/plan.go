package work

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/goal"
	"github.com/Zen1th53/marshal/internal/work/language"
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
	var open []Task
	if change {
		var err error
		if open, err = h.openTasks(); err != nil {
			return nil, err
		}
		if len(open) == 0 {
			return nil, errors.New("There is no open task to change.")
		}
	}
	return h.begin(ctx, about{what: "plan", title: oneLine(o.Text, 80), chat: chat, terms: o.Terms.in(o.Mode)}, func(ctx context.Context, j *job) Event {
		choice, err := h.chosenFor(j, Planner, o.Engine)
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		g, _ := h.Goal()
		spoken := language.Of(o.Text)
		text := plan.Brief(o.Text, spoken.Ask()) + g.notes()
		if change {
			text += goal.Change(plan.Write(toPlan(open)))
		}
		answer, last := h.converse(ctx, j, Planner, h.needs.Folder, choice, spoken, Message{Text: text, Files: o.Files})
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
		if change {
			err = h.replaceOpen(open, tasks, spoken)
		} else if err = h.addTasks(tasks, spoken); err == nil {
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
	return plan.Write(toPlan(tasks)), nil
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
func (h *Head) addTasks(list []plan.Task, spoken language.Language) error {
	h.records.Lock()
	defer h.records.Unlock()
	tasks, err := h.Tasks()
	if err != nil {
		return errors.New(err.Error() + " The new tasks were not added.")
	}
	var ids []string
	for _, t := range list {
		ids = append(ids, newID())
		tasks = append(tasks, Task{ID: ids[len(ids)-1], Title: t.Title, Do: t.Do, Done: t.Done})
	}
	h.keepLanguage(ids, spoken)
	return h.storeTasks(tasks)
}

// keepTasks saves a list in the place of the old one. A task whose title stayed keeps its ID.
func (h *Head) keepTasks(list []plan.Task) ([]Task, error) {
	defer h.wake()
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
		err = h.put(Record{Kind: planKind, Key: planKey, Data: data})
	}
	if err != nil {
		return errors.New("The task list could not be saved.")
	}
	return nil
}
