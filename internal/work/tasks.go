package work

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/order"
	"github.com/Zen1th53/marshal/internal/work/plan"
)

const besideKey = "beside"

// beside is what is kept of a task beside its text, by its ID.
type beside struct {
	After, Files []string
	Claimed      bool              // the Marshal in the chat does it itself
	Language     language.Language // of the order it was planned from; the task may be in another one
}

var errNoTask = errors.New("This task is not in the list any more.")

func (h *Head) besides() (map[string]beside, error) {
	all := map[string]beside{}
	if _, err := h.loadJSON(planKind, besideKey, &all); err != nil || all == nil {
		return map[string]beside{}, errors.New("What the tasks wait for could not be read.")
	}
	return all, nil
}

// AddTask puts one task at the end of the list. Its ID is made here.
func (h *Head) AddTask(t Task) (Task, error) {
	t.Title, t.Do, t.Done = oneLine(t.Title, 200), strings.TrimSpace(t.Do), strings.TrimSpace(t.Done)
	if t.Title == "" {
		t.Title = oneLine(t.Do, 72)
	}
	if t.Title == "" {
		return t, errors.New("This task has no text yet.")
	}
	t.ID, t.Said = newID(), now()
	return t, h.changeTasks(func(tasks []Task) ([]Task, error) { return append(tasks, t), nil })
}

// ChangeTask replaces the text of the task with the same ID.
func (h *Head) ChangeTask(t Task) error {
	t.Title, t.Do, t.Done = oneLine(t.Title, 200), strings.TrimSpace(t.Do), strings.TrimSpace(t.Done)
	if t.Title == "" {
		return errors.New("A task needs a title.")
	}
	return h.changeTasks(func(tasks []Task) ([]Task, error) {
		at := slices.IndexFunc(tasks, func(old Task) bool { return old.ID == t.ID })
		if at < 0 {
			return nil, errNoTask
		}
		t.Said = writtenAt([]Task{tasks[at]}, t)
		tasks[at] = t
		return tasks, nil
	})
}

// writtenAt is when the words of a changed task were written: now, unless some of them
// stand in one of the old tasks. Then it is as old as that one.
func writtenAt(old []Task, t Task) time.Time {
	at := now()
	for _, o := range old {
		same := t.Title == o.Title || t.Do != "" && t.Do == o.Do || t.Done != "" && t.Done == o.Done
		if same && o.Said.Before(at) {
			at = o.Said
		}
	}
	return at
}

// DropTask takes one task out of the list. Work that was built for it stays, and
// tasks that waited for it do not wait any more.
func (h *Head) DropTask(id string) error {
	return h.changeTasks(func(tasks []Task) ([]Task, error) {
		at := slices.IndexFunc(tasks, func(t Task) bool { return t.ID == id })
		if at < 0 {
			return nil, errNoTask
		}
		return slices.Delete(tasks, at, at+1), nil
	})
}

func (h *Head) changeTasks(how func([]Task) ([]Task, error)) error {
	unlock, lockErr := h.lockWork()
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	defer h.wake()
	h.taskWrites.Lock()
	defer h.taskWrites.Unlock()
	tasks, err := h.Tasks()
	if err != nil {
		return err
	}
	if tasks, err = how(tasks); err != nil {
		return err
	}
	return h.storeTasks(tasks)
}

// Arrange says for which other tasks one waits, by their IDs, and to which files
// it keeps. A path that ends in "/" is a folder. Both lists replace the old ones;
// an empty one takes the limit away. A worker of a task that waits starts by
// itself when the work before it is merged.
func (h *Head) Arrange(task string, after, files []string) error {
	unlock, lockErr := h.lockWork()
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	defer h.wake()
	h.taskWrites.Lock()
	defer h.taskWrites.Unlock()
	tasks, err := h.Tasks()
	if err != nil {
		return err
	}
	all, err := h.besides()
	if err != nil {
		return err
	}
	there := func(id string) bool { return slices.ContainsFunc(tasks, func(t Task) bool { return t.ID == id }) }
	if !there(task) || slices.ContainsFunc(after, func(id string) bool { return !there(id) }) {
		return errNoTask
	}
	if order.Circle(task, after, func(id string) []string { return all[id].After }) {
		return errors.New("These tasks would wait for each other for ever, so nothing was changed.")
	}
	for id := range all {
		if !there(id) {
			delete(all, id)
		}
	}
	all[task] = beside{After: slices.Compact(slices.Sorted(slices.Values(after))), Files: order.Files(files), Claimed: all[task].Claimed, Language: all[task].Language}
	if h.saveJSON(planKind, besideKey, all) != nil {
		return errors.New("This could not be saved.")
	}
	return nil
}

