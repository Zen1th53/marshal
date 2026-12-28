package marshal

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/work"
)

// Where a piece of work belongs in the tree. When no branch fits, or the one that was named
// is not there yet, the user is asked where the work was ordered: in the reply of the
// conversation, or in the plan or the worker's own stream. Both windows show such a question
// like one of an engine.

// asker puts a question and waits for the click. The answer is false when nobody will click
// any more.
type asker func(ctx context.Context, text, why string, choices []work.Choice) (choice string, ok bool)

type askerKey struct{}

// treeAsks begins the name of each question that is put here.
const treeAsks = "tree-"

// put opens a question. Its name goes with it to the window.
func (b *branches) put() (id string, answer chan string) {
	id, answer = treeAsks+rand.Text(), make(chan string, 1)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asks[id] = answer
	return id, answer
}

func (b *branches) away(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if to, open := b.asks[id]; open {
		delete(b.asks, id)
		close(to)
	}
}

// answered takes a click on one of these questions; is is false when it is another one.
func (b *branches) answered(id, choice string) (is bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	to, is := b.asks[id]
	if is {
		delete(b.asks, id)
		to <- choice
	}
	return is
}

// asking gives the work that start begins a way to ask in its own stream. In a project that
// is not kept as a tree nothing is asked, and nothing comes between.
func (r *root) asking(ctx context.Context, start func(ctx context.Context) <-chan work.Event) <-chan work.Event {
	if held, _, _ := r.treeOfWork(); !held {
		return start(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	asks, over, begun := make(chan work.Event), make(chan struct{}), make(chan (<-chan work.Event), 1)
	own := treeAsks + rand.Text() // the name of the job until the work branch has one
	r.branches.provisional(own, cancel)
	var ask asker = func(ctx context.Context, text, why string, choices []work.Choice) (string, bool) {
		id, answer := r.branches.put()
		defer r.branches.away(id)
		select {
		case asks <- work.Event{Kind: work.Asked, Question: work.Question{ID: id, Text: text, Reason: why, Choices: choices, At: time.Now()}}:
		case <-over:
			return "", false
		case <-ctx.Done():
			return "", false
		}
		select {
		case choice := <-answer:
			return choice, true
		case <-over:
		case <-ctx.Done():
		}
		return "", false
	}
	go func() {
		if err := r.commitLeft(ctx); err != nil {
			failed := make(chan work.Event, 1)
			failed <- work.Event{Kind: work.Failed, Text: err.Error()}
			close(failed)
			begun <- failed
			return
		}
		begun <- start(context.WithValue(ctx, askerKey{}, ask))
	}()
	out := make(chan work.Event)
	go func() {
		defer close(out)
		defer cancel()
		defer r.branches.away(own)
		defer close(over)
		var in <-chan work.Event
		job := own
		for {
			select {
			case in = <-begun:
				begun = nil
			case e := <-asks:
				e.Job = job
				out <- e
			case e, more := <-in:
				if !more {
					return
				}
				job = cmp.Or(e.Job, job)
				out <- e
			}
		}
	}()
	return out
}

// provisional lets the job be stopped by its name before the work branch knows it.
func (b *branches) provisional(id string, stop context.CancelFunc) {
	answer := make(chan string, 1)
	b.mu.Lock()
	b.asks[id] = answer
	b.mu.Unlock()
	go func() {
		if _, stopped := <-answer; stopped {
			stop()
		}
	}()
}

func (r *root) answerJob(job, question, choice string) error {
	if r.branches.answered(question, choice) {
		return nil
	}
	return r.work.Answer(job, question, choice)
}

// answerJobWith also says who is to do the work, for the question whether it may start.
func (r *root) answerJobWith(job, question, choice string, with work.EngineChoice, mode work.Mode) error {
	if r.branches.answered(question, choice) {
		return nil
	}
	return r.work.AnswerWith(job, question, choice, with, mode)
}

func (r *root) stopJob(job string) {
	if !r.branches.answered(job, "stop") {
		r.work.Stop(job)
	}
}

// askInChat is the asker of the conversation whose engine orders the work, or nil when it is
// not known which one that is.
func (r *root) askInChat() asker {
	r.heard.mu.Lock()
	var running []string
	for id := range r.heard.running {
		running = append(running, id)
	}
	r.heard.mu.Unlock()
	r.branches.mu.Lock()
	orderer := r.branches.orderer
	r.branches.mu.Unlock()
	if len(running) == 1 {
		orderer = running[0]
	} else if !slices.Contains(running, orderer) {
		return nil
	}
	t := r.talks.all()[orderer]
	if t == nil {
		return nil
	}
	return func(ctx context.Context, text, why string, choices []work.Choice) (string, bool) {
		t.mu.Lock()
		over := t.over
		t.mu.Unlock()
		if over == nil {
			return "", false
		}
		id, answer := r.branches.put()
		defer r.branches.away(id)
		select {
		case t.asks <- conversation.Event{Kind: conversation.Asked, Question: conversation.Question{ID: id, Text: text, Reason: why,
			Choices: convert(choices, func(c work.Choice) conversation.Choice {
				return conversation.Choice{ID: c.ID, Label: c.Label, No: c.No}
			})}}:
		case <-over:
			return "", false
		}
		select {
		case choice := <-answer:
			return choice, true
		case <-over:
			return "", false
		}
	}
}

// asksNobody is for the calls under which nothing may wait for a click.
func asksNobody(ctx context.Context) context.Context {
	var nobody asker = func(context.Context, string, string, []work.Choice) (string, bool) { return "", false }
	return context.WithValue(ctx, askerKey{}, nobody)
}

// Without a click there is nowhere to begin.
var errNoPlace = errors.New("This work has no branch in the project's tree yet, so it was not started. Open Architecture and press Grow a branch.")

const notNow = "The branch was not grown, so nothing was started."

// leftForLater is the user's own "Not now": a plan goes on without the tasks of this branch.
type leftForLater struct{}

func (leftForLater) Error() string { return "This was left for later, so nothing was started." }
func (leftForLater) Unwrap() error { return work.ErrBranchDeferred }

// resolve finds the one head for a task, and asks when there is none. The work branch keeps
// the project locked while it merges, so for a run that is there already nobody is asked.
func (r *root) resolve(ctx context.Context, t work.Task) (work.TreeHead, error) {
	address, reference := t.Head, t.Reference
	if address == "" && reference == "" {
		if ordered, _ := ctx.Value(newOrderKey{}).(bool); !ordered && r.unplaced(t) {
			address = "." // it was begun before the project was kept as a tree
		} else {
			reference = r.placeIn(t.Title + "\n" + t.Do)
		}
	}
	if address != "" || reference != "" {
		find := r.headToBegin
		if merging, _ := ctx.Value(runKey{}).(string); merging != "" { // what is there already keeps its place
			find = r.treeHead
		}
		head, err := find(ctx, address, reference)
		if !errors.Is(err, architecture.ErrNoBranch) || address == "" {
			return toWorkHead(head), plainly(err)
		}
	}
	ask, _ := ctx.Value(askerKey{}).(asker)
	if ask == nil {
		ask = r.askInChat()
	}
	words := cmp.Or(t.Title, work.TitleOf(t))
	if address == "" {
		s, found, err := r.placeFor(ctx, words, t.Do, ask)
		if err != nil {
			return work.TreeHead{}, err
		}
		if found != "" {
			head, err := r.treeHead(ctx, found, "")
			return toWorkHead(head), plainly(err)
		}
		address = s.Address
	}
	if ask == nil {
		return work.TreeHead{}, errNoPlace
	}
	yes, ok := ask(ctx, "Grow the branch "+address+" for “"+words+"”?", "", []work.Choice{{ID: "grow", Label: "Grow this branch"}, {ID: "no", Label: "Not now", No: true}})
	if !ok {
		return work.TreeHead{}, errors.New(notNow)
	}
	if yes != "grow" {
		return work.TreeHead{}, leftForLater{}
	}
	head, err := delivers(r, func() (architecture.TreeHead, error) {
		head, err := r.grow(context.WithoutCancel(ctx), address, words)
		if err == nil && t.Reference != "" { // the task keeps the place with which it was ordered
			head, err = r.headToBegin(context.WithoutCancel(ctx), address, t.Reference)
		}
		return head, plainly(err)
	})
	return toWorkHead(head), err
}

// placeFor looks where work belongs that names no branch: the one that fits, or where a new
// one would grow.
func (r *root) placeFor(ctx context.Context, title, do string, ask asker) (s architecture.TreeSuggestion, address string, err error) {
	if _, err = r.mapped.Map(); errors.Is(err, architecture.ErrNoMap) {
		_, err = r.mapped.FollowTree(ctx)
	}
	if err != nil {
		return s, "", plainly(err)
	}
	named, fresh := r.placeLines(ctx, do)
	if len(named)+len(fresh) == 0 {
		named, fresh = r.placeToGrow(ctx, cmp.Or(do, title))
	}
	if len(named)+len(fresh) == 0 {
		named, fresh = r.placesNamed(ctx, title+"\n"+do)
	}
	if len(named) == 1 && len(fresh) == 0 { // the order says where
		return s, named[0], nil
	}
	if len(named) == 0 && len(fresh) == 1 {
		return architecture.TreeSuggestion{Address: fresh[0]}, "", nil
	}
	found, err := r.mapped.FindPlace(ctx, title)
	if err == nil && len(found.Matches) == 0 && do != "" && do != title && len(named)+len(fresh) == 0 {
		found, err = r.mapped.FindPlace(ctx, do)
	}
	if err != nil {
		return s, "", plainly(err)
	}
	at := func(id string) string {
		for _, m := range found.Matches {
			if m.ID == id {
				return cmp.Or(m.Address, ".")
			}
		}
		return ""
	}
	if len(named)+len(fresh) > 0 {
		if len(found.Choices) == 0 && len(found.Matches) > 0 && slices.Contains(named, at(found.Matches[0].ID)) {
			return s, at(found.Matches[0].ID), nil
		}
		if ask == nil {
			return s, "", errNoPlace
		}
		all := slices.Concat(named, fresh)
		choice, ok := ask(ctx, "Where does “"+title+"” belong?", "", orNotNow(convert(all, func(a string) work.Choice { return work.Choice{ID: a, Label: a} })))
		switch {
		case ok && slices.Contains(named, choice):
			return s, choice, nil
		case ok && slices.Contains(fresh, choice):
			return architecture.TreeSuggestion{Address: choice}, "", nil
		case ok:
			return s, "", leftForLater{}
		}
		return s, "", errors.New(notNow)
	}
	switch {
	case len(found.Choices) > 0:
		if ask == nil {
			return s, "", errNoPlace
		}
		choice, ok := ask(ctx, "Where does “"+title+"” belong?", "", orNotNow(convert(found.Choices, func(c architecture.Choice) work.Choice { return work.Choice{ID: c.ID, Label: c.Label} })))
		if !ok {
			return s, "", errors.New(notNow)
		}
		if at(choice) == "" {
			return s, "", leftForLater{}
		}
		return s, at(choice), nil
	case len(found.Matches) > 0:
		return s, at(found.Matches[0].ID), nil
	}
	s, err = r.mapped.SuggestBranch(ctx, title, "")
	return s, "", plainly(err)
}

// orNotNow lets the user close a question about a place without choosing one.
func orNotNow(places []work.Choice) []work.Choice {
	return append(places, work.Choice{ID: "not now", Label: "Not now", No: true}) // no address has a space
}

// placeLine is a line at the beginning of an order that says where the work goes.
var placeLine = regexp.MustCompile("^(Father|Parent|Folder):\\s*[`'\"]?([^\\s`'\"]+)[`'\"]?$")

// placeLines is the place of an order that begins with its father and its folder, each on a line of
// its own: the branch when it is there, else the new one. It is empty for any other order, and when
// there is no such father.
func (r *root) placeLines(ctx context.Context, order string) (named, fresh []string) {
	var father, folder string
	for line := range strings.Lines(strings.TrimSpace(order)) {
		found := placeLine.FindStringSubmatch(strings.TrimSpace(line))
		if found == nil {
			break
		}
		place := strings.TrimSuffix(strings.TrimPrefix(found[2], "./"), "/")
		if found[1] == "Folder" {
			folder = cmp.Or(folder, place)
		} else {
			father = cmp.Or(father, place)
		}
	}
	state, err := r.mapped.Tree()
	if err != nil || !state.Held || father == "" || folder == "" {
		return nil, nil
	}
	father, folder = strings.TrimPrefix(father, state.Folder+"/"), strings.TrimPrefix(folder, state.Folder+"/")
	if father == state.Folder {
		father = "." // the folder in which the tree begins is its root
	}
	return r.placeUnder(ctx, state.Folder, father, path.Join(father, strings.TrimPrefix(folder, father+"/")))
}

// growLine is the beginning of an order that says which branch is to be grown. A name without a
// stroke needs a colon after it, for "Grow the branch that …" names none.
var growLine = regexp.MustCompile("^(?i:grow (?:the |a )?(?:new )?branch) [`'\"]?([^\\s`'\":,;]+/[^\\s`'\":,;]+|[^\\s`'\":,;]+[`'\"]?:)")

// pathLine is the beginning of an order with nothing but the path of its place: "web/greeting: …".
var pathLine = regexp.MustCompile("^[`'\"]?([^\\s`'\":,;]+/[^\\s`'\":,;]+)[`'\"]?:\\s")

// placeToGrow is the place of an order that begins with the branch it wants grown. Files that it
// names further on, such as the caller in the branch above, do not make the place uncertain.
func (r *root) placeToGrow(ctx context.Context, order string) (named, fresh []string) {
	order = strings.TrimSpace(order)
	found := growLine.FindStringSubmatch(order)
	if found == nil {
		found = pathLine.FindStringSubmatch(order)
	}
	state, err := r.mapped.Tree()
	if err != nil || !state.Held || found == nil {
		return nil, nil
	}
	address := strings.TrimPrefix(strings.TrimRight(strings.TrimPrefix(found[1], "./"), "`'\":/."), state.Folder+"/")
	if path.Ext(address) != "" {
		return nil, nil // it is a file
	}
	return r.placeUnder(ctx, state.Folder, path.Dir(address), address)
}

// placeUnder is one place under a father that is there: the branch when it is there too, else
// the new one.
func (r *root) placeUnder(ctx context.Context, folder, father, address string) (named, fresh []string) {
	if !fs.ValidPath(address) || address == "." {
		return nil, nil
	}
	if _, err := r.treeHead(ctx, father, ""); err != nil {
		return nil, nil
	}
	if _, err := r.treeHead(ctx, address, ""); err == nil {
		return []string{address}, nil
	}
	if _, err := fs.Stat(r.files(), path.Join(folder, address)); errors.Is(err, fs.ErrNotExist) {
		return nil, []string{address}
	}
	return nil, nil
}

// placesNamed are the branches in which the files and folders lie that an order names, and those
// that are not there yet. A file at the root belongs to no branch.
func (r *root) placesNamed(ctx context.Context, order string) (named, fresh []string) {
	state, err := r.mapped.Tree()
	if err != nil || !state.Held {
		return nil, nil
	}
	add := func(to *[]string, address string) {
		if !slices.Contains(*to, address) {
			*to = append(*to, address)
		}
	}
	begins, _, _ := strings.Cut(order, "\n")
	for _, word := range strings.Fields(order) {
		heads := strings.HasSuffix(word, ":") && slices.Contains(strings.Fields(begins), word) // "web/greeting: a function"
		word = strings.TrimPrefix(strings.Trim(word, "`'\"“”‘’«»()[]{}<>,;:!?."), "./")
		name := strings.TrimSuffix(word, "/")
		if !strings.Contains(word, "/") || !fs.ValidPath(name) || strings.Contains(word, "://") {
			continue
		}
		dir, inRoot := name, state.Folder == "."
		if !inRoot {
			if dir, inRoot = strings.CutPrefix(name, state.Folder+"/"); !inRoot {
				continue
			}
		}
		file := !strings.HasSuffix(word, "/") && path.Ext(name) != ""
		if file {
			dir = path.Dir(dir)
		}
		if dir == "." {
			continue
		}
		near := dir
		for near != "." {
			if _, err := r.treeHead(ctx, near, ""); err == nil {
				break
			}
			near = path.Dir(near)
		}
		switch _, missing := fs.Stat(r.files(), path.Join(state.Folder, dir)); {
		case heads && !file && near != "." && near == path.Dir(dir) && errors.Is(missing, fs.ErrNotExist):
			add(&fresh, dir)
		case near != ".":
			add(&named, near)
		case errors.Is(missing, fs.ErrNotExist) && !strings.Contains(dir, "/") && (file || strings.HasSuffix(word, "/") || state.Folder != "."): // not just two words with a stroke between them
			add(&fresh, dir)
		}
	}
	return named, fresh
}

// newOrderKey marks an order that a window gives anew, also when the same one was given before.
type newOrderKey struct{}

// unplaced says whether a run of this task was begun before the project was kept as a tree, and is
// not decided yet: the same order after a Decline or an Accept is a new one.
func (r *root) unplaced(t work.Task) bool {
	all, _ := r.work.SavedRuns()
	return slices.ContainsFunc(all, func(k work.Run) bool {
		return k.Task.Head == "" && k.State != work.Running && k.State != work.RunDeclined && k.State != work.RunAccepted && k.Task.ID == t.ID && k.Task.Title == t.Title && k.Task.Do == t.Do
	})
}

func toWorkHead(h architecture.TreeHead) work.TreeHead {
	return work.TreeHead{Head: h.Address, Folder: h.Folder, Revision: h.Revision, Digest: h.Digest, Reference: h.Reference}
}
