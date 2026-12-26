package architecture

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture/create"
	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/point"
	"github.com/Zen1th53/marshal/internal/architecture/revisions"
	"github.com/Zen1th53/marshal/internal/architecture/show"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

var (
	// ErrNoMap says that no map was made yet.
	ErrNoMap = revisions.ErrNone
	// ErrMapChanged refuses what was chosen on an older revision.
	ErrMapChanged = revisions.ErrChanged
)

// Map returns the newest revision of the map, accepted or not.
func (p *Project) Map() (Map, error) {
	r, err := p.book.Newest(false)
	if err != nil {
		return Map{}, err
	}
	return outward(r), nil
}

// History returns all revisions, the newest first; empty when there is no map.
func (p *Project) History() ([]Revision, error) {
	all, err := p.book.All()
	if err != nil {
		return nil, err
	}
	var out []Revision
	for _, r := range all {
		out = append(out, Revision{Number: r.Number, Made: r.Made, Why: r.Why, Accepted: r.Accepted, DrawnBy: DrawnBy(r.By), Parts: len(r.Map.Parts), Lines: len(r.Map.Lines)})
	}
	return out, nil
}

// MapAt returns one revision, for example an earlier one from History.
func (p *Project) MapAt(revision int) (Map, error) {
	r, err := p.book.At(revision)
	if err != nil {
		return Map{}, err
	}
	return outward(r), nil
}

// Restore makes an earlier revision the newest one again, as a new revision that
// waits for Accept. Where the project has changed since then, Conform says so.
func (p *Project) Restore(revision int) error {
	_, err := p.book.Return(revision)
	return err
}

// Accept marks the newest revision as the one that the code must match.
func (p *Project) Accept(revision int, digest string) error { return p.book.Accept(revision, digest) }

func sources(list []files.File) map[string]bool {
	out := map[string]bool{}
	for _, f := range list {
		out[f.Path] = f.Source
	}
	return out
}

func outward(r revisions.Revision) Map {
	m := Map{Revision: r.Number, Digest: r.Digest, Made: r.Made, Accepted: r.Accepted, Title: r.Map.Title}
	for _, x := range r.Map.Parts {
		m.Parts = append(m.Parts, Part{ID: x.ID, Name: x.Name, Does: x.Does, Parent: x.Parent, Files: x.Files})
	}
	for _, x := range r.Map.Lines {
		m.Lines = append(m.Lines, Line(x))
	}
	for _, x := range r.Map.Areas {
		m.Areas = append(m.Areas, Area(x))
	}
	return m
}

// Show computes what a window draws: one level of the map.
func (p *Project) Show(l Look) (Drawing, error) {
	m, err := p.Map()
	if err != nil {
		return Drawing{}, err
	}
	return draw(m, l)
}

// ShowAt is Show for one revision, for example an earlier one.
func (p *Project) ShowAt(revision int, l Look) (Drawing, error) {
	m, err := p.MapAt(revision)
	if err != nil {
		return Drawing{}, err
	}
	return draw(m, l)
}

func draw(m Map, l Look) (Drawing, error) {
	var in show.Map
	for _, x := range m.Parts {
		in.Parts = append(in.Parts, show.Part{ID: x.ID, Name: x.Name, Does: x.Does, Parent: x.Parent, Files: len(x.Files)})
	}
	for _, x := range m.Lines {
		in.Lines = append(in.Lines, show.Line(x))
	}
	for _, x := range m.Areas {
		in.Areas = append(in.Areas, show.Area(x))
	}
	d, err := show.Draw(in, l.Inside)
	if err != nil {
		return Drawing{}, err
	}
	out := Drawing{Revision: m.Revision, Digest: m.Digest, Title: m.Title, Accepted: m.Accepted}
	for _, x := range d.Parts {
		out.Parts = append(out.Parts, Box(x))
	}
	for _, x := range d.Lines {
		out.Lines = append(out.Lines, Edge(x))
	}
	for _, x := range d.Areas {
		out.Areas = append(out.Areas, Group(x))
	}
	return out, nil
}

// Point turns a selection and the user's sentence into exact places. A selection
// made on another revision is ErrMapChanged.
func (p *Project) Point(ctx context.Context, s Selection, sentence string) (Pointed, error) {
	m, err := p.Map()
	if err != nil {
		return Pointed{}, err
	}
	return p.describePlace(ctx, m, s, sentence, "")
}

