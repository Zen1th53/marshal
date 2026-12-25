package terminal

import (
	"context"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What Marshal has to say that belongs to no reply: the card for it, and where that leads.

// askNotices asks what there is to say, at the start and then as it comes.
func (w *window) askNotices() {
	n := w.needs
	switch {
	case n.Says != nil:
		w.stream(func(ctx context.Context) { hear(w, n.Says(ctx), func(s Said) Said { return s }) })
	case n.Told != nil:
		w.stream(func(ctx context.Context) { hear(w, n.Told(ctx), func(s string) Said { return Said{Text: s} }) })
	case n.Notices != nil:
		w.later(func() func() {
			all := n.Notices(w.ctx)
			return func() {
				for _, s := range all {
					w.takeSaid(Said{Text: s})
				}
			}
		})
	}
}

func hear[T any](w *window, told <-chan T, as func(T) Said) {
	if told == nil {
		return
	}
	for one := range told {
		w.post(func() { w.takeSaid(as(one)) })
	}
}

// takeSaid puts one behind the others, or in the place of the one with its ID. The first one
// stays on the card while others come behind it.
func (w *window) takeSaid(s Said) {
	at := -1
	if s.ID != "" {
		at = slices.IndexFunc(w.notices, func(o Said) bool { return o.ID == s.ID })
	}
	switch gone := s.Gone || strings.TrimSpace(s.Text) == ""; {
	case gone:
		delete(w.putAway, s.ID)
		if at < 0 {
			return
		}
		w.notices = slices.Delete(w.notices, at, at+1)
	case at >= 0:
		if w.notices[at] == s {
			return
		}
		w.notices[at] = s
	case w.putAway[s.ID]:
		return
	default:
		w.notices = append(w.notices, s)
		at = len(w.notices) - 1
	}
	if at == 0 {
		w.moved = w.now() // another card is there now, or none
	}
}

func (w *window) saidNote(all []Said) *note {
	s := all[0]
	n := &note{entry: screen.Entry{Kind: screen.Question, Title: "Good to know", Text: s.Text, More: s.More}}
	if len(all) > 1 {
		n.entry.Title += " · 1 of " + numbered("", len(all))
	}
	if label, open := w.leadsTo(s); open != nil {
		n.button(label, open)
	}
	n.button("All right", func() {
		if w.notices = w.notices[1:]; s.ID != "" {
			w.putAway[s.ID] = true
			if w.needs.PutAway != nil {
				w.later(func() func() { w.needs.PutAway(w.ctx, s.ID); return func() {} })
			}
		}
	})
	return n
}

// leadsTo is the click that opens what a card is about, nil when there is no such page here.
func (w *window) leadsTo(s Said) (string, func()) {
	closed := func() { w.page = nil }
	switch {
	case s.Opens == SaidSettings && w.needs.Settings.List != nil:
		return "Open the settings", w.openSettings
	case s.Opens == SaidBranch && w.needs.Work.Branches != nil:
		if s.Which == "" {
			return "Look at the branches", w.openBranches
		}
		return "Look at it", func() { w.openBranch(s.Which, closed) }
	}
	return "", nil
}

// openBranch shows a branch that no worker here made. When it was taken in before, its work is
// opened instead, with all that can be done with it.
func (w *window) openBranch(name string, back func()) {
	n := w.needs.Work
	var branch *Branch
	var diff *Diff
	var p *page
	read, open := false, -1
	// taken opens the work that was made of the branch, if there is one.
	taken := func() func() {
		if n.Runs == nil {
			return nil
		}
		all, _ := w.runs()
		at := slices.IndexFunc(all, func(r Run) bool { return r.Branch == name && !r.GoneOn })
		if at < 0 {
			return nil
		}
		return func() {
			if w.page == p {
				w.openRun(all[at].ID, back)
			}
		}
	}
	bring := func() {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			if err := n.Bring(w.ctx, name); err != nil {
				return nil, err
			}
			show := taken()
			return func() {
				w.askResults()
				w.notice = "The branch " + name + " stands among the finished work now."
				if show != nil {
					show()
				}
			}, nil
		})
	}
	p = w.openSheet(&sheet{title: "Work on a branch", wide: true, back: back, rows: func(width int) []row {
		if !read {
			return nil
		}
		rows := words(name, screen.Normal, 0, width)
		if branch == nil {
			return append(rows, words("This branch is not there any more, or you have all of its work.", screen.Quiet, 0, width)...)
		}
		rows = append(rows, words(branch.Title, screen.Normal, 0, width)...)
		rows = append(rows, words(strings.TrimSpace(count(branch.Ahead, "commit", "commits")+"  "+w.clock(branch.At)), screen.Quiet, 0, width)...)
		if n.Bring != nil {
			rows = append(rows, gap(), push("Take it in", bring))
			rows = append(rows, words("It stands among the finished work then, to be tested and merged. Nothing is merged by this, and the branch stays as it is.", screen.Quiet, 0, width)...)
		}
		if diff != nil {
			rows = append(append(rows, gap()), w.fileRows(diff.Files, &open, width)...)
		}
		return rows
	}})
	w.load(p, "", func() (func(), error) {
		if show := taken(); show != nil {
			return show, nil
		}
		all, err := n.Branches(w.ctx)
		at := slices.IndexFunc(all, func(b Branch) bool { return b.Name == name })
		if at < 0 {
			return func() { read = err == nil }, err
		}
		var got *Diff
		if err = nil; n.BranchChanges != nil {
			var d Diff
			if d, err = n.BranchChanges(w.ctx, name); err == nil {
				got = &d
			}
		}
		return func() { branch, diff, read = &all[at], got, true }, err
	})
}
