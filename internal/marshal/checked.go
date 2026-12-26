package marshal

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// Work in a project that is kept as a tree: the rule that everybody is told, the worker's
// own branch, the place that the user chose, and the check of what came out.

// treeOfWork says whether new work is held to the tree, and what everybody who plans or
// writes code is told then. In every other project it changes nothing.
func (r *root) treeOfWork() (held bool, rule string, err error) {
	if r.mapped == nil {
		return false, "", nil
	}
	state, err := r.mapped.Tree()
	if err != nil {
		return false, "", errors.New("Marshal cannot read how this project is built, so no work was started. " + sentence(err.Error()))
	}
	return state.Held, state.Rule, nil
}

// leadsTree is what the engine of a conversation is told in such a project.
func (r *root) leadsTree() string {
	held, rule, _ := r.treeOfWork()
	if !held {
		return ""
	}
	return rule + " In this conversation change no file of the project yourself. Give every change to a worker with work_build, one task for each branch, " +
		"and name the address of its branch as head. Find it with tree_find, or a free address for something new with tree_grow; the user is asked before a new branch grows."
}

// openInBranch opens a worker that has a branch of the tree. It works in a copy of its own,
// its lookup tools answer from the map on which the place was chosen, and what it leaves
// outside its branch is refused by checkTree.
func (r *root) openInBranch(ctx context.Context, o work.Opening, head work.TreeHead) (work.Session, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, errors.New("Marshal cannot start its own tools for this worker.")
	}
	start, err := r.mapped.ToolsFor(ctx, program, o.Folder, head.Reference)
	if err != nil {
		return nil, plainly(err)
	}
	tools := slices.DeleteFunc(r.toolServers(""), func(s engines.ToolServer) bool { return s.Name == start.Name })
	return r.openWorker(ctx, o, append(tools, engines.ToolServer(start)))
}

// keptCheck is what the check of a result found, as the windows show it.
type keptCheck struct {
	Refused, Unclear bool
	First            string
	Findings         []checkFinding
	Limits           []string
}

type checkFinding struct {
	Text              string
	Existing, Unknown bool
}

type runKey struct{}

// ofRun marks a delivery, so that what its check finds is kept with the run.
func ofRun(ctx context.Context, run string) context.Context {
	return context.WithValue(asksNobody(ctx), runKey{}, run)
}

// checkTree holds finished work against the tree, and before it is joined also the place
// that the user chose.
func (r *root) checkTree(ctx context.Context, c work.TreeChange) (unclear string, err error) {
	run, _ := ctx.Value(runKey{}).(string)
	if c.Joining {
		if err := r.mapped.CheckPlace(ctx, c.Scope.Reference); err != nil {
			if errors.Is(err, architecture.ErrPlaceChanged) && run != "" {
				r.placeIsStale(run)
			}
			return "", plainly(err)
		}
	}
	found, err := r.mapped.CheckWork(ctx, architecture.TreeChange{Folder: c.Scope.Folder, Base: c.Base, Result: c.Result, BeforeJoin: c.BeforeJoin})
	if err != nil {
		return "", errors.New("The changes could not be held against the project's tree. " + sentence(err.Error()))
	}
	kept := keptCheck{Refused: found.Refused, Unclear: found.Unclear, First: found.First, Limits: found.Limits,
		Findings: convert(found.Findings, func(f architecture.TreeFinding) checkFinding {
			return checkFinding{Text: f.String(), Existing: f.Existing, Unknown: f.Unknown}
		})}
	data, err := json.Marshal(kept)
	if err == nil {
		err = r.opened.Put(project.Record{Kind: checkKind, Key: cmp.Or(run, c.Result), Bytes: data, Time: time.Now()})
	}
	if err != nil {
		return "", errors.New("The check of this work could not be saved.")
	}
	switch {
	case found.Refused:
		return "", errors.New(sentence(found.First))
	case found.Unclear:
		return sentence(found.First), nil
	}
	return "", nil
}

// checkOf is what the last check of a run found, nil when there is nothing to show.
func (r *root) checkOf(k work.Run) *keptCheck {
	for _, key := range []string{k.ID, k.Commit} {
		if key == "" || k.Task.Head == "" {
			continue
		}
		one, found, err := r.opened.Get(checkKind, key)
		var c keptCheck
		if err != nil || !found || json.Unmarshal(one.Bytes, &c) != nil {
			continue
		}
		if !c.Refused && !c.Unclear && len(c.Findings) == 0 {
			return nil
		}
		return &c
	}
	return nil
}

// followTree brings the map up to date after a merge.
func (r *root) followTree(ctx context.Context) error {
	_, err := r.mapped.FollowTree(ctx)
	r.lookAtTree(nil)
	return err
}

// point is the place that the user chose on the map. In a project that is kept as a tree it
// is remembered by its words, so that it goes with them to the worker. When a run waits for
// its place to be chosen again, it gets this one.
func (r *root) point(ctx context.Context, s architecture.Selection, words string) (architecture.Pointed, error) {
	if held, _, _ := r.treeOfWork(); !held {
		return r.mapped.Point(ctx, s, words)
	}
	at, err := r.mapped.ResolvePlace(ctx, s, words)
	if err != nil {
		return at, err
	}
	if err := r.opened.Put(project.Record{Kind: placeKind, Key: at.Reference, Bytes: []byte(strings.TrimSpace(at.Text)), Time: time.Now()}); err != nil {
		return at, errors.New("Marshal could not remember this place. Choose it again.")
	}
	r.branches.mu.Lock()
	run := r.branches.stale
	r.branches.mu.Unlock()
	if run != "" {
		if err := r.work.ChoosePlace(asksNobody(ctx), run, at.Reference); err == nil { // else it is another branch, and only the next message is about it
			r.branches.mu.Lock()
			r.branches.stale = ""
			r.branches.mu.Unlock()
			r.lookAtTree(func(s *standing) { s.Failure, s.Stale = "", false })
			r.before.tell("The place of" + named(r.titleOf(run)) + " is chosen again. Accept the work now.")
		}
	}
	return at, nil
}

func (r *root) placeIsStale(run string) {
	r.branches.mu.Lock()
	r.branches.stale = run
	r.branches.mu.Unlock()
	r.lookAtTree(func(s *standing) { s.Failure, s.Stale = architecture.ErrPlaceChanged.Error(), true })
}

// placeIn is the reference of the place whose words stand in a text, the last chosen one, or
// empty.
func (r *root) placeIn(text string) (reference string) {
	if held, _, _ := r.treeOfWork(); !held {
		return ""
	}
	all, _ := r.opened.List(placeKind)
	var last time.Time
	for _, one := range all {
		if words := string(one.Bytes); words != "" && one.Time.After(last) && strings.Contains(text, words) {
			reference, last = one.Key, one.Time
		}
	}
	return reference
}

// withPlace tells the engine of a conversation the reference of the place that the user
// chose, for the tools with which it orders work.
func (r *root) withPlace(text string) string {
	if reference := r.placeIn(text); reference != "" {
		return text + "\n\n(The reference of the chosen place for the tools is " + reference + ". Give it to tree_find, work_build or work_plan unchanged, and do not tell it to the user.)"
	}
	return text
}

// joinBranch is the click on what a worker asks to have connected outside its branch.
func (r *root) joinBranch(run string, connect bool) error {
	if connect {
		return errors.New("Marshal cannot write this connection itself yet. Press Keep separate, accept the work, and order the connection as work of its own.")
	}
	return r.work.AnswerJoin(run, false)
}