func pointMap(m Map) point.Map {
	in := point.Map{Revision: m.Revision, Digest: m.Digest}
	for _, x := range m.Parts {
		in.Parts = append(in.Parts, point.Part{ID: x.ID, Name: x.Name, Does: x.Does, Parent: x.Parent, Files: x.Files})
	}
	for _, x := range m.Lines {
		in.Lines = append(in.Lines, point.Line{ID: x.ID, From: x.From, To: x.To, Label: x.Label})
	}
	return in
}

func (p *Project) describePlace(ctx context.Context, m Map, s Selection, sentence, base string) (Pointed, error) {
	in := pointMap(m)
	chosen := point.Selection(s)
	among, err := point.Files(in, chosen)
	if errors.Is(err, point.ErrChanged) {
		return Pointed{}, ErrMapChanged
	}
	if err != nil {
		return Pointed{}, err
	}
	var uses []point.Use
	if chosen.OnlyLines() {
		_, found, _, err := p.code(ctx, "")
		if err != nil {
			return Pointed{}, err
		}
		for _, u := range found {
			uses = append(uses, point.Use(u))
		}
	}
	var named []point.Place
	for _, x := range p.namedIn(ctx, sentence, among) {
		named = append(named, point.Place{File: x.File, From: x.From, To: x.To, Why: x.Kind + " " + x.Name})
	}
	r, err := point.Resolve(in, chosen, uses, named, p.lineCount)
	if err != nil {
		return Pointed{}, err
	}
	out := Pointed{Gone: r.Gone, Text: r.Text}
	if len(r.Gone) > 0 {
		return out, nil
	}
	out.Reference, out.Heads, err = p.reference(ctx, m, s, p.folder, base)
	return out, err
}

// CreateWith drafts the map with an engine's help, or revises the newest one when
// there is one. wish is the user's sentence and may be empty. The new revision is
// kept but not accepted. When the engine draws the same map again there is no new one,
// and the Text of the last event says so. A question in the stream waits for Answer.
// Only one map is drawn at a time. who is the engine and the model that the user chose
// for it; an empty one stands for that of Needs.Who.
func (p *Project) CreateWith(ctx context.Context, wish string, who Worker) <-chan Event {
	return p.stream(ctx, func(tell func(Event)) (Finished, string, error) { return p.create(ctx, wish, who, tell, false) })
}

// stream runs one piece of work with an engine. It refuses a second one, for example
// after a second press. work returns the facts and what the user has to know at the
// end, mostly "".
func (p *Project) stream(ctx context.Context, work func(tell func(Event)) (Finished, string, error)) <-chan Event {
	out := make(chan Event, 16)
	go func() {
		defer close(out)
		p.mu.Lock()
		if p.busy {
			p.mu.Unlock()
			end(out, Event{Kind: KindFailed, Text: "a map of this project is being drawn already, or a part of it is being read"})
			return
		}
		p.busy = true
		p.mu.Unlock()
		done, note, err := work(func(e Event) { send(ctx, out, e) })
		p.mu.Lock()
		p.busy = false
		p.mu.Unlock()
		if err != nil {
			end(out, Event{Kind: KindFailed, Text: plain(ctx, err)})
			return
		}
		end(out, Event{Kind: KindFinished, Text: note, Finished: done})
	}()
	return out
}

