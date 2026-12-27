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

// connectionOf is what a window shows about the connection that a worker asked for, with an ID
// that is another one for each version of the work, and whether the user has chosen already and
// can choose again. It is empty when nobody asked, and while an engine writes the connection.
func (r *root) connectionOf(k work.Run) (id, text string, chosen bool) {
	if k.Connection == nil && !k.CanUndoJoin || r.connects(k.ID) {
		return "", "", false
	}
	return "join-" + k.Decision, strings.Join(k.Join, "\n"), k.CanUndoJoin
}

func (r *root) connects(run string) bool {
	for _, j := range r.work.Jobs() {
		if j.What == "join" && j.Run == run {
			return true
		}
	}
	return false
}

// asShown is a run, when it is still the version that a window showed.
func (r *root) asShown(run, decision string) (work.Run, error) {
	k := r.savedRun(run)
	if decision == "" || r.versions.of(k.Decision) != decision {
		return work.Run{}, errors.New("This changed meanwhile. Look at it again.")
	}
	return k, nil
}

// joinBranch is the click on what a worker asks to have connected outside its branch. The
// window sends back the version and the ID that it showed.
func (r *root) joinBranch(run, decision, shown string, connect bool) error {
	k, err := r.asShown(run, decision)
	if err != nil {
		return err
	}
	if k.Connection == nil || shown != "join-"+decision {
		return errors.New("This changed meanwhile. Look at it again.")
	}
	if !connect {
		return r.work.AnswerJoin(run, false)
	}
	first := make(chan work.Event, 1)
	r.beside.Go(func() { r.connect(k, first) })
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
func (r *root) connect(k work.Run, first chan<- work.Event) {
	title := k.Task.Title
	what := "The branch" + named(title)
	for e := range noted(r, "build", "Connection", "Connection"+named(title), r.work.JoinTreeAt(ofRun(r.untilClosed(r.life), k.ID), k.ID, k.Decision), endOfWork) {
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

// undoJoin takes the choice about the connection back, before the work is accepted.
func (r *root) undoJoin(run, decision string) error {
	k, err := r.asShown(run, decision)
	if err != nil {
		return err
	}
	if _, _, chosen := r.connectionOf(k); !chosen {
		return errors.New("There is no choice to take back.")
	}
	return r.work.UndoJoin(run)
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
	before := r.savedRun(run)
	if err := r.work.ChoosePlace(asksNobody(ctx), run, reference); err != nil {
		return err
	}
	// The user has just chosen it, and both windows say that the work can be accepted now.
	r.versions.keep(before, r.savedRun(run))
	r.branches.mu.Lock()
	if r.branches.stale == run {
		r.branches.stale = ""
	}
	r.branches.mu.Unlock()
	r.lookAtTree(func(s *standing) { s.Failure, s.Stale = "", false })
	r.before.tell("The place of" + named(r.titleOf(run)) + " is chosen again. Accept the work now.")
	return nil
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
