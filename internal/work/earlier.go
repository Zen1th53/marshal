package work

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/auto"
	"github.com/Zen1th53/marshal/internal/work/bring"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/older"
	"github.com/Zen1th53/marshal/internal/work/order"
)

// Earlier is what an older Marshal left in this project.
type Earlier struct {
	Mode string       // the mode it saved
	Held bool         // it still has this folder open
	Auto []EarlierRun // its Auto runs that did not end
	// Finished is what it says was finished there and waited for a merge. It may be nil:
	// what is not merged is found by git, and this only says more of it.
	Finished []EarlierFinished
	// Tasks are those that were planned there and that nobody has built, in their
	// order. It may be nil.
	Tasks []EarlierTask
}

// EarlierRun is one Auto run that did not end. A branch may be named that is not there.
type EarlierRun struct {
	ID       string
	Branches []string
}

// EarlierFinished is finished work. Its branch may be gone or be merged since.
type EarlierFinished struct{ Title, Branch string }

// EarlierTask is one task of an older Marshal.
type EarlierTask struct {
	ID              string   // the same at every start and in no other task of this project
	Title, Do, Done string   // as in Task
	After           []string // the IDs of those it waits for; one that is not in the list any more counts for nothing
	Files           []string // it keeps to these; a folder ends in "/"
}

// EarlierWork is work of an older Marshal that is not in the user's branch.
type EarlierWork struct {
	Branch string // as in Branches, for BranchChanges and Bring
	Title  string
	Done   bool // the older Marshal says that it is finished
	Auto   bool // it is of an Auto run that did not end, and Notes tell of it
}

// EarlierAnswer is what a user should hear of it, each thing once.
type EarlierAnswer struct {
	Notes []string
	Marks []EarlierMark // one for each of Notes, in their order
	// Work is what a click should lead to, the finished first. WorkText says in one or two
	// sentences what of it is of no Auto run in Notes; it may be empty.
	Work     []EarlierWork
	WorkText string
}

// EarlierMark says how long a note is true, so that a window can take it back.
type EarlierMark struct {
	WhileOpen bool   // only as long as the older Marshal has the folder open
	Run       string // only as long as this EarlierRun has not ended, by its ID; else empty
	Tasks     bool   // about the tasks that were taken over: only as long as EarlierTasks says something
	Again     bool   // the next start tries it again and says how it went, so do not keep it
}

const (
	earlierKind = "work-earlier"
	earlierKey  = "told"
)

// told is what the user was told already of an older Marshal's work.
type told struct {
	Auto     bool     // that the project is no longer in Auto
	Runs     []string // the runs that did not end
	Branches []string // the branches of such runs
	Work     []string // the branches with work that is not in the user's branch
	Tasks    []string // the tasks that were taken over
}

