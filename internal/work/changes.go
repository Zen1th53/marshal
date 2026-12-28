package work

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/changes"
	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/prepare"
	"github.com/Zen1th53/marshal/internal/work/temporary"
)

// Source is something in the user's own folder whose changes can be shown.
type Source struct {
	Kind  string // "folder", "since", "branch" or "commit"
	Key   string // for Changes; not for a screen
	Title string
	At    time.Time // of a commit or a moment; else zero
	Empty bool      // nothing is changed there now, so do not offer it; filled in by Sources
}

const (
	markKind = "work-mark"
	lookKind = "work-look"
)

type mark struct {
	Tree string
	Base string // the user's last commit then; empty in one of an earlier version
	At   time.Time
}

// mostLooked is how many commits of the user's branch are looked at.
const mostLooked = 200

// marked is the user's folder as it was at a moment of Mark, with the work that was
// accepted since: nobody has changed that beside the runs.
func (h *Head) marked(ctx context.Context, top, name string) (tree string, at time.Time, known bool) {
	var m mark
	if found, err := h.loadJSON(markKind, name, &m); err != nil || !found || !changes.Known(ctx, git.Run, top, m.Tree) {
		return "", time.Time{}, false
	}
	if m.Base != "" {
		m.Tree = changes.With(ctx, git.Run, top, m.Tree, m.Base, "HEAD", mostLooked, h.ownCommit())
	}
	return m.Tree, m.At, true
}

// Mark remembers the user's folder as it is now, under a name of the caller, for
// example a conversation when it begins or a turn when it starts. Changes with the
// kind "since" and that name then shows what came after it, without the work that was
// accepted. A second call with the same name replaces the first. Without a Git
// repository it does nothing. It can take a moment in a large project.
func (h *Head) Mark(ctx context.Context, name string) error {
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return nil
	}
	tree, err := h.nowTree(ctx, place.Top)
	if err != nil {
		return err
	}
	if h.saveJSON(markKind, name, mark{Tree: tree, Base: place.Base, At: time.Now()}) != nil {
		return errors.New("The state of your folder could not be remembered.")
	}
	return nil
}

func (h *Head) nowTree(ctx context.Context, top string) (string, error) {
	return changes.Now(ctx, git.Run, func(index string) changes.Git { return git.With(index) }, temporary.Make, top)
}

// Sources are the changes that can be looked at now. since names moments of Mark
// that shall be among them, with their titles. Marshal leaves out tree updates, connections and
// merges of recorded runs.
func (h *Head) Sources(ctx context.Context, since ...Source) ([]Source, error) {
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return nil, err
	}
	list := []Source{}
	now, err := h.nowTree(ctx, place.Top)
	known := err == nil // else the user learns why when looking at one
	for _, s := range since {
		if tree, at, there := h.marked(ctx, place.Top, s.Key); there {
			list = append(list, Source{Kind: "since", Key: s.Key, Title: s.Title, At: at, Empty: known && now == tree})
		}
	}
	list = append(list, Source{Kind: "folder", Title: "Changes in no commit yet", Empty: known && now == changes.Tree(ctx, git.Run, place.Top, place.Base)})
	if name, from := changes.Main(ctx, git.Run, place.Top, place.Branch); name != "" {
		list = append(list, Source{Kind: "branch", Title: "Your branch " + cmp.Or(place.Branch, "(none)") + ", beside " + name, Empty: from == place.Base})
	}
	for _, c := range changes.Recent(ctx, git.Run, place.Top, 15, mostLooked, h.ownCommit()) {
		list = append(list, Source{Kind: "commit", Key: c.ID, Title: titleOf(c), At: c.At})
	}
	return list, nil
}

// ownCommit recognizes the fixed tree subjects and merges of recorded runs.
func (h *Head) ownCommit() func(changes.One) bool {
	records, _ := h.needs.Store.List(runKind)
	var begins []string
	for _, r := range records {
		var k kept
		if readRecord(r, &k) == nil && k.Branch != "" {
			begins = append(begins, deliver.Title(k.Branch, ""))
		}
	}
	return func(c changes.One) bool {
		if !c.Merge {
			return c.Title == prepare.CommitTitle || c.Title == connect.CommitTitle
		}
		return slices.ContainsFunc(begins, func(begin string) bool { return strings.HasPrefix(c.Title, begin) })
	}
}

// takenIn begins the title of a merge that Accept made; see deliver.Title.
var takenIn = regexp.MustCompile(`^Merge marshal/\S+: `)

