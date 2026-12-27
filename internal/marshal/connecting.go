package marshal

import (
	"context"
	"errors"
	"os/user"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/work"
)

// What a finished worker still needs from the user before its work can be merged: whether its
// branch is to be connected to the files outside it, its place when that has changed, and the
// name that Git puts on the first commit of a folder.

// connectionOf is what a window shows about the connection that a worker asked for, and an ID
// that is another one after each choice. It is empty when there is nothing to choose, and
// while an engine writes the connection.
func (r *root) connectionOf(k work.Run) (id, text string) {
	asked := strings.Join(k.Join, "\n")
	switch {
	case k.Connection != nil:
		text = asked
	case k.CanUndoJoin && !r.connects(k.ID):
		text = "You have chosen already. You can choose again:\n" + asked
	default:
		return "", ""
	}
	return "join-" + k.Decision, text
}

func (r *root) connects(run string) bool {
	for _, j := range r.work.Jobs() {
		if j.What == "join" && j.Run == run {
			return true
		}
	}
	return false
}

// joinBranch is the click on what a worker asks to have connected outside its branch. shown is
// the ID with which the window showed it. An earlier choice is taken back first.
func (r *root) joinBranch(run, shown string, connect bool) error {
	k := r.savedRun(run)
	if id, _ := r.connectionOf(k); id == "" || id != shown {
		return errors.New("This changed meanwhile. Look at it again.")
	}
	if k.Connection == nil {
		if err := r.work.UndoJoin(run); err != nil {
			return err
		}
	}
	if !connect {
		return r.work.AnswerJoin(run, false)
	}
	first := make(chan work.Event, 1)
	r.beside.Go(func() { r.connect(run, k.Task.Title, first) })
	select {
	case e := <-first:
		if e.Kind == work.Failed && e.Job == "" { // it did not begin
			return errors.New(e.Text)
		}
	case <-time.After(time.Second): // the engine is being opened
	}
	return nil
}

// connect lets an engine write the connection. It is a job of its own, which does not end with
// a page, and both windows are told how it ended.
func (r *root) connect(run, title string, first chan<- work.Event) {
	what := "The branch" + named(title)
	for e := range noted(r, "build", "Connection", "Connection"+named(title), r.work.JoinTree(ofRun(r.untilClosed(r.life), run), run), endOfWork) {
		if e.Job != "" {
			r.begun.add(e.Job)
		}
		select {
		case first <- e:
		default:
		}
		switch {
		case e.Job == "" || e.Closed:
		case e.Kind == work.Failed:
			r.before.tell(what + " was not connected. " + sentence(e.Text))
		case e.Kind == work.Finished && !e.Stopped:
			r.before.tell(what + " is connected. Look at the changes, then accept the work.")
		}
	}
}

// choosePart is the click on a part of the map for a run whose place has changed.
func (r *root) choosePart(ctx context.Context, run, part string) error {
	m, err := r.mapped.Map()
	if err != nil {
		return plainly(err)
	}
	at, err := r.mapped.ResolvePlace(ctx, architecture.Selection{Kind: "part", ID: part, Revision: m.Revision, Digest: m.Digest}, "")
	if err != nil {
		return plainly(err)
	}
	return r.placeAgain(ctx, run, at.Reference)
}

// placeAgain gives a run the place that was chosen for it.
func (r *root) placeAgain(ctx context.Context, run, reference string) error {
	if err := r.sees(run, func() error { return r.work.ChoosePlace(asksNobody(ctx), run, reference) }); err != nil {
		return err
	}
	r.branches.mu.Lock()
	if r.branches.stale == run {
		r.branches.stale = ""
	}
	r.branches.mu.Unlock()
	r.lookAtTree(func(s *standing) { s.Failure, s.Stale = "", false })
	r.before.tell("The place of" + named(r.titleOf(run)) + " is chosen again. Accept the work now.")
	return nil
}

// nameless says that Git does not know whose commits it makes.
func (r *root) nameless(ctx context.Context) bool {
	who := r.work.Identity(ctx)
	return who.Name == "" || who.Email == ""
}

// nameForGit is one that the terminal window offers with a button, as it has no fields there.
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
