package work

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	Branch string // for LookAtEarlier
	Title  string
	Done   bool // the older Marshal says that it is finished
	Auto   bool // it is of an Auto run that did not end, and Notes tell of it
}

// EarlierAnswer is what a user should hear of it, each thing once.
type EarlierAnswer struct {
	Mode  string // always "manual"
	Notes []string
	// Work gets one button each, "Look at it", which calls LookAtEarlier. WorkText is
	// one sentence about all of it that Notes do not tell; it may be empty.
	Work     []EarlierWork
	WorkText string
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

// FromEarlier is TakeEarlier for a caller that does not know whether the older Marshal
// is still open and that has no buttons. What it says is true in both cases.
func (h *Head) FromEarlier(savedMode string, unfinishedAuto []string) (mode string, notes []string) {
	e := Earlier{Mode: savedMode}
	for _, branch := range unfinishedAuto {
		id := older.Run(branch)
		if id == "" {
			id = branch
		}
		at := slices.IndexFunc(e.Auto, func(r EarlierRun) bool { return r.ID == id })
		if at < 0 {
			at = len(e.Auto)
			e.Auto = append(e.Auto, EarlierRun{ID: id})
		}
		e.Auto[at].Branches = append(e.Auto[at].Branches, branch)
	}
	a := h.TakeEarlier(context.Background(), e)
	if a.WorkText != "" {
		a.Notes = append(a.Notes, a.WorkText+" You find it under Tasks on the page and under Functions in the terminal.")
	}
	return a.Mode, a.Notes
}

// TakeEarlier settles what an older Marshal left in this project, at the start. What was
// told is kept and left out at the next start. While the older Marshal has the folder
// open, all of its work is left alone and told of at every start, and nothing is taken
// over or offered: that comes at the first start after it has ended. Nothing of the older
// Marshal is changed. It runs git and may take a moment.
func (h *Head) TakeEarlier(ctx context.Context, e Earlier) EarlierAnswer {
	work, branches := h.earlierWork(ctx, e.Auto, e.Finished)

	added := false
	defer func() {
		if added {
			h.wake() // after the records are free again
		}
	}()
	h.records.Lock()
	defer h.records.Unlock()
	var before told
	readable := h.needs.Store.Load != nil
	if readable {
		r, found, err := h.needs.Store.Load(earlierKind, earlierKey)
		readable = err == nil
		if found && err == nil {
			_ = json.Unmarshal(r.Data, &before) // a damaged note is told and written again
		}
	}
	now, mode := before, e.Mode
	now.Auto = e.Mode == "auto"
	if before.Auto && now.Auto {
		mode = ""
	}
	var runs [][]string
	for i, run := range e.Auto {
		known := slices.Contains(before.Runs, run.ID) ||
			slices.ContainsFunc(run.Branches, func(b string) bool { return slices.Contains(before.Branches, b) })
		if known && !e.Held {
			continue
		}
		runs = append(runs, branches[i])
		if !e.Held {
			now.Runs = append(now.Runs, run.ID)
			now.Branches = append(now.Branches, run.Branches...)
		}
	}
	var a EarlierAnswer
	a.Mode, a.Notes = auto.Settle(mode, e.Held, runs)

	var titles []string
	allDone := true
	for _, one := range work {
		if !e.Held && slices.Contains(before.Work, one.Branch) {
			continue
		}
		a.Work = append(a.Work, one)
		now.Work = append(now.Work, one.Branch)
		if !one.Auto {
			titles = append(titles, "“"+oneLine(one.Title, 80)+"”")
			allDone = allDone && one.Done
		}
	}
	if len(titles) > 0 {
		a.WorkText = "Work of the older Marshal is not merged into your branch yet: " + someOf(titles) + "."
		if allDone {
			a.WorkText = "Finished work of the older Marshal waits to be merged into your branch: " + someOf(titles) + "."
		}
	}
	if e.Held {
		if a.WorkText != "" {
			a.Notes = append(a.Notes, a.WorkText+" It is left alone here as long as the older Marshal has this folder open.")
		}
		a.Work, a.WorkText, now.Work = nil, "", before.Work
	} else if readable && h.needs.Store.Save != nil {
		taken, err := h.takeEarlierTasks(e.Tasks, before.Tasks)
		if err != nil {
			a.Notes = append(a.Notes, "The tasks that were planned in the older Marshal could not be taken over. The next start tries it again.")
		}
		if len(taken) == 1 {
			a.Notes = append(a.Notes, "One task that was planned in the older Marshal and not built is in your task list now.")
		} else if len(taken) > 1 {
			a.Notes = append(a.Notes, fmt.Sprintf("%d tasks that were planned in the older Marshal and not built are in your task list now.", len(taken)))
		}
		now.Tasks, added = append(now.Tasks, taken...), len(taken) > 0
	}
	if readable && h.needs.Store.Save != nil {
		data, err := json.Marshal(now)
		if was, _ := json.Marshal(before); err == nil && string(was) != string(data) {
			_ = h.needs.Store.Save(Record{Kind: earlierKind, Key: earlierKey, Data: data}) // else it is told once more
		}
	}
	return a
}

// someOf names the first three.
func someOf(names []string) string {
	text := strings.Join(names[:min(3, len(names))], ", ")
	if more := len(names) - 3; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}

// earlierWork finds the work of an older Marshal that is not in the user's branch, the
// newest first, and for each of these runs the branches that have all of its work. A
// branch whose work is in another one of them is left out. Where git tells nothing, a run
// keeps the branches that it came with.
func (h *Head) earlierWork(ctx context.Context, runs []EarlierRun, finished []EarlierFinished) (work []EarlierWork, branches [][]string) {
	for _, run := range runs {
		branches = append(branches, run.Branches)
	}
	if h.needs.Folder == "" {
		return nil, branches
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
	here, err := h.Runs()
	if err != nil {
		return nil, branches
	}
	for _, b := range list {
		taken := slices.ContainsFunc(here, func(r Run) bool { return r.Branch == b.Name })
		if slices.Contains(whole, b.Name) && !taken {
			one := EarlierWork{Branch: b.Name, Title: cmp.Or(b.Title, b.Name), Auto: ofAuto[b.Name]}
			if at := slices.IndexFunc(finished, func(f EarlierFinished) bool { return f.Branch == b.Name }); at >= 0 {
				one.Title, one.Done = cmp.Or(finished[at].Title, one.Title), true
			}
			work = append(work, one)
		}
	}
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

// LookAtEarlier is the click on one piece of EarlierWork: it puts the branch into the
// list of runs as finished work, as Bring does, and gives back its run, to be opened. A
// second click, also in another window, gives the same run.
func (h *Head) LookAtEarlier(ctx context.Context, branch string) (Run, error) {
	h.looking.Lock()
	defer h.looking.Unlock()
	runs, err := h.Runs()
	if err != nil {
		return Run{}, err
	}
	if at := slices.IndexFunc(runs, func(r Run) bool { return r.Branch == branch }); at >= 0 {
		return runs[at], nil
	}
	return h.Bring(ctx, branch)
}
