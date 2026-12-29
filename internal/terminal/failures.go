package terminal

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What one click can do where something failed: sign in at the reply that needs it, wait
// for a limit or go on with another engine, and tell Git who the user is.

// engineTitle is the name of an engine, also of one that cannot be chosen now; "" when it
// is not known.
func (w *window) engineTitle(id string) string {
	if e := w.engine(id); e.Name != "" {
		return e.Name
	}
	for _, s := range w.states {
		if s.ID == id {
			return s.Name
		}
	}
	return ""
}

// signInHere signs in for the failure with that key. Afterwards the message can be
// written again by a click.
func (w *window) signInHere(key int) {
	k := w.at
	at, ok := k.holds(key).signIns[key]
	if !ok {
		return
	}
	next, back := "Back to the conversation", w.closePage
	if asked, _ := k.reply(key); k == w.main && asked != nil && strings.TrimSpace(asked.Text) != "" {
		text := asked.Text
		next, back = "Write your message again", func() { w.again(text) }
	}
	w.openSignIn(at.Engine, w.engineTitle(at.Engine), w.closePage, next, back, func() <-chan StepLine { return w.needs.SignInAt(w.ctx, at) })
}

// afterLimit is how much later than the end of a limit work goes on.
const afterLimit = 5 * time.Second

// limitRows offers ways to resume after a limit or the loss of an account.
func (w *window) limitRows(r Run, width int) []row {
	n, l := w.needs.Work, r.Limit
	if l == nil && !r.AccountGone || r.State != RunFailed && r.State != RunStopped || r.GoneOn || r.takenUp {
		return nil
	}
	if r.AccountGone {
		rows := words(cmp.Or(r.Why, "The chosen account is no longer available."), screen.Wrong, 0, width)
		if r.Branch == "" {
			return rows
		}
		return w.otherAccounts(rows, r, r.Engine)
	}
	name := w.engineTitle(l.Engine)
	free := !l.Until.IsZero() && !l.Until.After(w.now())
	is := "is"
	if free {
		is = "was"
	}
	said := "A limit " + is + " used up."
	if name != "" {
		said = "A limit of " + name + " " + is + " used up."
	}
	if l.Model {
		said += " It is that of this model only, so another model of the same engine can go on, too."
	}
	switch {
	case l.Until.IsZero():
		said += " It is not known when it is free again."
	case !free:
		said += " It is free again at " + w.clock(l.Until) + "."
	}
	rows := words(said, screen.Wrong, 0, width)
	if r.Branch == "" {
		return rows // there is nothing to go on from
	}
	if n.GoOnAt != nil && !l.Until.IsZero() {
		label := "Wait until " + w.clock(l.Until) + ", then go on"
		if free {
			label = "The limit is free again: go on"
		}
		if with := inWords(w.runWith(r)...); with != "" {
			label += " with " + with
		}
		at := l.Until.Add(afterLimit)
		rows = append(rows, push(label, func() {
			j := job{what: "build", id: r.ID, title: "Build: " + r.name()}
			j.worker(r)
			w.beginJob(j, "Go on from what is done: "+r.name(), nil,
				func(ctx context.Context) <-chan Event { return n.GoOnAt(ctx, r.ID, at) })
		}))
	}
	return w.otherAccounts(rows, r, l.Engine)
}

// otherAccounts offers a new account or a different engine for the same work.
func (w *window) otherAccounts(rows []row, r Run, engine string) []row {
	n := w.needs.Work
	for _, a := range r.accounts {
		label := "Go on with " + cmp.Or(inWords(w.runWith(r)...), "the same engine") + ", account " + oneLine(a.Name)
		if r.Mode.Name != "" {
			label += between + r.Mode.Name
		}
		rows = append(rows, push(label, func() {
			j := job{what: "build", id: r.ID, title: "Build: " + r.name()}
			j.worker(r)
			w.beginJob(j, "Go on from what is done: "+r.name(), nil,
				func(ctx context.Context) <-chan Event { return n.GoOnWith(ctx, r.ID, a.ID) })
		}))
	}
	if n.GoOn == nil {
		return rows
	}
	for _, e := range w.engines {
		if e.ID == engine {
			continue
		}
		c := w.whole(Choice{EngineID: e.ID})
		mode := e.permission(e.WorkPermission)
		c.Permission = mode.ID
		label := "Go on with " + cmp.Or(w.nameOf(c), e.Name)
		if mode.Name != "" {
			label += between + mode.Name
		}
		rows = append(rows, push(label, func() {
			w.startJob(job{what: "build", id: r.ID, title: "Build: " + r.name()}, "Go on from what is done: "+r.name(), nil, &pick{choice: c, touched: true},
				func(ctx context.Context, c Choice) <-chan Event { return n.GoOn(ctx, r.ID, c) })
		}))
	}
	return rows
}

// runWith is what a run was given to.
func (w *window) runWith(r Run) []string {
	engine, model := w.named(r.Engine, r.Model)
	return []string{engine, model, r.Effort}
}

// openGitName asks for the name and the email that commits get.
func (w *window) openGitName() {
	text := &editor.Text{}
	var p *page
	save := func() {
		name, email, _ := strings.Cut(strings.TrimSpace(text.String()), "\n")
		name, email = oneLine(name), oneLine(email)
		if name == "" || email == "" {
			w.notice = "Write your name, and your email in the line under it."
			return
		}
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			err := w.needs.Install.SaveGitName(w.ctx, name, email)
			return func() {
				if err != nil {
					return
				}
				w.notice = "Git knows your name now."
				w.askFirstUse()
				if w.page == p {
					w.openChecks()
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Your name in Git", wide: true, back: w.openChecks, field: text, label: "Your name, and in the next line your email",
		enter: func() { text.Insert("\n") },
		rows: func(width int) []row {
			return append(words("It stands in the commits of this project, for everybody who gets them.", screen.Quiet, 0, width), push("Save it", save))
		}})
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }
