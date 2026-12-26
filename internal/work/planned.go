package work

import "strings"

// TaskList is Tasks with how far each task is, in the same order. A run counts
// for a task as long as the task still says what the run was given: a task that
// the user changed afterwards is open again.
func (h *Head) TaskList() ([]Planned, error) {
	tasks, err := h.Tasks()
	if err != nil {
		return nil, err
	}
	runs, err := h.SavedRuns()
	if err != nil {
		return nil, err
	}
	list := []Planned{}
	for _, t := range tasks {
		p := Planned{Task: t, State: TaskOpen}
		for _, r := range runs { // the newest first
			if r.Task.ID != t.ID || !same(r.Task.Title, TitleOf(t)) ||
				t.Head != "" && r.Task.Head != t.Head || t.Reference != "" && r.Task.Reference != t.Reference ||
				!same(r.Task.Do, t.Do) || !same(r.Task.Done, t.Done) {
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
		list = append(list, p)
	}
	if err := h.arranged(list); err != nil {
		return nil, err
	}
	return list, nil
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
