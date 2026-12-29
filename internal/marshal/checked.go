package marshal

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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

// protocolOfLead is what the engine of a conversation is told in such a project, where it can
// change files itself. A project that is not held to a tree has nothing of it.
func (r *root) protocolOfLead() string {
	if r.mapped == nil {
		return ""
	}
	state, _ := r.mapped.Tree() // an order that needs the tree says itself why it cannot be read
	return state.LeadProtocol()
}

// ownBranch tells a worker what is its own, in the words of the tree's protocol. The rule stands
// in its order already.
func (r *root) ownBranch(folder, card string, files []string) string {
	state, err := r.mapped.Tree()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.Replace(state.BranchProtocol(folder, card, files), state.Rule, "", 1))
}

// withOwnBranch puts before the rule of the tree in an order where the branch of its agent is. The
// work branch says that itself to who builds, connects and reviews; who plans or designs has the
// whole tree.
func (r *root) withOwnBranch(text string) string {
	if r.mapped == nil {
		return text
	}
	state, err := r.mapped.Tree()
	if err != nil || !state.Held || state.Rule == "" {
		return text
	}
	return strings.Replace(text, state.Rule, state.BranchProtocol(state.Folder, path.Join(state.Folder, "node.json"), nil), 1)
}

// openInBranch opens a worker that has a branch of the tree. It works in a copy of its own,
// its lookup tools answer from the map on which the place was chosen, and what it leaves
// outside its branch is found by checkTree.
func (r *root) openInBranch(ctx context.Context, o work.Opening, head work.TreeHead) (work.Session, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, errors.New("Marshal cannot start its own tools for this worker.")
	}
	start, err := r.toolsInBranch(ctx, program, o.Folder, head.Reference)
	if err != nil {
		return nil, plainly(err)
	}
	tools := slices.DeleteFunc(r.toolServers(""), func(s engines.ToolServer) bool { return s.Name == start.Name })
	return r.openWorker(ctx, o, append(tools, engines.ToolServer(start)))
}

// keptCheck is what the check of a result found, as the windows show it. Breaks are those for
// which the work goes back, and which the map keeps when the user accepts it all the same.
type keptCheck struct {
	Refused, Unclear bool
	First            string
	Findings         []checkFinding
	Limits           []string
	Breaks           []architecture.TreeFinding
	Fixing           bool `json:"-"`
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
		if err := r.mapped.CheckPlace(ctx, r.placeNow(c.Scope.Reference)); err != nil {
			if errors.Is(err, architecture.ErrPlaceChanged) && run != "" {
				r.lookAtTree(func(s *standing) { s.Failure, s.StaleRun = architecture.ErrPlaceChanged.Error(), run })
			}
			return "", plainly(err)
		}
	}
	change := architecture.TreeChange{Folder: c.Scope.Folder, Named: c.OrderedFiles, Base: c.Base, Result: c.Result, BeforeJoin: c.BeforeJoin}
	found, err := r.mapped.CheckWork(ctx, change)
	if inside := filesInNamed(found, c.OrderedFiles); err == nil && len(inside) > 0 {
		change.Named = append(inside, c.OrderedFiles...)
		found, err = r.mapped.CheckWork(ctx, change)
	}
	if err != nil {
		return "", errors.New("The changes could not be held against the project's tree. " + sentence(err.Error()))
	}
	found = r.notOfWork(found, c.Scope.Folder)
	kept := keptCheck{Refused: found.NeedsRepair(), Unclear: found.Unclear, First: found.First, Limits: found.Limits,
		Findings: convert(found.Findings, func(f architecture.TreeFinding) checkFinding {
			return checkFinding{Text: f.String(), Existing: f.Existing, Unknown: f.Unknown}
		}),
		Breaks: slices.DeleteFunc(slices.Clone(found.Findings), func(f architecture.TreeFinding) bool { return f.Existing || f.Unknown })}
	data, err := json.Marshal(kept)
	// A merge that was cut off is finished at the next start, where only its result is known.
	for _, key := range slices.Compact([]string{cmp.Or(run, c.Result), c.Result}) {
		if err == nil {
			err = r.opened.Put(project.Record{Kind: checkKind, Key: key, Bytes: data, Time: time.Now()})
		}
	}
	if err != nil {
		return "", errors.New("The check of this work could not be saved.")
	}
	switch {
	case kept.Refused:
		return "", breaksOf(kept.Breaks)
	case found.Unclear:
		return sentence(found.First), nil
	}
	return "", nil
}

// hasAcceptedMap reports whether there is a map to compare the code with. The tree check of a worker
// has nothing to say before.
func (r *root) hasAcceptedMap() bool {
	all, err := r.mapped.History()
	return err == nil && slices.ContainsFunc(all, func(v architecture.Revision) bool { return v.Accepted })
}

