package terminal

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// For which tasks one waits, and to which files it keeps.

func (t Task) name() string { return Run{Task: t}.name() }

const placePrefix = "place:"

func (t Task) restored() bool { return strings.HasPrefix(t.ID, placePrefix) }

// arrangements are the tasks with what is arranged for them, by their IDs.
type arrangements struct {
	tasks  []Task
	orders []Task // Free orders waiting for a place are outside the plan.
	of     map[string]Arrangement
}

// readArranged is called away from the painting. The tasks count also when the rest
// could not be read.
func (w *window) readArranged() (arrangements, error) {
	n := w.needs.Work
	a := arrangements{of: map[string]Arrangement{}}
	tasks, err := n.Tasks()
	for _, t := range tasks {
		if t.restored() {
			a.orders = append(a.orders, t)
		} else {
			a.tasks = append(a.tasks, t)
		}
	}
	if err != nil || n.Arranged == nil {
		return a, err
	}
	all, err := n.Arranged()
	for _, one := range all {
		a.of[one.Task] = one
	}
	return a, err
}

// names are the names of tasks. One that is not in the list has none: its work is
// merged, so nobody waits for it any more.
func (a arrangements) names(ids []string) string {
	var names []string
	for _, id := range ids {
		if at := slices.IndexFunc(a.tasks, func(t Task) bool { return t.ID == id }); at >= 0 {
			names = append(names, a.tasks[at].name())
		}
	}
	return strings.Join(names, ", ")
}

// words say what is arranged for a task, "" for nothing.
func (a arrangements) words(task string) string {
	one := a.of[task]
	var parts []string
	if one.Claimed {
		parts = append(parts, "Marshal does it itself")
	}
	if names := a.names(one.After); names != "" {
		parts = append(parts, "after "+names)
	}
	if len(one.Files) > 0 {
		parts = append(parts, "keeps to "+strings.Join(one.Files, ", "))
	}
	if names := a.names(one.Shares); names != "" {
		parts = append(parts, "the same files as "+names)
	}
	return strings.Join(parts, between)
}

// openArrange lists the tasks to choose the one that is arranged.
func (w *window) openArrange() {
	var a arrangements
	p := w.openSheet(&sheet{title: "Arrange the tasks", wide: true, back: w.openBuild, rows: func(width int) []row {
		var rows []row
		for _, t := range a.tasks {
			rows = append(rows, item(t.name(), "", func() { w.openArrangeTask(t.ID) }))
			rows = append(rows, words(a.words(t.ID), screen.Quiet, 2, width)...)
		}
		return rows
	}})
	w.load(p, "", func() (func(), error) {
		got, err := w.readArranged()
		return func() { a = got }, err
	})
}

// openArrangeTask arranges one task. A click on another one lets it wait for that,
// or not any more; the files are written.
func (w *window) openArrangeTask(id string) {
	var a arrangements
	files := &editor.Text{}
	read, filled := false, false // what is written stays when the lists are read again
	var p *page
	load := func(change func() error) {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			if change != nil {
				if err := change(); err != nil {
					return nil, err
				}
			}
			got, err := w.readArranged()
			return func() {
				if read = err == nil; !read {
					return // a click replaces both lists, so they have to be known
				}
				if a = got; !filled {
					files.Set(strings.Join(a.of[id].Files, "\n"))
					filled = true
				}
			}, err
		})
	}
	arrange := func(after, files []string) {
		load(func() error { return w.needs.Work.Arrange(id, after, files) })
	}
	save := func() {
		if !read || p.waiting {
			return
		}
		var paths []string
		for _, line := range strings.Split(files.String(), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				paths = append(paths, line)
			}
		}
		arrange(a.of[id].After, paths)
	}
	p = w.openSheet(&sheet{title: "Arrange a task", wide: true, back: w.openArrange, field: files,
		label: "Files it keeps to, one in a line; a folder ends with /", enter: func() { files.Insert("\n") },
		rows: func(width int) []row {
			if !read {
				return nil
			}
			one := a.of[id]
			rows := []row{push("Save the files", save), gap()}
			rows = append(rows, words(a.names([]string{id}), screen.Normal, 0, width)...)
			rows = append(rows, words(a.words(id), screen.Quiet, 0, width)...)
			if len(a.tasks) > 1 {
				rows = append(rows, gap(), title("It begins when this work is merged"))
			}
			for _, t := range a.tasks {
				if t.ID == id {
					continue
				}
				waits := slices.Contains(one.After, t.ID)
				r := item(t.name(), "", func() {
					after := slices.DeleteFunc(slices.Clone(one.After), func(o string) bool { return o == t.ID })
					if !waits {
						after = append(after, t.ID)
					}
					arrange(after, one.Files)
				})
				r.Mark = waits
				rows = append(rows, r)
			}
			return rows
		}})
	load(nil)
}
