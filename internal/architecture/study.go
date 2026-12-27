package architecture

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/guard"
	"github.com/Zen1th53/marshal/internal/architecture/links"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

// StudyOffer is the one thing that Marshal offers in a project with code. Show says
// that it belongs on the screen now; the button Study stays in the architecture
// section also without it.
type StudyOffer struct {
	Text, Study, Later string
	Show               bool
}

// OfferStudy reads no code. An unanswered offer stays visible across restarts.
// A tree recognized from its cards has the study button on Architecture only.
func (p *Project) OfferStudy() (StudyOffer, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.Tree()
	if err != nil || s.Empty {
		return StudyOffer{}, err
	}
	file := p.treeFile("offered")
	reply, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return StudyOffer{}, err
	}
	if string(reply) == "undrawn" {
		return StudyOffer{Text: "The study is saved, but the map could not be drawn.", Study: "Study again", Later: "Not now", Show: true}, nil
	}
	if string(reply) == "stopped" {
		return StudyOffer{Text: "The study stopped.", Study: "Study again", Later: "Not now", Show: true}, nil
	}
	if s.Studied || (!s.Held && s.Choice != "") {
		return StudyOffer{}, nil
	}
	o := StudyOffer{Text: "I can study this project: how its folders use each other, and how new work fits in best.", Study: "Study this project", Later: "Not now"}
	if s.Held {
		return o, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = replace(file, nil)
	}
	if err != nil {
		return StudyOffer{}, err
	}
	o.Show = len(reply) == 0
	return o, nil
}

// DeferStudy is the click on "Not now".
func (p *Project) DeferStudy() error { return p.markOffer("answered") }

func (p *Project) markOffer(state string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return replace(p.treeFile("offered"), []byte(state))
}

// TreeProposal is the one way that Marshal proposes after a study.
type TreeProposal struct {
	Shape           string   // "tree", "tangled", "flat" or "unknown"
	Root            string   // the folder below which the project divides, "." for its own
	Folders         []string // the main folders there, each a branch if it were a tree
	Alone           []string // those of them that no wrong link touches
	Sources, Breaks int      // code files; links between folders that a tree would not have
	Unknown         int      // places that could not be followed
	Knots           []TreeKnot
	Summary         string // what Marshal proposes
	Choice, Leave   string // Choice is empty when only Leave is available
	Ask, Why        string // the button that asks why, and what it opens; Why is never shown unasked
}

// TreeKnot is two main folders with wrong links between them, the worst first.
type TreeKnot struct {
	First, Second string // First uses Second
	Places        int
	BothWays      bool
}

// Study is what one study of the project found.
type Study struct {
	Revision int           // zero when the study succeeded without a map
	Findings []TreeFinding // every wrong link with its line, then what could not be followed
	Limits   []string      // what no reading of imports can tell
	Proposal TreeProposal
}

// StudyWith draws the map as CreateWith does and reads how the folders use each other.
// It comes with the same events; cancelling ctx stops it and keeps no study. The
// result is LastStudy. Another study replaces it; a choice made before stays until the
// user makes another.
func (p *Project) StudyWith(ctx context.Context, who Worker) <-chan Event {
	return p.stream(ctx, func(tell func(Event)) (done Finished, note string, err error) {
		if err := p.markOffer("answered"); err != nil {
			return Finished{}, "", err
		}
		failure := "stopped"
		defer func() {
			if err != nil {
				err = errors.Join(err, p.markOffer(failure))
			}
		}()
		say, _ := lines(tell)
		say("Checking how the folders use each other.")
		found, state, err := p.read(ctx)
		if err != nil {
			return Finished{}, "", err
		}
		facts, _, drawErr := p.create(ctx, "", who, tell)
		if ctx.Err() != nil {
			return Finished{}, "", ctx.Err()
		}
		now, err := files.Folder(ctx, p.folder)
		if err != nil {
			return Finished{}, "", err
		}
		if same, err := state.Matches(ctx, now, readable); err != nil {
			return Finished{}, "", err
		} else if !same {
			if drawErr == nil {
				return Finished{}, "", errors.New("the project's files changed while it was studied; study it again")
			}
			found, _, err = p.read(ctx)
			if err != nil {
				return Finished{}, "", err
			}
		}
		if drawErr == nil {
			m, err := p.Map()
			if err != nil {
				return Finished{}, "", err
			}
			found.Revision = m.Revision
		}
		if err := ctx.Err(); err != nil {
			return Finished{}, "", err
		}

		if err := store(p.treeFile("study.json"), found); err != nil {
			return Finished{}, "", err
		}
		if drawErr != nil {
			failure = "undrawn"
			return facts, "", errors.New("I saved the study but could not draw the map. " + drawErr.Error())
		}
		return facts, "The project is studied.", nil
	})
}

