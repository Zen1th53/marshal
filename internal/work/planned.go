package work

import (
	"slices"
	"strings"
)

// TaskList is Tasks with how far each task is, in the same order. A run counts
// for a task as long as the task still says what the run was given: a task that
// the user changed afterwards is open again.
func (h *Head) TaskList() ([]Planned, error) {
	tasks, err := h.Tasks()
	if err != nil {
		return nil, err
	}
	unplaced := h.unplaced() // before the runs, so that one which begins meanwhile is in one of the two
	runs, err := h.SavedRuns()
	if err != nil {
		return nil, err
	}
	list := []Planned{}
	for _, t := range tasks {
		p := Planned{Task: t, State: TaskOpen}
		for _, r := range runs { // the newest first
			if !worksAt(r.Task, t) {
				continue
			}
			state := stateOf(r.State)
			if state == TaskWaits && r.Empty {
				state = TaskOpen // it brought nothing
			}
			if p.Run == "" || rank[state] > rank[p.State] {
				p.State, p.Run = state, r.ID
			}
		}
		if p.State != TaskDone && slices.ContainsFunc(unplaced, func(w Task) bool { return worksAt(w, t) }) {
			p.State = TaskRunning
		}
		list = append(list, p)
	}
	if err := h.arranged(list); err != nil {
		return nil, err
	}
	return list, nil
}

// worksAt reports whether work that was given the task w is work at t as it is now.
func worksAt(w, t Task) bool {
	return w.ID == t.ID && same(w.Title, TitleOf(t)) && (t.Head == "" || w.Head == t.Head) &&
		(t.Reference == "" || w.Reference == t.Reference) && same(w.Do, t.Do) && same(w.Done, t.Done)
}

// rank says which of several runs of one task speaks for it.
var rank = map[TaskState]int{TaskOpen: 0, TaskWaits: 1, TaskRunning: 2, TaskDone: 3}

// stateOf is what a run makes of its task. After a stop, a failure or a decline
// the task can be built again.
func stateOf(s RunState) TaskState {
	switch s {
	case Running:
		return TaskRunning
	case RunFinished:
		return TaskWaits
	case RunAccepted:
		return TaskDone
	}
	return TaskOpen
}

func same(a, b string) bool { return strings.TrimSpace(a) == strings.TrimSpace(b) }