// keepLanguage keeps the language of the order beside its tasks. Its caller holds
// the records. Without it the worker goes by the words of its task.
func (h *Head) keepLanguage(tasks []string, spoken language.Language) {
	all, err := h.besides()
	if err != nil || len(tasks) == 0 {
		return
	}
	for _, id := range tasks {
		one := all[id]
		one.Language = spoken
		all[id] = one
	}
	_ = h.saveJSON(planKind, besideKey, all)
}

// languageOf is the language of the order behind a task. The words of a task that
// was not planned are the user's own.
func (h *Head) languageOf(t Task) language.Language {
	if all, _ := h.besides(); all[t.ID].Language != (language.Language{}) {
		return all[t.ID].Language
	}
	return language.Of(cmp.Or(t.Do, t.Title))
}

// arranged refuses to guess which tasks are independent when a record is unreadable.
func (h *Head) arranged(list []Planned) error {
	all, err := h.besides()
	if err != nil {
		return err
	}
	if len(all) == 0 {
		return nil
	}
	for i := range list {
		one := all[list[i].Task.ID]
		list[i].Files, list[i].Claimed = one.Files, one.Claimed
		for _, id := range one.After {
			if slices.ContainsFunc(list, func(p Planned) bool { return p.Task.ID == id }) {
				list[i].After = append(list[i].After, id)
			}
		}
		if len(one.Files) == 0 {
			continue
		}
		for _, other := range list {
			if other.Task.ID != list[i].Task.ID && other.State != TaskDone && list[i].State != TaskDone && order.Share(one.Files, all[other.Task.ID].Files) {
				list[i].Shares = append(list[i].Shares, other.Task.ID)
			}
		}
	}
	return nil
}

// besideText is what a worker is told beside its task.
func (h *Head) besideText(files []string) string {
	text := ""
	if len(files) > 0 {
		text += "\nChange only these files, and say at the end when that was not enough: " + strings.Join(files, ", ")
	}
	if command := h.testCommand(); command != "" {
		text += "\nThe project's tests are run with: " + command
	}
	g, _ := h.Goal()
	return text + h.toldNotes(g)
}

func (h *Head) testCommand() string { return strings.TrimSpace(h.rules().TestCommand) }

// claim notes that the Marshal in the chat does a task itself in the user's folder, or
// that it does not any more.
func (h *Head) claim(task string, claimed bool) error {
	unlock, lockErr := h.lockWork()
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	defer h.wake()
	h.taskWrites.Lock()
	defer h.taskWrites.Unlock()
	all, err := h.besides()
	if err != nil {
		return err
	}
	if one := all[task]; one.Claimed != claimed {
		one.Claimed = claimed
		all[task] = one
		if h.saveJSON(planKind, besideKey, all) != nil {
			return errors.New("This could not be saved.")
		}
	}
	return nil
}

// openTasks are the tasks that nobody works on and that brought nothing yet.
func (h *Head) openTasks() ([]Task, error) {
	list, err := h.TaskList()
	var open []Task
	for _, p := range list {
		if p.State == TaskOpen && !p.Claimed {
			open = append(open, p.Task)
		}
	}
	return open, err
}

func toPlan(tasks []Task) []plan.Task {
	var list []plan.Task
	for _, t := range tasks {
		list = append(list, plan.Task{Head: t.Head, Title: t.Title, Do: t.Do, Done: t.Done})
	}
	return list
}