// read is the part of a study that needs no engine.
func (p *Project) read(ctx context.Context) (Study, *files.Tree, error) {
	list, err := files.Folder(ctx, p.folder)
	if err != nil {
		return Study{}, nil, err
	}
	list.Watch()
	all, err := filesNow(ctx, list)
	if err != nil {
		return Study{}, nil, err
	}
	var code, unsupported []string
	importFiles := 0
	for _, f := range list.Files {
		if f.Source && !foreign(f.Path) {
			code = append(code, f.Path)
			if links.UsesNothing(f.Path) && !all[f.Path].unread {
				continue
			}
			importFiles++
			if !followed(f.Path) || all[f.Path].unread {
				unsupported = append(unsupported, path.Ext(f.Path))
			}
		}
	}
	if len(code) == 0 {
		return Study{}, nil, errors.New("the project has no code yet")
	}
	root := tree.Divides(code)
	kept, err := p.kept()
	if err != nil {
		return Study{}, nil, err
	}
	if kept.Held {
		root = kept.Folder
	}
	found, links := guard.Directions(root, snapshot(all))
	var breaks []tree.Link
	unknown := 0
	for _, f := range found {
		if f.Direction() {
			breaks = append(breaks, tree.Link{File: f.File, Line: f.Line, From: f.From, To: f.To})
		} else {
			unknown++
		}
	}
	x := tree.Propose(root, code, breaks, links, unknown, kept.Held)
	if len(unsupported)*2 > importFiles {
		slices.Sort(unsupported)
		x.Shape, x.Choice, x.Ask, x.Why = "unknown", "", "", ""
		x.Summary = fmt.Sprintf("I could not check imports in %d of %d files that may use project code (%s), so I cannot tell whether this project is a tree.", len(unsupported), importFiles, strings.Join(slices.Compact(unsupported), ", "))
	}
	s := Study{Findings: treeFindings(found), Limits: limits(all, func(string) bool { return true })}
	s.Proposal = TreeProposal{Shape: x.Shape, Root: x.Root, Folders: x.Folders, Alone: x.Alone, Sources: x.Sources, Breaks: x.Breaks, Unknown: x.Unknown,
		Summary: x.Summary, Choice: x.Choice, Leave: x.Leave, Ask: x.Ask, Why: x.Why}
	for _, k := range x.Knots {
		s.Proposal.Knots = append(s.Proposal.Knots, TreeKnot(k))
	}
	return s, list, nil
}

// ErrNoStudy says that the project was not studied yet.
var ErrNoStudy = errors.New("the project was not studied yet")

// LastStudy returns the last study.
func (p *Project) LastStudy() (Study, error) {
	var s Study
	err := load(p.treeFile("study.json"), &s)
	if errors.Is(err, fs.ErrNotExist) {
		return Study{}, ErrNoStudy
	}
	if err != nil {
		return Study{}, err
	}
	kept, err := p.kept()
	if kept.Choice != "" && kept.Choice == s.Proposal.Leave {
		s.Proposal.Summary = "I will leave the project as it is."
	}
	return s, err
}

// ChooseTree remembers the click on one of the two buttons of the proposal; another
// click later replaces it. made are new files that have to be committed before a
// worker starts: only "Start a root and the first branches" makes any, and it changes
// no file that is there.
func (p *Project) ChooseTree(ctx context.Context, choice string) (state TreeState, made []string, err error) {
	p.growing.Lock()
	defer p.growing.Unlock()
	s, err := p.LastStudy()
	if err != nil {
		return TreeState{}, nil, err
	}
	if choice == "" || choice != s.Proposal.Choice && choice != s.Proposal.Leave {
		return TreeState{}, nil, errors.New("this is not one of the choices of the proposal")
	}
	k := treeKept{Folder: s.Proposal.Root, Choice: choice, Held: choice != s.Proposal.Leave}
	if choice == tree.Starting {
		if _, err := files.Read(p.folder, path.Join(k.Folder, tree.CardName)); err != nil {
			if made, err = p.crown(ctx, k.Folder); err != nil {
				return TreeState{}, nil, err
			}
		}
	}
	if err := store(p.treeFile("tree.json"), k); err != nil {
		return TreeState{}, made, err
	}
	if len(made) > 0 {
		if _, err := p.FollowTree(ctx); err != nil {
			return TreeState{}, made, err
		}
	}
	state, err = p.Tree()
	return state, made, err
}

func (p *Project) crown(ctx context.Context, root string) ([]string, error) {
	list, err := files.Folder(ctx, p.folder)
	if err != nil {
		return nil, err
	}
	var children []string
	for _, f := range list.Files {
		if foreign(f.Path) {
			continue
		}
		rel, err := filepath.Rel(root, f.Path)
		if name, _, deep := strings.Cut(filepath.ToSlash(rel), "/"); err == nil && deep && name != ".." && !slices.Contains(children, name) {
			children = append(children, name)
		}
	}
	name := filepath.Base(p.folder)
	if m, err := p.Map(); err == nil {
		name = m.Title
	}
	return tree.Crown(ctx, p.folder, root, "Connects the branches of "+name+".", children)
}
