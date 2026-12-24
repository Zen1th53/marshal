package work

import (
	"context"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/own"
)

// Dropped is what was in the user's branch and is not in the work that brought the
// two together.
type Dropped struct {
	Path  string
	Lines []string // the first ones, without their indentation; empty for a file that has no lines to show
}

// mostDropped is how many lines are kept of all files together.
const mostDropped = 100

// missing are the lines of the user's branch that a repair, or the work after it,
// took out. Only what came into that branch beside this work counts.
func (h *Head) missing(ctx context.Context, k kept) []Dropped {
	if k.Since == "" || k.Met == "" || k.Commit == "" || !deliver.Has(ctx, git.Run, k.Top, k.Met, k.Commit) {
		return nil
	}
	worker, err := deliver.Diff(ctx, git.Run, k.Top, k.Met, k.Commit)
	if err != nil || len(worker) == 0 {
		return nil
	}
	user, err := deliver.Diff(ctx, git.Run, k.Top, k.Since, k.Met)
	if err != nil {
		return nil
	}
	var all []Dropped
	left := mostDropped
	for _, one := range own.Lost(toOwn(user), toOwn(worker)) {
		if left == 0 {
			break
		}
		d := Dropped{Path: one.Path}
		for _, line := range one.Lines[:min(left, len(one.Lines))] {
			d.Lines = append(d.Lines, oneLine(line, 200))
		}
		left -= len(d.Lines)
		all = append(all, d)
	}
	return all
}

func toOwn(files []deliver.File) []own.File {
	var all []own.File
	for _, f := range files {
		one := own.File{Path: f.Path, Was: f.Was, Binary: f.Binary}
		for _, l := range f.Lines {
			switch l.Kind {
			case "added":
				one.Added = append(one.Added, own.Line{No: l.New, Text: l.Text})
			case "removed":
				one.Gone = append(one.Gone, own.Line{No: l.Old, Text: l.Text})
			}
		}
		all = append(all, one)
	}
	return all
}

// droppedWords tells the user what a merge would take from their branch.
func droppedWords(all []Dropped, into string) string {
	if len(all) == 0 {
		return ""
	}
	var files []string
	line := ""
	for _, d := range all {
		files = append(files, d.Path)
		if line == "" && len(d.Lines) > 0 {
			line = d.Lines[0]
		}
	}
	where := strings.Join(files[:min(3, len(files))], ", ")
	if len(files) > 3 {
		where += " and more"
	}
	if into != "" {
		into = " " + into
	}
	text := "Look before you accept: it takes out or rewrites lines that are in your branch" + into + ", in " + where
	if line != "" {
		text += ", for example “" + oneLine(line, 80) + "”"
	}
	return text + "."
}

// droppedLines are the same for a worker or a reviewer, one entry for each file.
func droppedLines(all []Dropped) []string {
	var list []string
	for _, d := range all {
		if len(d.Lines) == 0 {
			list = append(list, d.Path+" (the whole file)")
			continue
		}
		list = append(list, d.Path+":\n    "+strings.Join(d.Lines, "\n    "))
	}
	return list
}