func (p *Project) create(ctx context.Context, wish string, who Worker, tell func(Event), study bool) (Finished, string, error) {
	who, ask := p.worker(who)
	if ask == nil {
		return Finished{}, "", errors.New("no engine is connected, so the map cannot be drawn")
	}
	before, err := p.Map()
	if err != nil && !errors.Is(err, ErrNoMap) {
		return Finished{}, "", err
	}
	say, pass := lines(tell)
	say("Reading the project's files.")
	list, uses, unread, err := p.code(ctx, "")
	if err != nil {
		return Finished{}, "", err
	}
	if len(list) == 0 {
		return Finished{}, "", errors.New("the project has no files yet")
	}
	var result Study
	if study {
		say("Checking how the folders use each other.")
		result.Reading, err = p.inspectTree(ctx, list, uses, unread)
		if err != nil {
			return Finished{}, "", err
		}
		for _, f := range list {
			if f.Source {
				result.Sources = append(result.Sources, f.Path)
			}
		}
	}
	o := create.Order{Wish: strings.TrimSpace(wish)}
	for _, f := range list {
		o.Files = append(o.Files, f.Path)
	}
	for _, u := range uses {
		o.Uses = append(o.Uses, create.Use{From: u.From, Name: u.Name, To: u.To})
	}
	if before.Revision > 0 {
		b := &create.Map{Title: before.Title}
		for _, x := range before.Parts {
			b.Parts = append(b.Parts, create.Part(x))
		}
		for _, x := range before.Areas {
			b.Areas = append(b.Areas, create.Area(x))
		}
		o.Before = b
	}
	say(fmt.Sprintf("Found %d files. %s divides them into parts.", len(list), named(who)))
	source := sources(list)
	begun := time.Now()
	var facts Finished
	drawn, err := create.Draft(ctx, o, create.Needs{
		Ask:   func(ctx context.Context, text string) (string, error) { return p.reply(ctx, ask, text, &facts, pass) },
		Check: func(m create.Map) []string { return revisions.Check(inward(m), source) },
		Tell:  say,
	})
	if err != nil {
		return Finished{}, "", err
	}
	facts.Took = time.Since(begun)
	// The engine took its time; files may have come or gone meanwhile.
	tree, err := files.Folder(ctx, p.folder)
	if err != nil {
		return Finished{}, "", err
	}
	if len(revisions.Check(inward(drawn), sources(tree.Files))) > 0 {
		return Finished{}, "", errors.New("the project's files changed while the map was drawn; draw it again")
	}
	if study && stateOf(list) != stateOf(tree.Files) {
		return Finished{}, "", ErrMapChanged
	}
	if err := ctx.Err(); err != nil {
		return Finished{}, "", err
	}
	why := o.Wish
	if why == "" {
		why = "Drawn from the code"
	}
	r, err := p.book.Save(inward(drawn), before.Revision, why, revisions.By{Engine: facts.Engine, Model: facts.Model})
	if err != nil {
		return Finished{}, "", err
	}
	if study {
		result.Revision = r.Number
		if err := p.saveStudy(result); err != nil {
			return Finished{}, "", err
		}
	}
	note := ""
	if r.Number == before.Revision {
		note = same(r, Worker{EngineName: facts.Engine, ModelName: facts.Model})
	} else {
		say(fmt.Sprintf("The map has %d parts and %d lines.", len(r.Map.Parts), len(r.Map.Lines)))
	}
	return facts, note, nil
}

// same says that an engine drew the newest map once more, so that nothing new came.
// by is who really drew it, which need not be the one that was asked for.
func same(r revisions.Revision, by Worker) string {
	stays := "still waits for you to accept it"
	if r.Accepted {
		stays = "stays accepted"
	}
	return fmt.Sprintf("%s drew the same map again, so there is no new revision. Revision %d %s.", named(by), r.Number, stays)
}

func inward(m create.Map) revisions.Map {
	out := revisions.Map{Title: m.Title}
	for _, x := range m.Parts {
		out.Parts = append(out.Parts, revisions.Part{ID: x.ID, Name: x.Name, Does: x.Does, Parent: x.Parent, Files: x.Files})
	}
	for _, x := range m.Lines {
		out.Lines = append(out.Lines, revisions.Line(x))
	}
	for _, x := range m.Areas {
		out.Areas = append(out.Areas, revisions.Area(x))
	}
	return out
}

// TreeNeeds connects the read-only planner, choice card, first Git setup
// and the lookup that suggests a parent for an existing project.
type TreeNeeds = tree.Needs
type TreeGrowth = tree.Growth
type TreeBranch = tree.Branch
type TreeReading = tree.Reading
type TreeResult = tree.Result

// FirstFeature starts an empty project. Existing projects use StudyWith
// and GrowBranch separately.
func (p *Project) FirstFeature(ctx context.Context, request string, n TreeNeeds) (TreeResult, Map, error) {
	empty, err := tree.Empty(p.folder)
	if err != nil {
		return TreeResult{}, Map{}, err
	}
	if !empty {
		return TreeResult{}, Map{}, nil
	}
	if _, err := p.Map(); !errors.Is(err, ErrNoMap) {
		if err == nil {
			err = ErrMapChanged
		}
		return TreeResult{}, Map{}, err
	}
	r, err := tree.Start(ctx, p.folder, request, n)
	if err != nil || r.Choice != "Start this tree" {
		return r, Map{}, err
	}
	m := revisions.Map{Title: r.Parts[0].Name}
	for _, part := range r.Parts {
		m.Parts = append(m.Parts, revisions.Part{ID: part.ID, Name: part.Name, Does: part.Does, Parent: part.Parent, Files: part.Files})
	}
	saved, err := p.book.Save(m, 0, "Started the project tree", revisions.By{})
	if err != nil {
		return r, Map{}, err
	}
	if err := p.Accept(saved.Number, saved.Digest); err != nil {
		return r, Map{}, err
	}
	saved.Accepted = true
	return r, outward(saved), n.Prepare(ctx, slices.Clone(r.Files))
}
