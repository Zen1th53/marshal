package marshal

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// How the project stands to the tree, for both windows: the offer and the study of an old
// project, the first tree of a new one, and the branches that grow. What was found and
// chosen is kept by the architecture branch. What is kept here is only what one click begins
// and a restart must not lose.

// branches is the one place that both windows ask and tell.
type branches struct {
	clicks sync.Mutex // one click is carried out at a time

	mu       sync.Mutex
	shown    standing
	watching map[chan struct{}]bool
	stop     context.CancelFunc // of the study or the first plan that runs, or nil
	runs     string             // which of the two
	fresh    bool               // the study is shown in the conversation, not only in Architecture
	wants    []planWant         // messages that go to the plan of the first tree
	onPage   bool               // the next message from the page changes that plan
	planned  string             // the conversation whose last message went to the plan
	orderer  string             // the conversation whose engine ordered work last
	asks     map[string]chan string
	opened   bool // the conversations are connected
}

// standing is what the windows show. Version is another one after each change, also over a
// restart.
type standing struct {
	Version          int
	PlanSince        int // the version since which the plan is as it is
	StudySince       int // and the proposal of the study, with what was chosen
	Offer            architecture.StudyOffer
	Progress         string
	Failure          string
	Running          bool   // a study, or the plan of the first tree
	StaleRun         string // the run whose chosen place changed, until the user chooses it again
	Held             bool
	Choice           string
	CanPlan          bool // a first tree can be planned, see treeCanBePlanned
	Said             bool // and the user has said something that it can be planned for
	Question         *architecture.Question
	Study            *architecture.Study
	Saved            bool // the study is not of now
	Plan             *architecture.TreePlan
	Suggestion       *architecture.TreeSuggestion
	SuggestionWanted string // the words for it
}

// Kinds and keys of what is kept.
const (
	treeKind   = "tree"
	treeFirst  = "first"      // firstWork
	treePassed = "passed"     // the text of a plan that the user has put off for the code that came meanwhile
	treeWish   = "wish"       // planWish
	treeBegun  = "begun"      // begunTree
	treeGrows  = "grows"      // growing
	treeCommit = "commit"     // uncommitted
	treeGrown  = "grown/"     // before the address of a branch that a click has grown
	checkKind  = "tree-check" // keptCheck, by the run or by the commit
	placeKind  = "tree-place" // the words of a chosen place, by its reference
)

// firstWork is the request of a new project, until its tree is there and the request went
// to the engine.
type firstWork struct {
	Message  conversation.Message
	Plan     *architecture.TreePlan // once its tree is made: the card stays until the request is sent
	Starting *startingTree          // while its tree is made
}

// growing is a branch that was suggested and waits for the click.
type growing struct {
	Words      string
	Suggestion architecture.TreeSuggestion
}

// uncommitted are files of the tree that are made but in no commit yet.
type uncommitted struct{ Made, Changed []string }

func (r *root) keepTree(key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return r.opened.Put(project.Record{Kind: treeKind, Key: key, Bytes: data, Time: time.Now()})
}

func (r *root) keptTree(key string, into any) (bool, error) {
	one, found, err := r.opened.Get(treeKind, key)
	if err != nil || !found {
		return false, err
	}
	return true, json.Unmarshal(one.Bytes, into)
}

func (r *root) dropTree(key string) error { return r.opened.Delete(treeKind, key) }

// sentence is what a branch says, as the screen has it.
func sentence(text string) string {
	text = strings.TrimSpace(text)
	first, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return ""
	}
	if word, _, _ := strings.Cut(text, " "); !strings.ContainsAny(strings.TrimRight(word, ".,:"), "/.") { // the name of a file stays as it is
		text = string(unicode.ToUpper(first)) + text[size:]
	}
	if !strings.ContainsRune(".!?…", []rune(text)[len([]rune(text))-1]) {
		text += "."
	}
	return text
}

func plainly(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(sentence(err.Error()))
}

