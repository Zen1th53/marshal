package work

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/work/changes"
	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/rework"
)

// metWork tells what came in from the user's branch: whether it was other work that the user had
// accepted, and then the lines that the user wrote beside it. When git cannot tell the two apart,
// everything counts as the user's.
func (h *Head) metWork(ctx context.Context, k kept) (accepted bool, mine []string) {
	git := changes.Git(h.workers.Git)
	parted := changes.Tree(ctx, git, k.Top, k.Since)
	if parted == "" {
		return false, nil
	}
	tree := changes.With(ctx, git, k.Top, parted, k.Since, k.Met, mostLooked, h.ownCommit())
	if tree == parted {
		return false, nil
	}
	files, err := compareChanges(ctx, deliver.Git(h.workers.Git), k.Top, tree, k.Met)
	if err != nil {
		return false, nil
	}
	var all []Dropped
	left := mostDropped
	for _, f := range toOwn(files) {
		one := Dropped{Path: f.Path}
		for _, l := range f.Added {
			if left > 0 && saysSomething(l.Text) {
				one.Lines = append(one.Lines, oneLine(strings.TrimSpace(l.Text), 200))
				left--
			}
		}
		if f.Binary || len(one.Lines) > 0 {
			all = append(all, one)
		}
	}
	return true, droppedLines(all)
}

// joinedFiles are the files that the connection of a run changed, or that of the version before it
// when the user has not chosen again.
func (h *Head) joinedFiles(ctx context.Context, k kept) []string {
	switch {
	case k.ConnectBranch == nil:
		return k.Unjoined
	case k.Joined == "":
		return nil
	}
	files, _ := deliver.Names(ctx, deliver.Git(h.workers.Git), k.Top, k.Joined+"^1", k.Joined)
	return files
}

// unjoinedWords says that the calls of the version before are not in this one.
func (k kept) unjoinedWords() string {
	if len(k.Unjoined) == 0 || k.ConnectBranch != nil || k.Empty {
		return ""
	}
	text := "The version before this one was connected by edits in " + connect.List(k.Unjoined) + ". They are not in this one."
	if k.Connection != nil {
		text += " Connect the branch makes them again."
	}
	return text
}

// mostRead is how many changed files are read again after a conflict was solved.
const mostRead = 200

// undone says in words what a worker that solved a conflict dropped of the version before it: what
// it says so itself, and the places where the other side stands alone. solved is whether
// it was sent to solve one; one that goes on after a worker that was cut off is held against the same.
func (h *Head) undone(ctx context.Context, k *kept, from kept, solved bool) string {
	switch {
	case from.Earlier != "" && from.State != RunFinished:
		k.Earlier, k.EarlierBase = from.Earlier, from.EarlierBase
	case solved:
		k.Earlier, k.EarlierBase = from.Commit, from.Base
	default:
		return ""
	}
	var told []string
	for line := range strings.Lines(afterReport(k.Report)) {
		if what, ok := strings.CutPrefix(strings.TrimSpace(line), rework.LeftOut); ok && saysSomething(what) && !nothing(what) {
			told = append(told, "The worker left a part of this order out: "+strings.TrimSuffix(oneLine(strings.TrimSpace(what), 300), ".")+".")
		}
	}
	if k.Commit == "" || k.EarlierBase == "" {
		return strings.Join(told, " ")
	}
	git := deliver.Git(h.workers.Git)
	files, err := deliver.Names(ctx, git, k.Top, k.EarlierBase, k.Earlier)
	if err != nil {
		return strings.Join(append(told, "Git could not compare this version with the one before. Check that the whole order is still in it."), " ")
	}
	if len(files) > mostRead {
		told = append(told, "Marshal compared only a part of the files with the version before.")
		files = files[:mostRead]
	}
	read := func(commit, file string) string {
		text, _, code := git(ctx, k.Top, "show", commit+":"+file)
		if code != 0 {
			return ""
		}
		return text
	}
	var whole, places []string
	for _, file := range files {
		before, was, now, theirs := read(k.EarlierBase, file), read(k.Earlier, file), read(k.Commit, file), ""
		if k.Met != "" {
			theirs = read(k.Met, file)
		}
		switch {
		case now == was:
		case now == before, k.Met != "" && now == theirs && !holds(before, was, now):
			whole = append(whole, file)
		default:
			for _, one := range gaveWay(was, now, before, theirs) {
				places = append(places, "in "+file+" “"+oneLine(one[0], 120)+"” gave way to “"+oneLine(one[1], 120)+"”")
			}
		}
	}
	if len(whole) > 0 {
		told = append(told, "Look before you accept: after the conflict was solved, nothing of this order is left in "+connect.List(whole)+".")
	}
	if len(places) > 0 {
		text := "Look before you accept: solving the conflict took out a part of this order: " + strings.Join(places[:min(3, len(places))], ", ")
		if len(places) > 3 {
			text += ", and more"
		}
		told = append(told, text+".")
	}
	return strings.Join(told, " ")
}

// holds reports whether a text has at least most of what a version wrote, so that the file is not lost as a whole.
func holds(before, was, now string) bool {
	has := func(text, line string) bool {
		for other := range strings.Lines(text) {
			if strings.TrimSpace(other) == line {
				return true
			}
		}
		return false
	}
	wrote, there := 0, 0
	for line := range strings.Lines(was) {
		if line = strings.TrimSpace(line); saysSomething(line) && !has(before, line) {
			wrote++
			if has(now, line) {
				there++
			}
		}
	}
	return wrote > 0 && 2*there > wrote
}

// gaveWay are the lines of a version that are not there any more while one like it is, which stands in
// one of the others: the file before the order, or as the user's branch has it. A line that was only
// written anew, with something of both sides, is in none of them.
func gaveWay(was, now string, others ...string) (all [][2]string) {
	count := func(texts ...string) map[string]int {
		lines := map[string]int{}
		for _, text := range texts {
			for line := range strings.Lines(text) {
				lines[strings.TrimSpace(line)]++
			}
		}
		return lines
	}
	mine, there, known := count(was), count(now), count(others...)
	var gone []string
	for line := range strings.Lines(was) {
		if line = strings.TrimSpace(line); there[line] == 0 && known[line] == 0 && saysSomething(line) && !slices.Contains(gone, line) {
			gone = append(gone, line)
		}
	}
	for line := range strings.Lines(now) {
		line = strings.TrimSpace(line)
		if known[line] == 0 || mine[line] > 0 || !saysSomething(line) {
			continue
		}
		if at := slices.IndexFunc(gone, func(other string) bool { return alike(line, other) }); at >= 0 {
			all = append(all, [2]string{gone[at], line})
			gone = slices.Delete(gone, at, at+1)
		}
	}
	return all
}

// alike reports whether one line is the other rewritten: most of it is the same at both ends.
func alike(one, other string) bool {
	a, b := []rune(one), []rune(other)
	least, same := min(len(a), len(b)), 0
	for same < least && a[same] == b[same] {
		same++
	}
	end := 0
	for end < least-same && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	return same > 0 && 2*(same+end) >= max(len(a), len(b))
}

func saysSomething(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

func nothing(what string) bool {
	switch strings.ToLower(strings.Trim(what, " .\t`")) {
	case "none", "nothing", "n/a":
		return true
	}
	return false
}