// TakeEarlier settles what an older Marshal left in this project, at the start. What was
// told is kept and left out at the next start. While the older Marshal has the folder
// open, all of its work is left alone and told of at every start, and nothing is taken
// over or offered: that comes at the first start after it has ended. Nothing of the older
// Marshal is changed. It runs git and may take a moment.
func (h *Head) TakeEarlier(ctx context.Context, e Earlier) EarlierAnswer {
	h.OlderOpen(e.Held)
	work, branches := h.earlierWork(ctx, e.Auto, e.Finished)

	added := false
	defer func() {
		if added {
			h.wake() // after the records are free again
		}
	}()
	unlock, lockErr := h.lockWork()
	if lockErr != nil {
		return EarlierAnswer{Notes: []string{lockErr.Error()}, Marks: []EarlierMark{{Again: true}}}
	}
	defer unlock()
	h.taskWrites.Lock()
	defer h.taskWrites.Unlock()
	var before told
	r, found, err := h.needs.Store.Load(earlierKind, earlierKey)
	readable := err == nil
	if found && readable {
		readable = readRecord(r, &before) == nil
	}
	now, mode := before, e.Mode
	now.Auto = e.Mode == "auto"
	if before.Auto && now.Auto {
		mode = ""
	}
	var runs []bool
	var ids []string
	for i, run := range e.Auto {
		known := slices.Contains(before.Runs, run.ID) ||
			slices.ContainsFunc(run.Branches, func(b string) bool { return slices.Contains(before.Branches, b) })
		if known && !e.Held {
			continue
		}
		runs, ids = append(runs, len(branches[i]) > 0), append(ids, run.ID)
		if !e.Held {
			now.Runs = append(now.Runs, run.ID)
			now.Branches = append(now.Branches, run.Branches...)
		}
	}
	var a EarlierAnswer
	say := func(note string, m EarlierMark) { a.Notes, a.Marks = append(a.Notes, note), append(a.Marks, m) }
	if !readable {
		say("The saved list of earlier work could not be read. It was left unchanged.", EarlierMark{Again: true})
	}
	notes := auto.Settle(mode, e.Held, runs)
	for i, note := range notes {
		var m EarlierMark
		if run := i - (len(notes) - len(ids)); run >= 0 { // those of the runs are the last ones
			m = EarlierMark{WhileOpen: e.Held, Run: ids[run]}
		}
		say(note, m)
	}

	var done, other []string
	for _, one := range work {
		if !e.Held && slices.Contains(before.Work, one.Branch) {
			continue
		}
		a.Work = append(a.Work, one)
		now.Work = append(now.Work, one.Branch)
		if !one.Auto {
			if title := "“" + oneLine(one.Title, 80) + "”"; one.Done {
				done = append(done, title)
			} else {
				other = append(other, title)
			}
		}
	}
	if len(done) > 0 {
		a.WorkText = "Finished work of the older Marshal waits to be merged into your branch: " + someOf(done) + "."
		if len(other) > 0 {
			a.WorkText += " Other work of it is not merged either: " + someOf(other) + "."
		}
	} else if len(other) > 0 {
		a.WorkText = "Work of the older Marshal is not merged into your branch yet: " + someOf(other) + "."
	}
	if e.Held {
		if a.WorkText != "" {
			say(a.WorkText+" It is left alone here as long as the older Marshal has this folder open.", EarlierMark{WhileOpen: true})
		}
		a.Work, a.WorkText, now.Work = nil, "", before.Work
	} else if readable {
		taken, err := h.takeEarlierTasks(e.Tasks, before.Tasks)
		if err != nil {
			say("The tasks that were planned in the older Marshal could not be taken over. The next start tries it again.", EarlierMark{Again: true})
		}
		if len(taken) > 0 {
			say(tasksTaken(len(taken)), EarlierMark{Tasks: true})
		}
		now.Tasks, added = append(now.Tasks, taken...), len(taken) > 0
	}
	if readable {
		data, err := json.Marshal(now)
		if was, _ := json.Marshal(before); err == nil && string(was) != string(data) {
			_ = h.needs.Store.Save(Record{Kind: earlierKind, Key: earlierKey, Data: data}) // else it is told once more
		}
	}
	return a
}

// EarlierTasks says in one sentence how many tasks of the older Marshal are in the list and
// not built yet, as the note with EarlierMark.Tasks did when they were taken over. It is
// empty when none is left: each was built, or the user has dropped it. Ask again at every
// start and after Changed.
func (h *Head) EarlierTasks() (string, error) {
	var before told
	if _, err := h.loadJSON(earlierKind, earlierKey, &before); err != nil {
		return "", errors.New("What an older Marshal left could not be read.")
	}
	if len(before.Tasks) == 0 {
		return "", nil
	}
	list, err := h.TaskList()
	if err != nil {
		return "", err
	}
	left := 0
	for _, old := range before.Tasks {
		id := idOfEarlier(old)
		if slices.ContainsFunc(list, func(p Planned) bool { return p.Task.ID == id && (p.State == TaskOpen || p.State == TaskRunning) }) {
			left++
		}
	}
	if left == 0 {
		return "", nil
	}
	return tasksTaken(left), nil
}

func tasksTaken(n int) string {
	if n == 1 {
		return "One task that was planned in the older Marshal and not built is in your task list now."
	}
	return fmt.Sprintf("%d tasks that were planned in the older Marshal and not built are in your task list now.", n)
}

// OlderOpen says whether an older Marshal has this folder open now. As long as it has,
// Branches leaves out the branches that it made, because their work may be half done, and
// Bring refuses them. TakeEarlier says it by Earlier.Held; say it here when one is opened
// later, and when it has ended before anybody asks for Branches again.
func (h *Head) OlderOpen(open bool) { h.olderOpen.Store(open) }

// leftToOlder reports whether a branch is of an older Marshal that is open now.
func (h *Head) leftToOlder(branch string) bool { return h.olderOpen.Load() && older.Run(branch) != "" }

// someOf names the first three.
func someOf(names []string) string {
	text := strings.Join(names[:min(3, len(names))], ", ")
	if more := len(names) - 3; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}