// openTree looks how the project stands. It reads no code. A project that can have no map
// has no tree either.
func (r *root) openTree() {
	b := &r.branches
	b.watching, b.asks = map[chan struct{}]bool{}, map[string]chan string{}
	b.shown.Version = int(time.Now().UnixMilli()) // no page of an earlier start has this one
	if r.mapped == nil {
		return
	}
	_ = r.dropTree(treeWish) // the reply in which it was said was cut off
	if state, err := r.mapped.Tree(); err == nil {
		b.fresh = state.Choice == ""
	}
	r.lookAtTree(nil)
}

// connected lets a changed tree open the engines of the conversations anew.
func (b *branches) connected() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.opened = true
}

// lookAtTree reads how the project stands now, changes what only the windows know, and
// tells them when anything is different.
func (r *root) lookAtTree(change func(*standing)) {
	if r.mapped == nil {
		return
	}
	b := &r.branches
	b.mu.Lock()
	opened := b.opened
	b.mu.Unlock()
	said := false
	fits, _ := r.treeCanBePlanned()
	if fits && opened {
		_, _, err := r.lastSaid()
		said = err == nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.shown
	if change != nil {
		change(&now)
	}
	state, err := r.mapped.Tree()
	if err != nil {
		now.Failure = cmp.Or(now.Failure, "Marshal cannot read how this project is built. "+sentence(err.Error()))
	}
	now.Held, now.Choice = state.Held, state.Choice
	now.CanPlan = err == nil && fits
	now.Said = said && now.CanPlan
	if now.Offer = (architecture.StudyOffer{}); !fits { // there is no code to study
		now.Offer, _ = r.mapped.OfferStudy()
	}
	if state.Held && !state.Studied && state.Choice == startOfTree && now.Offer.Study != "" {
		// Marshal has made it itself and does not ask, but only a study lets the user leave the tree
		now.Offer.Show, now.Offer.Text = false, "Marshal keeps this project as a tree. A study compares its folders with the rules, and then you can also leave the tree."
	}
	if b.stop != nil {
		now.Offer.Show = false
	}
	now.Study, now.Plan, now.Suggestion, now.SuggestionWanted = nil, nil, nil, ""
	if state.Studied {
		if study, err := r.mapped.LastStudy(); err == nil {
			now.Study, now.Saved = &study, !b.fresh
			if p := study.Proposal; now.Choice != p.Choice && now.Choice != p.Leave { // it was chosen before this study, such as the plan of a first tree
				now.Choice = ""
			}
		}
	}
	var first firstWork
	if there, _ := r.keptTree(treeFirst, &first); there && first.Plan != nil {
		now.Plan = first.Plan
	} else if there && first.Starting != nil && state.Held { // Marshal ended while it was made
		now.Plan = &first.Starting.Plan
	} else if !state.Held && state.Choice == "" && b.stop == nil { // also while the next message is to change it: the user reads it until then
		var passed string
		if plan, err := r.mapped.TreePlan(); err == nil {
			if put, _ := r.keptTree(treePassed, &passed); fits || !put || passed != plan.Text {
				now.Plan = &plan
			}
		}
	}
	var g growing
	if there, _ := r.keptTree(treeGrows, &g); there && state.Held {
		now.Suggestion, now.SuggestionWanted = &g.Suggestion, g.Words
	}
	if reflect.DeepEqual(now, b.shown) {
		return
	}
	now.Version = b.shown.Version + 1
	if !reflect.DeepEqual(now.Plan, b.shown.Plan) {
		now.PlanSince = now.Version
	}
	if !reflect.DeepEqual(now.Study, b.shown.Study) || now.Choice != b.shown.Choice {
		now.StudySince = now.Version
	}
	if now.Held != b.shown.Held && b.opened { // the tools of an open engine are those of before
		r.beside.Go(func() {
			if r.conversation.Unprepare() {
				r.prepareNew()
			}
		})
	}
	b.shown = now
	for w := range b.watching {
		nudge(w)
	}
}

// watchTree gives how the project stands at once and after each change, until ctx ends.
func (r *root) watchTree(ctx context.Context) <-chan standing {
	b, moved, out := &r.branches, make(chan struct{}, 1), make(chan standing)
	b.mu.Lock()
	b.watching[moved] = true
	b.mu.Unlock()
	nudge(moved)
	go func() {
		defer close(out)
		defer func() {
			b.mu.Lock()
			delete(b.watching, moved)
			b.mu.Unlock()
		}()
		for {
			select {
			case <-moved:
			case <-ctx.Done():
				return
			}
			select {
			case out <- r.treeNow():
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

func (r *root) treeNow() standing {
	r.branches.mu.Lock()
	defer r.branches.mu.Unlock()
	return r.branches.shown
}

// clicked carries out one click, and Marshal does not end before it is done. version is
// what the window showed, or 0 for a window that is told nothing by itself. A failure is
// told to who clicked; the other window then sees the state as it is.
func (r *root) clicked(version int, do func(ctx context.Context, now standing) error) error {
	b := &r.branches
	if !b.clicks.TryLock() {
		return errors.New("Another click is being carried out. Wait a moment.")
	}
	defer b.clicks.Unlock()
	now := r.treeNow()
	if version != 0 && version != now.Version {
		return errors.New("This changed meanwhile. Look at it again.")
	}
	_, err := delivers(r, func() (struct{}, error) { return struct{}{}, plainly(do(context.WithoutCancel(r.life), now)) })
	r.lookAtTree(func(s *standing) {
		if err == nil {
			s.Failure, s.StaleRun = "", ""
			if b.stop == nil {
				s.Progress = ""
			}
		}
	})
	return err
}

// deferStudy also puts off a plan that cannot be started any more, because code has come.
func (r *root) deferStudy(version int) error {
	return r.clicked(version, func(_ context.Context, now standing) error {
		if now.Plan != nil && !now.Held && !now.CanPlan {
			if err := r.keepTree(treePassed, now.Plan.Text); err != nil {
				return err
			}
		}
		return r.mapped.DeferStudy()
	})
}

// sinceShown is the present version when what a window showed still stands: other things may
// have changed since, and the click counts all the same.
func (r *root) sinceShown(version int, since func(standing) int) int {
	b := &r.branches
	b.mu.Lock()
	defer b.mu.Unlock()
	if version != 0 && version >= since(b.shown) && version < b.shown.Version {
		return b.shown.Version
	}
	return version
}

func planSince(s standing) int  { return s.PlanSince }
func studySince(s standing) int { return s.StudySince }

// studyTree studies the project until it is done, or ctx or stopStudy ends it. The events
// are for a window that follows by itself; the state has them all.
func (r *root) studyTree(ctx context.Context, who architecture.Worker) (<-chan architecture.Event, error) {
	return r.besideTree(ctx, "Study", "The project is studied.", func(ctx context.Context) <-chan architecture.Event {
		return r.mapped.StudyWith(ctx, r.workerNamed(who))
	}, func(architecture.Event) string {
		r.branches.mu.Lock()
		defer r.branches.mu.Unlock()
		r.branches.fresh = true
		return ""
	})
}

// besideTree lets an engine study the project or plan its first tree, one at a time, and shows
// how it goes. done is the line at its end; kept is asked before that, and says when it
// came to nothing after all.
func (r *root) besideTree(ctx context.Context, what, done string, begin func(context.Context) <-chan architecture.Event, kept func(architecture.Event) string) (<-chan architecture.Event, error) {
	b := &r.branches
	ctx, cancel := context.WithCancel(ctx)
	b.mu.Lock()
	if b.stop != nil {
		running := b.runs
		b.mu.Unlock()
		cancel()
		if running == "Study" {
			return nil, errors.New("The project is being studied already.")
		}
		return nil, errors.New("The first tree is being planned already.")
	}
	b.stop, b.runs = cancel, what
	b.mu.Unlock()
	context.AfterFunc(r.life, cancel)
	r.lookAtTree(func(s *standing) { s.Running, s.Progress, s.Failure, s.StaleRun = true, "", "", "" })
	out := make(chan architecture.Event, 64)
	var line atomic.Value
	line.Store("")
	progress, over := paced(time.Second, func() {
		r.lookAtTree(func(s *standing) {
			if s.Running && ctx.Err() == nil {
				s.Progress = line.Load().(string)
			}
		})
	})
	r.beside.Go(func() {
		defer close(out)
		defer cancel()
		defer over() // nothing reads the project after Marshal has closed it
		for e := range r.notedMap(ctx, what, func() <-chan architecture.Event { return begin(ctx) }) {
			ended, failure := false, ""
			switch e.Kind {
			case architecture.KindProgress:
				line.Store(e.Text)
				progress()
			case architecture.KindQuestion:
				q := e.Question
				r.lookAtTree(func(s *standing) { s.Question = &q })
			case architecture.KindWithdrawn:
				r.lookAtTree(func(s *standing) {
					if s.Question != nil && s.Question.ID == e.Question.ID {
						s.Question = nil
					}
				})
			case architecture.KindFinished:
				ended = true
				failure = kept(e)
			case architecture.KindFailed:
				ended = true
				if e.Text = sentence(e.Text); ctx.Err() == nil {
					failure = e.Text
				}
			}
			if ended {
				b.mu.Lock()
				b.stop = nil
				b.mu.Unlock()
				r.lookAtTree(func(s *standing) {
					s.Running, s.Question, s.Failure = false, nil, failure
					s.Progress = "Stopped."
					if failure != "" {
						s.Progress = ""
					} else if e.Kind == architecture.KindFinished {
						s.Progress = done
					}
				})
			}
			select {
			case out <- e:
			case <-ctx.Done():
				select {
				case out <- e: // its end, when there is room
				default:
				}
			}
		}
	})
	return out, nil
}

// paced lets do run at once and then once in each interval at most; the last call counts.
// Each state is a new version, and most clicks count only for the version that was shown. So
// what can be clicked beside a study needs moments in which it stands still. After over, do is
// not run any more.
func paced(each time.Duration, do func()) (call, over func()) {
	var mu sync.Mutex
	var last time.Time
	waits, ended := false, false
	call = func() {
		mu.Lock()
		defer mu.Unlock()
		if waits || ended {
			return
		}
		wait := each - time.Since(last)
		if wait <= 0 {
			last = time.Now()
			do()
			return
		}
		waits = true
		time.AfterFunc(wait, func() {
			mu.Lock()
			defer mu.Unlock()
			if ended {
				return
			}
			waits, last = false, time.Now()
			do()
		})
	}
	over = func() {
		mu.Lock()
		defer mu.Unlock()
		ended = true
	}
	return call, over
}

func (r *root) stopStudy() {
	r.branches.mu.Lock()
	stop := r.branches.stop
	r.branches.mu.Unlock()
	if stop != nil {
		stop()
	}
}

func (r *root) answerStudy(question, choice string) error {
	if err := r.mapped.Answer(question, choice); err != nil {
		return plainly(err)
	}
	r.lookAtTree(func(s *standing) {
		if s.Question != nil && s.Question.ID == question {
			s.Question = nil
		}
	})
	return nil
}

// chooseTree is the click on one of the two buttons of the proposal.
func (r *root) chooseTree(version int, choice string) error {
	return r.clicked(r.sinceShown(version, studySince), func(ctx context.Context, _ standing) error {
		if err := r.commitTree(ctx); err != nil {
			return err
		}
		_, made, err := r.mapped.ChooseTree(ctx, choice)
		return r.commitMade(ctx, made, nil, err)
	})
}

// commitMade puts new files of the tree into a commit, or remembers them until that works.
// failed is why making them did not come to its end.
func (r *root) commitMade(ctx context.Context, made, changed []string, failed error) error {
	if len(made)+len(changed) > 0 {
		if err := r.keepTree(treeCommit, uncommitted{made, changed}); err != nil {
			return errors.New("The new files of the tree are there, but Marshal could not remember them: " + sentence(err.Error()))
		}
	}
	return cmp.Or(failed, r.commitTree(ctx))
}

// commitTree commits what was made for the tree and is in no commit yet: a worker begins
// from the last commit and would not see it.
func (r *root) commitTree(ctx context.Context) error {
	var files uncommitted
	if there, err := r.keptTree(treeCommit, &files); err != nil || !there {
		return err
	}
	err := r.work.CommitTree(ctx, files.Made, files.Changed)
	for range 6 { // an editor or an engine that looks at the status holds Git's lock for a moment
		if err == nil || ctx.Err() != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
		err = r.work.CommitTree(ctx, files.Made, files.Changed)
	}
	if err != nil {
		return errors.New("The new files of the tree are there, but in no commit yet. " + sentence(err.Error()))
	}
	return r.dropTree(treeCommit)
}

// commitLeft commits before an order what could not be committed when it was made. The branch is
// there then, so nobody is asked whether it shall grow, and grow is not called again.
func (r *root) commitLeft(ctx context.Context) error {
	if left, err := r.keptTree(treeCommit, &uncommitted{}); err != nil || !left {
		return err
	}
	_, err := delivers(r, func() (bool, error) { return true, r.commitTree(context.WithoutCancel(ctx)) })
	return err
}

// sendFirst sends the request of a new project once more, now that its tree is there, in
// the conversation where it was said. It does nothing when that was done already. The engine is
// told with it what was made, see withStarted.
func (r *root) sendFirst(m conversation.Message, plan *architecture.TreePlan) error {
	if strings.TrimSpace(m.Text) == "" && len(m.Files) == 0 {
		return nil // a plan that nobody asked for here
	}
	m.Text = strings.TrimSpace("Start this tree.\n\n" + m.Text)
	if plan != nil {
		if err := r.keepTree(treeBegun, begunTree{m.Text, *plan}); err != nil {
			return err
		}
	}
	c, err := r.conversation.Open(m.Conversation)
	if err != nil { // it was deleted meanwhile
		m.Conversation = ""
		out := r.take(context.WithoutCancel(r.life), m)
		r.beside.Go(func() {
			for range out {
			}
		})
		return nil
	}
	waiting, _ := r.waitingIn(m.Conversation)
	if slices.ContainsFunc(c.Turns, func(t conversation.Turn) bool { return t.Text == m.Text }) ||
		slices.ContainsFunc(waiting, func(w conversation.Waiting) bool { return w.Text == m.Text }) {
		return nil
	}
	return r.queue(m)
}

// suggestBranch looks where a feature would grow. father is the part that the user chose,
// and revision the map on which it was chosen; both can be empty.
func (r *root) suggestBranch(ctx context.Context, words, father string, revision int) (architecture.TreeSuggestion, error) {
	words = strings.Join(strings.Fields(words), " ")
	if words == "" {
		return architecture.TreeSuggestion{}, errors.New("Write first what the branch should do.")
	}
	m, err := r.mapped.Map()
	if errors.Is(err, architecture.ErrNoMap) { // a tree that came from another computer
		m, err = r.mapped.FollowTree(ctx)
	}
	if err == nil && revision > 0 && m.Revision != revision {
		err = architecture.ErrPlaceChanged
	}
	if err != nil {
		return architecture.TreeSuggestion{}, plainly(err)
	}
	s, err := r.mapped.SuggestBranch(ctx, words, father)
	return s, plainly(err)
}

// suggest is suggestBranch for the page: the suggestion stays until it is answered.
func (r *root) suggest(version int, words, father string, revision int) error {
	return r.clicked(version, func(ctx context.Context, now standing) error {
		s, err := r.suggestBranch(ctx, cmp.Or(words, now.SuggestionWanted), father, revision)
		if err != nil {
			return err
		}
		return r.keepTree(treeGrows, growing{Words: cmp.Or(words, now.SuggestionWanted), Suggestion: s})
	})
}

func (r *root) dropSuggestion(version int) error {
	return r.clicked(version, func(context.Context, standing) error { return r.dropTree(treeGrows) })
}

// growSuggested is the click on "Grow this branch" on the page.
func (r *root) growSuggested(version int, with work.EngineChoice) error {
	return r.clicked(version, func(ctx context.Context, now standing) error {
		if now.Suggestion == nil || now.Suggestion.Address == "" {
			return errors.New("There is no branch to grow.")
		}
		if err := r.growAndBuild(ctx, now.Suggestion.Address, now.SuggestionWanted, with); err != nil {
			return err
		}
		return r.dropTree(treeGrows)
	})
}

// growAndBuild makes a branch, and gives it to a worker with the words that it was grown for.
func (r *root) growAndBuild(ctx context.Context, address, words string, with work.EngineChoice) error {
	name := work.TitleOf(work.Task{Do: words}) // by its lines: the first can say only where it goes
	first, _, _ := strings.Cut(strings.TrimSpace(words), "\n")
	words = strings.Join(strings.Fields(words), " ")
	does := words
	if name != work.TitleOf(work.Task{Do: first}) {
		does = name
	}
	head, err := r.grow(ctx, address, does)
	if err != nil {
		return err
	}
	if usual := r.usualWorker(""); usual.Engine != "" {
		with = work.EngineChoice{} // Settings say who works
	}
	task := work.Task{Head: head.Address, Reference: head.Reference, Title: words}
	if name != words { // the work has a short name, and the worker gets all of it
		task.Title, task.Do = name, words
	}
	r.beside.Go(func() {
		for e := range r.build(r.untilClosed(r.life), work.BuildOrder{Origin: "architecture", Task: task, Engine: with}) {
			if e.Job != "" {
				r.begun.add(e.Job)
			}
		}
	})
	return nil
}

// grow makes a branch and commits it. One that is there already is taken as it is, so that
// the same click can be tried again.
func (r *root) grow(ctx context.Context, address, does string) (architecture.TreeHead, error) {
	if err := r.commitTree(ctx); err != nil {
		return architecture.TreeHead{}, err
	}
	head, err := r.treeHead(ctx, address, "")
	if !errors.Is(err, architecture.ErrNoBranch) {
		return head, plainly(err)
	}
	made, err := r.mapped.GrowBranch(ctx, architecture.TreeBranch{Address: address, Does: does})
	if err := r.commitMade(ctx, made.Made, made.Changed, plainly(err)); err != nil {
		return architecture.TreeHead{}, err
	}
	if err := r.keepTree(treeGrown+address, true); err != nil { // else its folder stays when its work is declined
		r.note("map", "Marshal could not remember that a branch is new.")
	}
	r.lookAtTree(nil)
	return made.TreeHead, nil
}

// dropBranch takes the folder of a branch away that a click has grown here, after its work was
// declined. Work commits what is gone. One that has more in it than was made for it stays.
func (r *root) dropBranch(ctx context.Context, at work.TreeHead) (gone, changed []string, err error) {
	var grown bool
	if _, err := r.keptTree(treeGrown+at.Head, &grown); err != nil || !grown {
		return nil, nil, err
	}
	gone, changed, err = r.mapped.RemoveBranch(ctx, at.Head)
	r.beside.Go(func() { r.lookAtTree(nil) })
	return gone, changed, plainly(err)
}

// treeHead is architecture's TreeHead, also when the tree has no map yet.
func (r *root) treeHead(ctx context.Context, address, reference string) (architecture.TreeHead, error) {
	head, err := r.mapped.TreeHead(ctx, address, reference)
	if errors.Is(err, architecture.ErrNoMap) {
		if _, err = r.mapped.FollowTree(ctx); err == nil {
			head, err = r.mapped.TreeHead(ctx, address, reference)
		}
	}
	return head, err
}
