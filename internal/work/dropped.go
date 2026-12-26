package work

import (
	"context"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/deliver"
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

const incomplete = "Git could not compare all your changes. Check the work before accepting it."

// missing are the lines of the user's branch that a repair, or the work after it,
// took out. The second result indicates an incomplete comparison.
func (h *Head) missing(ctx context.Context, k kept) ([]Dropped, bool) {
	git := deliver.Git(h.workers.Git)
	if k.Met == "" {
		return nil, false
	}
	if k.Since == "" || k.Commit == "" || !deliver.Has(ctx, git, k.Top, k.Met, k.Commit) {
		return nil, true
	}
	worker, err := compareChanges(ctx, git, k.Top, k.Met, k.Commit)
	if err == nil && len(worker) == 0 {
		return nil, false
	}
	if err != nil {
		return nil, true
	}
	user, err := compareChanges(ctx, git, k.Top, k.Since, k.Met)
	if err != nil {
		return nil, true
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
	return all, false
}

// Retry large comparisons in smaller groups. Include both sides of a
// rename so splitting it across groups still accounts for every line.
func compareChanges(ctx context.Context, git deliver.Git, top, from, to string) ([]deliver.File, error) {
	files, err := deliver.Diff(ctx, git, top, from, to)
	if err == nil || ctx.Err() != nil {
		return files, err
	}
	out, _, code := git(ctx, top, "diff", "--no-renames", "--name-only", "-z", from, to, "--")
	if code != 0 || out == "" {
		return nil, err
	}
	var all []deliver.File
	paths := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for some := range slices.Chunk(paths, 32) {
		for len(some) > 0 {
			n := len(some)
			for {
				batch := func(ctx context.Context, dir string, args ...string) (string, string, int) {
					return git(ctx, dir, slices.Concat([]string{"--literal-pathspecs"}, args, some[:n])...)
				}
				part, failed := deliver.Diff(ctx, batch, top, from, to)
				if failed == nil && len(part) > 0 {
					all = append(all, part...)
					some = some[n:]
					break
				}
				if n == 1 || ctx.Err() != nil {
					return nil, err
				}
				n /= 2
			}
		}
	}
	return all, nil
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
