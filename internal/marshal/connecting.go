package marshal

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/work"
)

// What a finished worker still needs from the user before its work can be merged: whether its
// branch is to be connected to the files outside it, its place when that has changed, and the
// name that Git puts on the first commit of a folder.

// connectionOf is what a window shows about the connection that a worker asked for, with an ID
// that is another one for each version of the work, and whether an engine writes it now. The rest
// is empty when nobody asked, and while it is being written. connects is from before the runs were
// read: a run from before the end of its connection must not look like a connected one.
func connectionOf(k work.Run, connects map[string]bool) (id, text string, writes bool) {
	writes = connects[k.ID]
	if writes || k.Connection == nil && !k.CanUndoJoin {
		return "", "", writes
	}
	return "join-" + k.Decision, strings.Join(k.Join, "\n"), false
}

// alsoNeeds adds to what is said of finished work the changes that its worker asks for in the files
// of another branch. Mostly no connection makes them, so the user has to know before the work is accepted.
func (r *root) alsoNeeds(k work.Run) work.Run {
	if k.State != work.RunFinished || k.Task.Head == "" || k.Newer != "" || r.mapped == nil {
		return k
	}
	state, err := r.mapped.Tree()
	if err != nil || !state.Held {
		return k
	}
	own := path.Join(state.Folder, k.Task.Head)
	var made []string // the connection did change these, and its own sentence says so
	if c := k.Connected; c != nil && c.Failed == "" {
		made = append(slices.Clone(c.Also), c.Allowed...)
	}
	var files []string
	for line := range strings.Lines(k.Report) {
		request, ok := strings.CutPrefix(strings.TrimSpace(line), "Join:")
		file, change, _ := strings.Cut(strings.TrimSpace(request), " ")
		file = strings.Trim(file, "`:")
		if ok && strings.TrimSpace(change) != "" && path.Ext(file) != "" && fs.ValidPath(file) && !slices.Contains(files, file) && !slices.Contains(made, file) &&
			path.Dir(file) != path.Dir(own) && !strings.HasPrefix(file, own+"/") && !r.namesFirstCard(own, file) {
			files = append(files, file)
		}
	}
	if len(files) > 0 {
		otherwise := "a part of this work may do nothing"
		if k.Connected == nil && k.Builds != nil && k.Builds.State == work.CheckFailed {
			otherwise = "the project does not build with this work"
		}
		k.Why = strings.TrimSpace(k.Why + " The worker also asks for a change in " + strings.Join(files, " and ") + ", which belongs to another branch. Marshal does not make it by itself: order it too, or " + otherwise + ". What is to change stands at the end of the report.")
	}
	return k
}

// namesFirstCard says whether file is the card above a father without a card. Connecting the branch
// gives the father its first one, and names it there.
func (r *root) namesFirstCard(own, file string) bool {
	father := path.Dir(own)
	if father == "." || file != path.Join(path.Dir(father), "node.json") {
		return false
	}
	_, err := os.Stat(filepath.Join(r.opened.Folder, filepath.FromSlash(father), "node.json"))
	return errors.Is(err, fs.ErrNotExist)
}

// connects are the runs whose connection is being written.
func (r *root) connects() map[string]bool {
	runs := map[string]bool{}
	for _, j := range r.work.Jobs() {
		if j.What == "join" {
			runs[j.Run] = true
		}
	}
	return runs
}

// joinBranch is the click on what a worker asks to have connected outside its branch. The
// window sends back the version and the ID that it showed.
func (r *root) joinBranch(run, decision, shown string, connect bool) error {
	if shown != "join-"+decision {
		return errors.New("This changed meanwhile. Look at it again.")
	}
	if !connect {
		return r.work.AnswerJoin(run, decision, false)
	}
	begins := newBeginning()
	r.beside.Go(func() { r.connect(run, decision, begins) })
	return begins.wait()
}

// connect lets an engine write the connection. It is a job of its own, which does not end with
// a page, and both windows are told how it ended.
func (r *root) connect(run, decision string, begins *beginning) {
	title := r.titleOf(run)
	what := "The branch" + named(title)
	r.joining.Store(run, true)
	defer r.joining.Delete(run)
	began := false
	for e := range r.job("build", "Connection", "Connection"+named(title), func() <-chan work.Event {
		return r.work.JoinTreeAt(ofRun(r.untilClosed(r.life), run), run, decision)
	}) {
		if e.Job != "" {
			if !began { // a click on an earlier version begins nothing, and what was said stays true
				began = true
				r.sayOfRun(run, "")
			}
			r.begun.add(e.Job)
		}
		heard := begins.hears(e)
		switch {
		case e.Closed || e.Job == "" && heard:
		case e.Kind == work.Failed:
			r.sayOfRun(run, what+" was not connected. "+sentence(e.Text))
		case e.Job == "":
		case e.Kind == work.Finished && !e.Stopped:
			r.sayConnected(run)
		}
	}
}

func (r *root) sayConnected(run string) {
	r.sayOfRun(run, connectedNews(r.savedRun(run)))
}

func connectedNews(k work.Run) string {
	if len(k.Breaks) > 0 {
		return "The connection of" + named(k.Task.Title) + " still breaks a rule of the tree. Choose on its card."
	}
	if k.Connected != nil && k.Connected.Built == work.CheckFailed {
		return "The branch" + named(k.Task.Title) + " is connected, but the project does not build with it. Read on its card what broke before you choose."
	}
	if k.Connected != nil && k.Connected.Again {
		return "The branch" + named(k.Task.Title) + " was connected again, because " + k.Into + " had changed. Nothing of it is merged yet: look at the changes, then accept the work once more."
	}
	return "The branch" + named(k.Task.Title) + " is connected. Look at the changes, then accept the work."
}

