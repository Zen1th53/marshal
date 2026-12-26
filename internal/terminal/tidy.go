package terminal

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The project's tests on the user's own branch, what ended work has left on the disk,
// and branches that no worker made.

// checkJob runs the tests on the work of a run, or on the user's branch when run is "".
func (w *window) checkJob(run, name string) {
	title := "Tests"
	if name != "" {
		title += ": " + name
	}
	w.beginJob(job{what: "check", run: run, title: title}, title, nil,
		func(ctx context.Context) <-chan Event { return w.needs.Work.Check(ctx, run) })
}

func (w *window) openTests() {
	n := w.needs.Work
	var last *TestRun
	command, read, known := "", false, false
	p := w.openSheet(&sheet{title: "The tests of the project", wide: true, back: w.openFunctions, rows: func(width int) []row {
		if !read {
			return nil
		}
		rows := words("They run in a copy of your branch, as it is committed.", screen.Quiet, 0, width)
		if n.CheckCommand != nil && command == "" {
			rows = append(rows, words("It is not known how the tests of this project are run. The settings have a place for the command.", screen.Wrong, 0, width)...)
		} else {
			if command != "" {
				rows = append(rows, words("What is run: "+command, screen.Normal, 0, width)...)
			}
			rows = append(rows, push("Run the tests now", func() { w.checkJob("", "") }))
		}
		if last == nil && !known {
			return rows // the page says already that it could not be read
		}
		if last == nil {
			return append(append(rows, gap()), words("They were not run yet.", screen.Quiet, 0, width)...)
		}
		return append(rows, testRows(last, w.clock, width)...)
	}})
	w.load(p, "", func() (func(), error) {
		run := ""
		if n.CheckCommand != nil {
			run = strings.TrimSpace(n.CheckCommand())
		}
		var got *TestRun
		var err error
		if n.LastCheck != nil {
			got, err = n.LastCheck()
		}
		return func() { command, last, read, known = run, got, true, err == nil }, err
	})
}

// openLeftovers lists what ended work still has on the disk. Folders go by one click; a
// branch whose work is nowhere else goes only after a click of its own.
func (w *window) openLeftovers() {
	n := w.needs.Work
	var all []Leftover
	var done *Removed
	read := false
	var p *page
	load := func(change func(context.Context) (Removed, error)) {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			var gone *Removed
			var failed error
			if change != nil {
				one, err := change(w.ctx)
				gone, failed = &one, err // a part may be gone all the same
			}
			got, err := n.Leftovers(w.ctx)
			listed := err == nil || len(got) > 0
			if failed != nil {
				err = failed
			}
			return func() {
				done = gone
				if listed {
					all, read = got, true
				}
			}, err
		})
	}
	remove := func(these []Leftover, branches, lose bool) func() {
		var ids []string
		for _, l := range these {
			ids = append(ids, l.ID)
		}
		return func() {
			load(func(ctx context.Context) (Removed, error) { return n.RemoveLeftovers(ctx, ids, branches, lose) })
		}
	}
	var losing *Leftover // its work would be lost
	open := ""
	p = w.openSheet(&sheet{title: "What old work has left", wide: true, back: w.openFunctions, rows: func(width int) []row {
		if !read {
			return nil
		}
		if l := losing; l != nil {
			return append(words("The work of “"+l.name()+"” is in no other branch. Without the branch "+l.Branch+" it is lost for good.", screen.Wrong, 0, width),
				push("Keep it", func() { losing = nil; w.moved = w.now() }),
				push("Yes, remove the branch and lose the work", func() { losing = nil; remove([]Leftover{*l}, true, true)() }))
		}
		var rows []row
		if done != nil {
			said := count(done.Folders, "folder", "folders") + " and " + count(done.Branches, "branch", "branches") + " removed"
			if s := size(done.Freed); s != "" {
				said += ", " + s + " are free again"
			}
			rows = append(rows, words(said+".", screen.Fine, 0, width)...)
			for _, k := range done.Kept {
				rows = append(rows, words(k, screen.Normal, 2, width)...)
			}
			rows = append(rows, gap())
		}
		if len(all) == 0 {
			return append(rows, words("Nothing is left of what was built in this Marshal.", screen.Quiet, 0, width)...)
		}
		var folders, merged []Leftover
		bytes := int64(0)
		for _, l := range all {
			if l.Older {
				continue // shown, and left alone
			}
			if l.Folder {
				folders = append(folders, l)
				bytes += l.Size
			}
			if l.Branch != "" && !l.Commits {
				merged = append(merged, l)
			}
		}
		if n.RemoveLeftovers != nil {
			if len(folders) > 0 {
				rows = append(rows, words("The folders can go at any time: the work itself is in the branches.", screen.Quiet, 0, width)...)
				rows = append(rows, push(strings.TrimSuffix("Remove "+count(len(folders), "folder", "folders")+", "+size(bytes), ", "), remove(folders, false, false)))
			}
			if len(merged) > 0 {
				rows = append(rows, push("Remove "+count(len(merged), "branch", "branches")+" whose work you have", remove(merged, true, false)))
			}
			if len(rows) > 0 {
				rows = append(rows, gap())
			}
		}
		for _, l := range all {
			rows = append(rows, item(l.name(), size(l.Size), func() {
				if w.moved = w.now(); open == l.ID {
					open = ""
				} else {
					open = l.ID
				}
			}))
			rows = append(rows, words(l.about(w), screen.Quiet, 2, width)...)
			if l.Older {
				if open == l.ID {
					rows = append(rows, words(l.Branch, screen.Quiet, 2, width)...)
				}
				continue
			}
			if open != l.ID || n.RemoveLeftovers == nil {
				continue
			}
			rows = append(rows, words(l.Branch, screen.Quiet, 2, width)...)
			add := func(label string, do func()) {
				r := push(label, do)
				r.Indent = 2
				rows = append(rows, r)
			}
			if l.Folder {
				add("Remove the folder", remove([]Leftover{l}, false, false))
			}
			switch {
			case l.Branch == "":
			case l.Commits:
				add("Remove the branch, too", func() { losing = &l; w.moved = w.now() })
			default:
				add("Remove the branch, too", remove([]Leftover{l}, true, false))
			}
		}
		return rows
	}})
	load(nil)
}