// titleOf is the title of a commit without the name of a worker's branch, which says
// nothing to the user. Such a merge is only among the sources when its run is not kept here.
func titleOf(c changes.One) string {
	if c.Merge {
		return takenIn.ReplaceAllLiteralString(c.Title, "Taken in: ")
	}
	return c.Title
}

// Changes shows what one source has changed.
func (h *Head) Changes(ctx context.Context, s Source) (Diff, error) {
	top, _, from, to, err := h.between(ctx, s)
	if err != nil {
		return Diff{}, err
	}
	files, err := deliver.Diff(ctx, git.Run, top, from, to)
	if err != nil {
		return Diff{}, err
	}
	return toDiff(files), nil
}

// between finds the two states of a source.
func (h *Head) between(ctx context.Context, s Source) (top, sub, from, to string, err error) {
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return "", "", "", "", err
	}
	top, sub, to = place.Top, place.Sub, place.Base
	switch s.Kind {
	case "folder":
		from = place.Base
		to, err = h.nowTree(ctx, top)
	case "since":
		var there bool
		if from, _, there = h.marked(ctx, top, s.Key); !there {
			return "", "", "", "", errors.New("Nobody knows any more how your folder was at that time.")
		}
		to, err = h.nowTree(ctx, top)
	case "branch":
		if _, from = changes.Main(ctx, git.Run, top, place.Branch); from == "" {
			err = errors.New("There is no other branch to compare yours with.")
		}
	case "commit":
		if len(s.Key) < 40 || !changes.Known(ctx, git.Run, top, s.Key) {
			return "", "", "", "", errors.New("This commit is not there any more.")
		}
		to = s.Key
		from, err = changes.Before(ctx, git.Run, top, s.Key)
	default:
		err = errors.New("Marshal does not know these changes.")
	}
	return top, sub, from, to, err
}

// ReviewedChanges is a review of changes that no worker made.
type ReviewedChanges struct {
	Source Source
	Review Review
}

// ReviewChanges lets a fresh session look at the changes of one source, also at what
// the Marshal itself has done. mode is as PlanOrder.Mode. The result is the first of
// ReviewsOfChanges.
func (h *Head) ReviewChanges(ctx context.Context, s Source, engine EngineChoice, mode Mode) <-chan Event {
	j, err := h.newLook(ctx, s, engine, Terms{Mode: mode}, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

func (h *Head) newLook(ctx context.Context, s Source, engine EngineChoice, terms Terms, chat bool) (*job, error) {
	if s.Kind == "folder" || s.Kind == "since" { // the reviewer's folder is made of a commit
		if err := h.namelessWork(ctx); err != nil {
			return nil, err
		}
	}
	return h.begin(ctx, about{what: "review", title: s.Title, chat: chat, terms: terms}, func(ctx context.Context, j *job) Event {
		fail := func(err error) Event { return Event{Kind: Failed, Text: err.Error()} }
		top, sub, from, to, err := h.between(ctx, s)
		if err != nil {
			return fail(err)
		}
		if s.Kind == "folder" || s.Kind == "since" { // a folder can only be made of a commit
			place, err := h.workers.Look(ctx, h.needs.Folder)
			if err != nil {
				return fail(err)
			}
			if to, err = changes.Commit(ctx, git.Run, top, to, place.Base); err != nil {
				return fail(err)
			}
		}
		t := Task{Title: s.Title, Do: "Nobody wrote it down. Judge by the changes themselves.", Done: "the changes are sound and break nothing"}
		r, last := h.look(ctx, j, top, sub, from, to, t, language.Language{}, engine)
		if r == nil {
			return last
		}
		if h.saveJSON(lookKind, j.id, ReviewedChanges{Source: s, Review: *r}) != nil {
			return Event{Kind: Failed, Text: "The review could not be saved."}
		}
		last.Review = r
		return last
	})
}

// ReviewsOfChanges are the reviews made by ReviewChanges, the newest first.
func (h *Head) ReviewsOfChanges() ([]ReviewedChanges, error) {
	records, err := h.needs.Store.List(lookKind)
	if err != nil {
		return nil, errors.New("The reviews could not be read.")
	}
	all := []ReviewedChanges{}
	for _, r := range records {
		var one ReviewedChanges
		if readRecord(r, &one) == nil { // one damaged record must not hide the others
			all = append(all, one)
		}
	}
	slices.SortFunc(all, func(a, b ReviewedChanges) int { return b.Review.At.Compare(a.Review.At) })
	return all, nil
}