// filesInNamed are the files with a finding that lie in a folder which the order names, such as
// docs/. The check knows single files only.
func filesInNamed(found architecture.TreeCheck, named []string) (files []string) {
	for _, f := range found.Findings {
		if !slices.Contains(files, f.File) && !slices.Contains(named, f.File) && slices.ContainsFunc(named, func(name string) bool {
			return strings.HasSuffix(name, "/") && strings.HasPrefix(f.File, name)
		}) {
			files = append(files, f.File)
		}
	}
	return files
}

// notOfWork takes out of what is new in a check what the work of this branch did not do. An old
// folder needs no card, but the card of its father names it as soon as it is connected, and the
// worker may not be asked to write a card for code that it did not make. And where the father gets
// its first card, the other branches in it are named by their own connections.
func (r *root) notOfWork(found architecture.TreeCheck, folder string) architecture.TreeCheck {
	has := func(file string) bool {
		_, err := os.Stat(filepath.Join(r.opened.Folder, filepath.FromSlash(file)))
		return !errors.Is(err, os.ErrNotExist)
	}
	father := path.Join(path.Dir(folder), "node.json")
	firstCard := folder != "." && !has(father)
	other := func(f architecture.TreeFinding) bool {
		_, child, ok := strings.Cut(f.Text, " does not name its child ")
		return strings.HasSuffix(f.Text, " has no card.") && has(path.Dir(f.File)) && !has(f.File) ||
			firstCard && f.File == father && ok && child != path.Base(folder)+"." ||
			// A branch was ordered in this one while the work gave it its first card.
			ok && !has(f.File) && has(path.Join(path.Dir(f.File), strings.TrimSuffix(child, "."))) && path.Join(path.Dir(f.File), strings.TrimSuffix(child, ".")) != folder
	}
	var fresh, before []architecture.TreeFinding
	for _, f := range found.Findings {
		f.Existing = f.Existing || other(f)
		if f.Existing {
			before = append(before, f)
		} else {
			fresh = append(fresh, f)
		}
	}
	found.Findings, found.First, found.Unclear = append(fresh, before...), "", false
	if len(fresh) > 0 {
		found.First, found.Unclear = fresh[0].String(), !found.NeedsRepair()
	}
	return found
}

// breaksOf are findings as the work branch sends them back: behind the file and the line stands
// first what is wrong, and then what to do.
func breaksOf(all []architecture.TreeFinding) work.TreeFindings {
	return convert(all, func(f architecture.TreeFinding) work.TreeBreak {
		wrong, more, _ := strings.Cut(f.Text, ". ")
		if name, rest, ok := strings.Cut(wrong, " points "); ok && f.From != "" && !strings.Contains(name, " ") {
			wrong = "points " + rest
		} else {
			wrong = "— " + wrong
		}
		return work.TreeBreak{File: f.File, Line: max(f.Line, 1), // what is wrong with a whole file is told at its beginning
			Rule: strings.TrimSuffix(wrong, ".") + ".", Fix: strings.TrimSpace(strings.TrimSpace(more+" "+f.Rule) + " " + f.Instead)}
	})
}

// checkFor is the kept check that found just these breaks. Another one is of an earlier version
// of the work.
func (r *root) checkFor(breaks work.TreeFindings, keys ...string) *keptCheck {
	for _, key := range keys {
		if key == "" {
			continue
		}
		one, found, err := r.opened.Get(checkKind, key)
		var c keptCheck
		if err == nil && found && json.Unmarshal(one.Bytes, &c) == nil && slices.Equal(breaksOf(c.Breaks), breaks) {
			c.Refused = len(c.Breaks) > 0 // one from before results were sent back has a reason of its own
			return &c
		}
	}
	return nil
}

// checkOf is what the last check of a run found, nil when there is nothing to show.
func (r *root) checkOf(k work.Run) *keptCheck {
	if k.Task.Head == "" {
		return nil
	}
	if k.State == work.Running {
		if broken := r.repairs(k.ID); broken != "" {
			return &keptCheck{Refused: true, Fixing: true, First: broken, Findings: []checkFinding{{Text: broken}}}
		}
		return nil
	}
	if k.State == work.RunAccepted && k.Newer != "" { // another one that went on from it was merged, and has its own
		return nil
	}
	c := r.checkFor(k.Breaks, k.ID, k.Commit)
	if c == nil && len(k.Breaks) > 0 {
		c = &keptCheck{Refused: true, First: k.Breaks[0].String(), Findings: convert(k.Breaks, func(b work.TreeBreak) checkFinding { return checkFinding{Text: b.String()} })}
	}
	if c == nil || !c.Refused && !c.Unclear && len(c.Findings) == 0 {
		return nil
	}
	return c
}

// repairs is what a worker is repairing now because the check of its result sent it back, "" for
// every other. The step is the one that the work branch puts among the worker's own.
func (r *root) repairs(run string) string {
	steps, _ := r.work.Steps(run) // none, when there is none yet
	for _, e := range steps {
		if e.Kind == work.ActivityStep && e.Activity.ID == "marshal-repair" {
			_, broken, _ := strings.Cut(e.Activity.Title, ": ")
			return broken
		}
	}
	return ""
}