func (l Leftover) name() string {
	if name := oneLine(l.Title); name != "" {
		return name
	}
	return "A folder of no work that is known"
}

func (l Leftover) about(w *window) string {
	var parts []string
	if l.State != "" {
		parts = append(parts, strings.TrimSpace(runWords[l.State]+"  "+w.clock(l.Ended)))
	}
	if l.Folder {
		parts = append(parts, "has its folder")
	}
	if l.Older {
		parts = append(parts, "belongs to the earlier Marshal, so it stays as it is")
	}
	switch {
	case l.Branch == "":
	case l.Merged:
		parts = append(parts, "you have the work of its branch")
	case l.Commits:
		parts = append(parts, "its work is only in its branch")
	case !l.Older: // that one is not told whether its branch is needed
		parts = append(parts, "nothing would be lost with its branch")
	}
	return strings.Join(parts, between)
}

// openBranches lists the branches that no worker here made. A click takes one in as
// finished work, which can be looked at, reviewed, tested and merged like any other.
func (w *window) openBranches() {
	n := w.needs.Work
	var all []Branch
	read, held := false, ""
	var p *page
	var list func()
	bring := func(b Branch) func() {
		if n.Bring == nil {
			return nil
		}
		return func() {
			if p.waiting {
				return
			}
			w.load(p, "", func() (func(), error) {
				err := n.Bring(w.ctx, b.Name)
				return func() {
					if err != nil {
						return
					}
					w.askResults()
					w.notice = "The branch " + b.Name + " stands among the finished work now."
					if w.page == p && n.Runs != nil {
						w.openRuns("All workers", nil)
					}
				}, err
			})
		}
	}
	p = w.openSheet(&sheet{title: "Take in a branch", wide: true, back: w.openFunctions, rows: func(width int) []row {
		if !read {
			return nil
		}
		rows := heldRows(held, list, width)
		if len(all) == 0 {
			if held == "" {
				rows = words("There is no other branch with work of its own.", screen.Quiet, 0, width)
			}
			return rows
		}
		does, click := "A click puts a branch among the finished work, to be looked at, tested and merged. The branch itself stays as it is.", bring
		if n.BranchChanges != nil {
			does = "A click shows what a branch has changed. There it can be put among the finished work, to be tested and merged."
			click = func(b Branch) func() { return func() { w.openBranch(b.Name, w.openBranches) } }
		}
		if held != "" {
			rows = append(rows, gap())
		}
		rows = append(append(rows, words(does, screen.Quiet, 0, width)...), gap())
		for _, b := range all {
			rows = append(rows, item(b.Name, fmt.Sprintf("%s  %s", count(b.Ahead, "commit", "commits"), w.clock(b.At)), click(b)))
			rows = append(rows, words(b.Title, screen.Quiet, 2, width)...)
		}
		return rows
	}})
	list = func() {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			got, err := n.Branches(w.ctx)
			why, err2 := w.branchesHeld()
			return func() { all, held, read = got, why, err == nil || len(got) > 0 }, cmp.Or(err, err2)
		})
	}
	p.sheet.branchReady = list
	list()
}

// branchesHeld is why some work is not among the branches now, "" when none is left out.
func (w *window) branchesHeld() (string, error) {
	if w.needs.Work.BranchesHeld == nil {
		return "", nil
	}
	return w.needs.Work.BranchesHeld(w.ctx)
}

// heldRows say that, with the click that looks again.
func heldRows(held string, again func(), width int) []row {
	if held == "" {
		return nil
	}
	return append(words(held, screen.Quiet, 0, width), push("Look again", again))
}
