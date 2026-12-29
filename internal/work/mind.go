package work

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/pace"
	"github.com/Zen1th53/marshal/internal/work/steps"
)

// UsualRules are the rules that count when Needs.Rules is nil: as many workers at
// once as the computer carries, an hour for each, and a word after 15 minutes of
// silence. A 0 in Rules means no limit; it never means "the usual one".
func UsualRules() Rules {
	return Rules{AtOnce: pace.Usual(runtime.NumCPU()), Minutes: 60, Silent: 15}
}

func (h *Head) rules() Rules {
	if h.needs.Rules == nil {
		return UsualRules()
	}
	return h.needs.Rules()
}

// again is how often a waiting run looks by itself, because limits and merges can
// also change where this Marshal is not told.
const again = 10 * time.Second

// waitTurn waits until the worker may start, and takes a place for it. It is false when
// the job was stopped before; never says why it will not start at all.
func (h *Head) waitTurn(ctx context.Context, j *job, o BuildOrder, engine string, k *kept) (turn bool, never string) {
	said := ""
	for {
		h.mu.Lock()
		moved := h.moved
		h.mu.Unlock()
		why, look := "", again
		if j.isPaused() {
			why = pausedWords
		} else if left := time.Until(o.NotBefore); left > 0 {
			why, look = "Waits until "+o.NotBefore.Local().Format("Monday 15:04")+".", min(left, again)
		} else {
			if why, never = h.beforeRun(o.AfterRun); never != "" {
				return false, never
			}
			why = cmp.Or(why, h.before(o.Task.ID))
		}
		if ctx.Err() != nil {
			return false, ""
		}
		if why == "" {
			var err error
			why, err = h.reserve(k, engine, h.rules())
			if err != nil {
				return false, err.Error()
			}
		}
		j.mu.Lock()
		fresh := j.waits != why
		j.waits = why
		if why == "" {
			j.admitted = k.Started
		}
		j.mu.Unlock()
		if fresh {
			h.changed()
		}
		if why == "" {
			return true, ""
		}
		if why != said {
			said = why
			j.tell(Event{Kind: Progress, Text: why})
		}
		select {
		case <-moved:
		case <-time.After(look):
		case <-ctx.Done():
			return false, ""
		}
	}
}

// reserve takes capacity and the subtree together. Never hold an engine
// slot while waiting for a different writer to finish.
func (h *Head) reserve(k *kept, engine string, rules Rules) (string, error) {
	owner := ""
	if k.Scope.Folder != "" {
		unlock, err := h.projectLock()
		if err != nil {
			return "", err
		}
		defer unlock()
		owner, err = h.reservation(*k)
		if err != nil {
			return "", err
		}
		if owner == "" {
			return "Waits until the work on this branch is accepted or declined.", nil
		}
	}
	h.mu.Lock()
	why := pace.Full(slices.Collect(maps.Values(h.taken)), engine, rules.AtOnce, rules.PerEngine)
	if why == "" {
		h.taken[k.ID] = engine
	}
	h.mu.Unlock()
	if why != "" {
		return why, nil
	}
	k.Started = time.Now()
	k.Owner = owner
	if err := h.save(*k); err != nil {
		k.Owner = ""
		h.leave(k.ID)
		return "", err
	}
	return "", nil
}

// beforeRun says what a worker waits for that comes after the work of a run, or why that
// will not come. Both are empty when the work is merged.
func (h *Head) beforeRun(run string) (why, never string) {
	if run == "" {
		return "", ""
	}
	runs, err := h.SavedRuns()
	if err != nil {
		return "Waits until the list of runs can be read.", ""
	}
	at := func(id string) int { return slices.IndexFunc(runs, func(r Run) bool { return r.ID == id }) }
	i := at(run)
	if i >= 0 && runs[i].State != RunAccepted && runs[i].Newer != "" {
		i = at(runs[i].Newer)
	}
	switch {
	case i < 0:
		return "", "It did not start, because the work before it is not there any more."
	case runs[i].State == RunAccepted:
		return "", ""
	case runs[i].State == RunDeclined:
		return "", "It did not start, because the work on “" + runs[i].Task.Title + "” was declined."
	case runs[i].State == RunFinished && runs[i].Empty && !runs[i].Reviewing:
		return "", "It did not start, because the work on “" + runs[i].Task.Title + "” changed nothing, so there is nothing to merge."
	}
	why = "Waits until the work on “" + runs[i].Task.Title + "” is accepted."
	if runs[i].State != Running && !runs[i].Reviewing { // then it waits for the user
		why = strings.TrimSpace(why + " " + runs[i].Follow)
	}
	return why, ""
}