// earlierWork finds the work of an older Marshal that is not in the user's branch, the
// finished and then the newest first, and for each of these runs the branches that have
// all of its work. A branch whose work is in another one of them is left out, but not
// one that is finished. Where git tells nothing, a run keeps the branches that it came
// with.
func (h *Head) earlierWork(ctx context.Context, runs []EarlierRun, finished []EarlierFinished) (work []EarlierWork, branches [][]string) {
	for _, run := range runs {
		branches = append(branches, run.Branches)
	}
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return nil, branches
	}
	named := func(name string) bool {
		return slices.ContainsFunc(runs, func(r EarlierRun) bool { return slices.Contains(r.Branches, name) }) ||
			slices.ContainsFunc(finished, func(f EarlierFinished) bool { return f.Branch == name })
	}
	list, err := bring.List(ctx, git.Run, place.Top, place.Branch, func(name string) bool { return older.Run(name) == "" && !named(name) })
	if err != nil {
		return nil, branches
	}
	var names []string
	for _, b := range list {
		names = append(names, b.Name)
	}
	holders := older.Look(ctx, git.Run, place.Top, names)
	ofAuto := map[string]bool{}
	for i, run := range runs {
		var own []string
		for _, name := range names {
			if slices.Contains(run.Branches, name) {
				own = append(own, name)
			}
		}
		branches[i] = holders.Whole(own)
		for _, name := range branches[i] {
			ofAuto[name] = true
		}
	}
	whole := holders.Whole(names)
	if len(whole) == 0 {
		return nil, branches
	}
	here, err := h.SavedRuns()
	if err != nil {
		return nil, branches
	}
	for _, b := range list {
		taken := slices.ContainsFunc(here, func(r Run) bool { return r.Branch == b.Name })
		at := slices.IndexFunc(finished, func(f EarlierFinished) bool { return f.Branch == b.Name })
		if (at >= 0 || slices.Contains(whole, b.Name)) && !taken {
			one := EarlierWork{Branch: b.Name, Title: cmp.Or(b.Title, b.Name), Auto: ofAuto[b.Name]}
			if at >= 0 {
				one.Title, one.Done = cmp.Or(finished[at].Title, one.Title), true
			}
			work = append(work, one)
		}
	}
	slices.SortStableFunc(work, func(a, b EarlierWork) int { // the finished first
		switch {
		case a.Done && !b.Done:
			return -1
		case b.Done && !a.Done:
			return 1
		}
		return 0
	})
	return work, branches
}

// takeEarlierTasks puts the tasks that were not taken before at the end of the list, and
// gives back their old IDs. Its caller holds the records.
func (h *Head) takeEarlierTasks(olds []EarlierTask, before []string) (taken []string, err error) {
	olds = slices.DeleteFunc(slices.Clone(olds), func(t EarlierTask) bool {
		return slices.Contains(before, t.ID) || strings.TrimSpace(t.Title+t.Do) == ""
	})
	if len(olds) == 0 {
		return nil, nil
	}
	tasks, err := h.Tasks()
	if err != nil {
		return nil, err
	}
	all, err := h.besides()
	if err != nil {
		return nil, err
	}
	there := func(id string) bool { return slices.ContainsFunc(tasks, func(t Task) bool { return t.ID == id }) }
	for _, old := range olds {
		taken = append(taken, old.ID)
		t := Task{ID: idOfEarlier(old.ID), Title: oneLine(old.Title, 200), Do: strings.TrimSpace(old.Do), Done: strings.TrimSpace(old.Done)}
		if t.Title == "" {
			t.Title = oneLine(t.Do, 72)
		}
		if !there(t.ID) { // else a start before this one was cut off between the two records
			tasks = append(tasks, t)
		}
	}
	for _, old := range olds {
		id, one := idOfEarlier(old.ID), beside{Files: order.Files(old.Files)}
		for _, other := range old.After {
			if other = idOfEarlier(other); there(other) && !order.Circle(id, []string{other}, func(id string) []string { return all[id].After }) {
				one.After = append(one.After, other)
			}
		}
		if len(one.After)+len(one.Files) > 0 {
			all[id] = one
		}
	}
	// What stands beside a task that is not there counts for nothing, so it goes first.
	if err := h.saveJSON(planKind, besideKey, all); err != nil {
		return nil, err
	}
	if err := h.storeTasks(tasks); err != nil {
		return nil, err
	}
	return taken, nil
}

// idOfEarlier is the ID that an older Marshal's task has here.
func idOfEarlier(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:4])
}