// fixAgain is the click on "Fix again": the work goes back once more with what the check found, and
// with the words that the user added. note is from a window that puts those findings before the
// words; the work branch adds them itself.
func (r *root) fixAgain(ctx context.Context, run, decision, note string) <-chan work.Event {
	k := r.savedRun(run)
	if c := r.checkOf(k); c != nil {
		var broken []string
		for _, f := range c.Findings {
			if !f.Existing && !f.Unknown {
				broken = append(broken, f.Text)
			}
		}
		note = strings.TrimSpace(strings.TrimPrefix(note, strings.Join(broken, "\n")))
	}
	if k.CanUndoJoin { // the connection is written again, on the same work
		ctx = ofRun(ctx, run)
	}
	r.sayOfRun(run, "")
	return r.job("build", "Repair", "Repair"+named(r.titleOf(run)), func() <-chan work.Event {
		return r.asking(ctx, func(ctx context.Context) <-chan work.Event { return r.work.FixAgain(ctx, run, decision, note) })
	})
}

// fixBeside is fixAgain for a window that does not follow it. An error says why it did not begin.
func (r *root) fixBeside(run, decision, words string) error {
	begins := newBeginning()
	r.beside.Go(func() {
		for e := range r.fixAgain(r.untilClosed(r.life), run, decision, words) {
			if e.Job != "" {
				r.begun.add(e.Job)
			}
			if !begins.hears(e) && e.Kind == work.Failed && e.Job == "" {
				r.sayOfRun(run, "The work"+named(r.titleOf(run))+" was not sent back. "+sentence(e.Text))
			}
		}
	})
	return begins.wait()
}

// beginning lets a click wait a moment for the first word of a job, so that a refusal stands
// beside the button. What is refused later is told like any other end.
type beginning struct {
	mu    sync.Mutex
	gone  bool
	first chan work.Event
}

func newBeginning() *beginning { return &beginning{first: make(chan work.Event, 1)} }

// hears says whether whoever clicked still learns of this event.
func (b *beginning) hears(e work.Event) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gone {
		return false
	}
	b.gone = true
	b.first <- e
	return true
}

func (b *beginning) wait() error {
	var e work.Event
	select {
	case e = <-b.first:
	case <-time.After(time.Second): // the engine is being opened
		b.mu.Lock()
		b.gone = true
		b.mu.Unlock()
		select {
		case e = <-b.first:
		default:
		}
	}
	if e.Kind == work.Failed && e.Job == "" {
		return errors.New(e.Text)
	}
	return nil
}

// keepBreaks writes on the map which breaks of the tree the user has accepted with a result. The
// work is merged by now.
func (r *root) keepBreaks(ctx context.Context, c work.TreeChange, broken work.TreeFindings) error {
	run, _ := ctx.Value(runKey{}).(string)
	kept := r.checkFor(broken, run, c.Result)
	if kept == nil {
		return errors.New("the check of this work is not there any more")
	}
	for try := 1; ; try++ {
		m, err := r.mapped.FollowTree(ctx)
		if err != nil {
			return err
		}
		fresh := slices.DeleteFunc(slices.Clone(kept.Breaks), func(f architecture.TreeFinding) bool { // a merge that was cut off may have written them
			return slices.ContainsFunc(m.AcceptedBreaks, func(b architecture.AcceptedBreak) bool { return b.TreeFinding == f })
		})
		if err = r.mapped.RecordAccepted(m.Revision, m.Digest, fresh); !errors.Is(err, architecture.ErrMapChanged) || try == 3 {
			return err
		}
	}
}

// followTree brings the map up to date after a merge.
func (r *root) followTree(ctx context.Context) error {
	_, err := r.mapped.FollowTree(ctx)
	r.lookAtTree(nil)
	return err
}

// point is the place that the user chose on the map. In a project that is kept as a tree it
// is remembered by its words, so that it goes with them to the worker. When a run waits for
// its place to be chosen again, it gets this one; of is that run as the page showed it.
func (r *root) point(ctx context.Context, s architecture.Selection, words string, of shownRun) (architecture.Pointed, error) {
	if held, _, _ := r.treeOfWork(); !held {
		return r.mapped.Point(ctx, s, words)
	}
	at, err := r.resolvePlace(ctx, s, words)
	if err != nil {
		return at, err
	}
	if run := r.treeNow().StaleRun; run != "" && r.isPlaceOf(run, at) { // else it is another place, and only the next message is about it
		if of.run != run {
			return architecture.Pointed{}, errors.New("This changed meanwhile. Look at it again.")
		}
		if err := r.placeAgain(ctx, of, at.Reference); err != nil {
			return architecture.Pointed{}, err
		}
	}
	if err := r.opened.Put(project.Record{Kind: placeKind, Key: at.Reference, Bytes: []byte(strings.TrimSpace(at.Text)), Time: time.Now()}); err != nil {
		return at, errors.New("Marshal could not remember this place. Choose it again.")
	}
	return at, nil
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