func (h *Head) leave(run string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.taken, run)
}

// before says which tasks have to be merged before this one starts, or nothing.
func (h *Head) before(task string) string {
	if task == "" {
		return ""
	}
	list, err := h.TaskList()
	if err != nil {
		return "Waits until the task list and its dependencies can be read."
	}
	at := slices.IndexFunc(list, func(p Planned) bool { return p.Task.ID == task })
	if at < 0 {
		return ""
	}
	var names []string
	for _, p := range list {
		if p.State != TaskDone && slices.Contains(list[at].After, p.Task.ID) {
			names = append(names, "“"+p.Task.Title+"”")
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "Waits until the work on " + strings.Join(names, " and ") + " is accepted."
}

// beat is how often a worker is looked after, and minute what the rules count in.
var beat, minute = time.Second, time.Minute

// standsStill is after how long without a sign a worker counts as standing still, as in a conversation.
var standsStill = 20 * time.Second

// mind looks after a worker until ended is called: it ends one that works longer
// than the user lets it, tells when one is silent, and keeps its steps. Time in
// which the worker waits for the user does not count.
func (h *Head) mind(j *job) (ended func()) {
	stop, gone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		ticker := time.NewTicker(beat)
		defer ticker.Stop()
		worked, last, kept, events := time.Duration(0), time.Now(), time.Now(), 0
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
			rules, now := h.rules(), time.Now()
			passed := min(now.Sub(last), 10*beat) // a computer that slept has not worked
			last = now
			j.mu.Lock()
			waits := len(j.asked) > 0 || j.idle || j.paused
			if waits {
				j.heard, j.still = now, time.Time{}
			} else {
				worked += passed
			}
			quiet, minutes := !j.silent && rules.Silent > 0 && now.Sub(j.heard) > time.Duration(rules.Silent)*minute, int(now.Sub(j.heard)/minute)
			j.silent = j.silent || quiet
			stands := !waits && j.session != nil && j.still.IsZero() && len(j.under) == 0 && now.Sub(j.heard) >= standsStill
			if stands {
				j.still = j.heard
			}
			over := j.over == "" && rules.Minutes > 0 && worked > time.Duration(rules.Minutes)*minute
			if over {
				j.cutAt = rules.Minutes
				j.over = fmt.Sprintf("The worker was ended after %d minutes, the longest time you let one work. Its work is kept, and another one can go on with it.", rules.Minutes)
			}
			grown := len(j.events)
			j.mu.Unlock()
			if stands || quiet {
				h.changed()
			}
			if quiet {
				j.step("silent", fmt.Sprintf("Nothing was heard from the worker for %d minutes. You can wait, ask it, or stop it", minutes), ActivityStarted)
			}
			if over {
				j.cancel()
			}
			if grown != events && now.Sub(kept) > time.Minute {
				events, kept = grown, now
				h.keepSteps(j)
			}
		}
	}()
	return func() { close(stop); <-gone }
}

const stepsKind = "work-steps"

// keepSteps saves what a worker did so far. Without it only the report is left
// after a restart, so an error stops nothing.
func (h *Head) keepSteps(j *job) {
	j.mu.Lock()
	events := slices.Clone(j.events)
	j.mu.Unlock()
	var all []steps.Step
	lists := map[EventKind]steps.Step{} // the last one of each stands for all
	for _, e := range events {
		switch e.Kind {
		case TextPiece:
			all = append(all, steps.Step{Kind: string(TextPiece), Text: e.Text})
		case ActivityStep:
			a := e.Activity
			all = append(all, steps.Step{Kind: string(ActivityStep), ID: a.ID, Text: a.Title, State: string(a.State),
				Took: a.Took, Output: a.Output, Cut: a.Cut, Change: a.Change, Why: a.Why, Helper: a.Helper, Of: a.Of})
		case ToDo, Helpers:
			one := steps.Step{Kind: string(e.Kind), ID: "marshal-" + string(e.Kind)}
			for _, s := range e.Steps {
				one.List = append(one.List, steps.Line{Text: s.Title, State: string(s.State)})
			}
			lists[e.Kind] = one
		case Asked:
			asked := e.Question.Text
			if e.Question.Plan != "" { // it would stand there as one long line
				asked, _, _ = strings.Cut(strings.TrimSpace(asked), "\n")
			}
			all = append(all, steps.Step{Kind: string(ActivityStep), ID: "asked-" + e.Question.ID, Text: "Asked you: " + oneLine(asked, 300), State: string(ActivityDone)})
		}
	}
	for _, kind := range []EventKind{ToDo, Helpers} { // at the end, because the start of a long run is left out
		if one, told := lists[kind]; told {
			all = append(all, one)
		}
	}
	_ = h.needs.Store.Save(Record{Kind: stepsKind, Key: j.id, Time: j.began, Data: steps.Pack(all, string(TextPiece))})
}