// connectedAgain tells how a connection goes on that the work branch writes again by itself,
// because an Accept found that it no longer fits. A click on Connect tells of its own.
func (r *root) connectedAgain(h work.Happening) {
	if _, clicked := r.joining.Load(h.Run); clicked || h.Run == "" {
		return
	}
	why, failed := strings.CutPrefix(h.Text, "failed: ")
	switch {
	case h.Text != "started" && r.before.textOf("run/"+h.Run) != "": // a click has just told it
	case failed:
		r.sayOfRun(h.Run, "The branch"+named(h.Title)+" was not connected. "+sentence(why))
	case h.Text == "finished":
		r.beside.Go(func() { r.sayConnected(h.Run) }) // it reads the runs, and Happened must not wait
	default:
		r.sayOfRun(h.Run, "")
	}
}

// choosePart is the click on a part of the map for a run whose place has changed, in the version
// that the window showed.
func (r *root) choosePart(ctx context.Context, run, shown, part string) error {
	m, err := r.mapped.Map()
	if err != nil {
		return plainly(err)
	}
	at, err := r.resolvePlace(ctx, architecture.Selection{Kind: "part", ID: part, Revision: m.Revision, Digest: m.Digest}, "")
	if err != nil {
		return plainly(err)
	}
	if !r.isPlaceOf(run, at) {
		return errors.New("The work was made in another place. Choose that one.")
	}
	return r.placeAgain(ctx, shownRun{run, shown}, at.Reference)
}

// isPlaceOf says whether the work of a run was made in this place, or was ordered with it: a
// branch that was grown for the work is not on the map before the work is accepted.
func (r *root) isPlaceOf(run string, at architecture.Pointed) bool {
	t := r.savedRun(run).Task
	was, known := r.chosenAs(t.Reference)
	return slices.ContainsFunc(at.Branches, func(b string) bool {
		return b == t.Head || known && slices.Contains(was.Branches, b) ||
			!known && (b == "." || strings.HasPrefix(t.Head, b+"/")) // an engine named it, so it is a branch above
	})
}

// shownRun is a run in the version that a window showed beside a click.
type shownRun struct{ run, decision string }

// placeAgain gives a run the place that was chosen for it.
func (r *root) placeAgain(ctx context.Context, of shownRun, reference string) error {
	now, err := r.work.ChoosePlace(asksNobody(ctx), of.run, of.decision, reference)
	if err != nil {
		return err
	}
	r.places.moved(of.decision, now)
	r.placeSettled(of.run)
	r.sayOfRun(of.run, "The place of"+named(r.titleOf(of.run))+" is chosen again. Accept the work now.")
	return nil
}

// sayOfRun tells what is to be done next with the work of a run. It takes the place of what was
// said of it before, and an empty text takes that back.
func (r *root) sayOfRun(run, text string) {
	id := "run/" + run
	if r.before.isAway(id) || text == "" && r.before.textOf(id) != "" { // each is news, also after the user has closed the one before
		r.before.say(notice{id: id})
	}
	if text != "" {
		r.before.say(notice{id: id, text: text})
	}
}

// undoJoin is the click on "Choose again".
func (r *root) undoJoin(run, decision string) error {
	err := r.work.UndoJoin(run, decision)
	if err == nil {
		r.sayOfRun(run, "")
	}
	return err
}

// placeSettled takes the warning about the place of a run away.
func (r *root) placeSettled(run string) {
	r.lookAtTree(func(s *standing) {
		if s.StaleRun == run {
			s.Failure, s.StaleRun = "", ""
		}
	})
}

// newPlaces are the versions of works that became other ones only because the user chose their
// place again. An Accept that was on the screen then still counts.
type newPlaces struct {
	mu  sync.Mutex
	now map[string]string // by the version that was on the screen
}

func (p *newPlaces) moved(shown, now string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.now == nil {
		p.now = map[string]string{}
	}
	for before, to := range p.now {
		if to == shown {
			p.now[before] = now
		}
	}
	p.now[shown] = now
}

func (p *newPlaces) of(shown string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cmp.Or(p.now[shown], shown)
}

// nameForGit is one that the terminal window offers with a button, beside its two fields.
// The label shows all of it, and nothing is taken without the click.
type nameForGit struct{ id, name, email string }

func (n nameForGit) label() string { return n.name + " <" + n.email + ">" }

// namesForGit are the name of the user's account on this computer and that of the project.
// The addresses reach nobody.
func (r *root) namesForGit() []nameForGit {
	var all []nameForGit
	add := func(id, name, short string) {
		name = strings.TrimSpace(strings.NewReplacer("<", "", ">", "", "\n", " ", "\r", " ").Replace(name))
		short = strings.Map(func(c rune) rune {
			if c == '-' || c == '_' || c == '.' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' {
				return c
			}
			return -1
		}, short)
		if name != "" && short != "" {
			all = append(all, nameForGit{id, name, short + "@localhost"})
		}
	}
	if me, err := user.Current(); err == nil {
		name, _, _ := strings.Cut(me.Name, ",") // some systems put an office behind it
		if strings.TrimSpace(name) == "" {
			name = me.Username
		}
		add("account", name, me.Username)
	}
	add("project", r.opened.Name, r.opened.Name)
	return all
}

func (r *root) prepareAs(ctx context.Context, id string) error {
	for _, n := range r.namesForGit() {
		if n.id == id {
			return r.work.PrepareAs(ctx, n.name, n.email)
		}
	}
	return errors.New("This name is not offered any more. Open the page again.")
}