// Steps returns what a worker did and wrote so far, also after a restart of
// Marshal. It is shortened: the pieces of a text are one, questions are activities
// that nobody can answer any more, and of a very long run the start is left out. Of
// what the commands printed only the end is kept, and of long runs only that of the
// last ones; Activity.Cut says so. Of what was changed the beginning is kept.
func (h *Head) Steps(run string) ([]Event, error) {
	if j := h.job(run); j != nil && j.what == "build" && !j.isUnborn() {
		h.keepSteps(j)
	}
	r, found, err := h.needs.Store.Load(stepsKind, run)
	if err != nil {
		return nil, errors.New("The steps of this worker could not be read.")
	}
	if !found {
		return nil, errors.New("The steps of this worker were not kept.")
	}
	all, err := steps.Read(r.Data)
	if err != nil {
		return nil, errors.New("The steps of this worker could not be read.")
	}
	events := []Event{}
	for _, s := range all {
		e := Event{Kind: EventKind(s.Kind), Job: run, Text: s.Text}
		switch s.Kind {
		case steps.Cut:
			e = Event{Kind: ActivityStep, Job: run, Activity: Activity{ID: "marshal-cut", Title: "The steps before this were left out", State: ActivityDone}}
		case string(ActivityStep):
			e = Event{Kind: ActivityStep, Job: run, Activity: Activity{ID: s.ID, Title: s.Text, State: ActivityState(s.State),
				Took: s.Took, Output: s.Output, Cut: s.Cut, Change: s.Change, Why: s.Why, Helper: s.Helper, Of: s.Of}}
		case string(ToDo), string(Helpers):
			for _, line := range s.List {
				e.Steps = append(e.Steps, Step{Title: line.Text, State: ActivityState(line.State)})
			}
		}
		events = append(events, e)
	}
	return events, nil
}

// Job is something that runs here now.
type Job struct {
	ID       string // for Watch, Stop and Answer
	What     string // "plan", "build", "review", "design", "join" or "check"
	Run      string // the run it is about, or empty
	Title    string
	Chat     bool // it was ordered in the chat, or goes on by itself, so no window has its stream yet
	Started  time.Time
	Ordered  time.Time    // when it was ordered, also when it had to wait since
	Question *Question    // what it asks the user, or nil
	Mode     Mode         // as Run.Mode
	Paused   bool         // as Run.Paused
	Asks     bool         // its Question is whether it may start at all; Answer takes the click as for every other
	Waits    string       // as Run.Waits: when it is not empty, nobody works at it now, so do not count it among what runs
	With     EngineChoice // who does it, as in an order; a model that is empty is the engine's usual one; empty for "check"

	unborn bool      // as about.unborn
	said   time.Time // when its words were written, for one that has no run yet
}

// Jobs returns what runs here now, the oldest first, also what was ordered in the
// chat. Each can be followed with Watch.
func (h *Head) Jobs() []Job {
	all := []Job{}
	for _, j := range h.running() {
		mode := h.modeOf(j)
		j.mu.Lock()
		mode = cmp.Or(mode, j.terms.Mode)
		one := Job{ID: j.id, What: j.what, Run: j.run, Title: j.title, Chat: j.chat, Started: j.began, Ordered: j.began, Mode: mode, With: j.with, Paused: j.paused, Asks: j.start != nil, Waits: j.waits, said: j.began}
		if j.unborn {
			one.unborn, one.said = true, j.about.said
		}
		if !j.admitted.IsZero() {
			one.Started = j.admitted
		}
		if j.paused {
			one.Waits = pausedWords
		}
		if len(j.asked) > 0 {
			q := j.asked[0]
			one.Question = &q
		}
		j.mu.Unlock()
		all = append(all, one)
	}
	return all
}

// loadJSON reads one record of this branch into to. found is false when there is none.
func (h *Head) loadJSON(kind, key string, to any) (found bool, err error) {
	r, found, err := h.needs.Store.Load(kind, key)
	if err == nil && found {
		err = readRecord(r, to)
	}
	return found, err
}

func readRecord(r Record, to any) error {
	if strings.TrimSpace(string(r.Data)) == "null" {
		return errors.New("The saved record is empty.")
	}
	return json.Unmarshal(r.Data, to)
}

func (h *Head) saveJSON(kind, key string, what any) error {
	data, err := json.Marshal(what)
	if err != nil {
		return err
	}
	return h.put(Record{Kind: kind, Key: key, Time: time.Now(), Data: data})
}
