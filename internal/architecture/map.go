package architecture

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/conform"
	"github.com/Zen1th53/marshal/internal/architecture/create"
	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/links"
	"github.com/Zen1th53/marshal/internal/architecture/point"
	"github.com/Zen1th53/marshal/internal/architecture/revisions"
	"github.com/Zen1th53/marshal/internal/architecture/show"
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
		out = append(out, Revision{Number: r.Number, Digest: r.Digest, Made: r.Made, Why: r.Why, Accepted: r.Accepted, Parts: len(r.Map.Parts), Lines: len(r.Map.Lines)})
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

// Save keeps a map made by hand. m.Revision is the revision it was made from, 0
// for the first map. Everything on it must be exact.
func (p *Project) Save(ctx context.Context, m Map, why string) (Map, error) {
	tree, err := files.Folder(ctx, p.folder)
	if err != nil {
		return Map{}, err
	}
	in := revisions.Map{Title: m.Title}
	for _, x := range m.Parts {
		in.Parts = append(in.Parts, revisions.Part{ID: x.ID, Name: x.Name, Does: x.Does, Parent: x.Parent, Files: x.Files})
	}
	for _, x := range m.Lines {
		in.Lines = append(in.Lines, revisions.Line(x))
	}
	for _, x := range m.Areas {
		in.Areas = append(in.Areas, revisions.Area(x))
	}
	if wrong := revisions.Check(in, sources(tree.Files)); len(wrong) > 0 {
		return Map{}, fmt.Errorf("the map is not exact: %s", strings.Join(wrong[:min(5, len(wrong))], "; "))
	}
	r, err := p.book.Save(in, m.Revision, why)
	if err != nil {
		return Map{}, err
	}
	return outward(r), nil
}

func sources(list []files.File) map[string]bool {
	out := map[string]bool{}
	for _, f := range list {
		out[f.Path] = f.Source
	}
	return out
}

func outward(r revisions.Revision) Map {
	m := Map{Revision: r.Number, Digest: r.Digest, Made: r.Made, Why: r.Why, Accepted: r.Accepted, Title: r.Map.Title}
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

// Show computes what a window draws: one level, its layers and what lights up.
func (p *Project) Show(l Look) (Drawing, error) {
	m, err := p.Map()
	if err != nil {
		return Drawing{}, err
	}
	return p.draw(m, l)
}

// ShowAt is Show for one revision, for example an earlier one.
func (p *Project) ShowAt(revision int, l Look) (Drawing, error) {
	m, err := p.MapAt(revision)
	if err != nil {
		return Drawing{}, err
	}
	return p.draw(m, l)
}

func (p *Project) draw(m Map, l Look) (Drawing, error) {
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
	p.mu.Lock()
	if p.digest == m.Digest {
		for _, f := range p.last {
			if !f.Unknown {
				in.Problems = append(in.Problems, show.Problem{Part: f.Part, Line: f.Line})
			}
		}
	}
	p.mu.Unlock()
	d, err := show.Draw(in, show.Options(l))
	if err != nil {
		return Drawing{}, err
	}
	out := Drawing{Revision: m.Revision, Digest: m.Digest, Title: m.Title, Accepted: m.Accepted, Inside: d.Inside}
	for _, x := range d.Path {
		out.Path = append(out.Path, Step(x))
	}
	for _, x := range d.Layers {
		out.Layers = append(out.Layers, Layer(x))
	}
	for _, x := range d.Parts {
		out.Parts = append(out.Parts, Box(x))
	}
	for _, x := range d.Lines {
		out.Lines = append(out.Lines, Edge(x))
	}
	for _, x := range d.Areas {
		out.Areas = append(out.Areas, Group(x))
	}
	for _, x := range d.Beyond {
		out.Beyond = append(out.Beyond, Exit(x))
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
	in := point.Map{Revision: m.Revision, Digest: m.Digest}
	for _, x := range m.Parts {
		in.Parts = append(in.Parts, point.Part{ID: x.ID, Name: x.Name, Parent: x.Parent, Files: x.Files})
	}
	for _, x := range m.Lines {
		in.Lines = append(in.Lines, point.Line{ID: x.ID, From: x.From, To: x.To, Label: x.Label})
	}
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
	for _, x := range r.Places {
		out.Places = append(out.Places, Spot(x))
	}
	for _, x := range r.Named {
		out.Named = append(out.Named, Spot(x))
	}
	return out, nil
}

// Create drafts the map with an engine's help, or revises the newest one when
// there is one. wish is the user's sentence and may be empty. The new revision is
// kept but not accepted. A question in the stream waits for Answer. Only one map is
// drawn at a time.
func (p *Project) Create(ctx context.Context, wish string) <-chan Event {
	out := make(chan Event, 16)
	go func() {
		defer close(out)
		done, err := p.createAlone(ctx, wish, func(e Event) { send(ctx, out, e) })
		if err != nil {
			end(out, Event{Kind: KindFailed, Text: plain(ctx, err)})
			return
		}
		end(out, Event{Kind: KindFinished, Finished: done})
	}()
	return out
}

// createAlone refuses a second press while a map is being drawn.
func (p *Project) createAlone(ctx context.Context, wish string, tell func(Event)) (Finished, error) {
	p.mu.Lock()
	if p.busy {
		p.mu.Unlock()
		return Finished{}, errors.New("a map of this project is being drawn already")
	}
	p.busy = true
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.busy = false
		p.mu.Unlock()
	}()
	return p.create(ctx, wish, tell)
}

func (p *Project) create(ctx context.Context, wish string, tell func(Event)) (Finished, error) {
	if p.converse == nil {
		return Finished{}, errors.New("no engine is connected, so the map cannot be drawn")
	}
	before, err := p.Map()
	if err != nil && !errors.Is(err, ErrNoMap) {
		return Finished{}, err
	}
	say := func(line string) { tell(Event{Kind: KindText, Text: line + "\n"}) }
	say("Reading the project's files.")
	list, uses, _, err := p.code(ctx, "")
	if err != nil {
		return Finished{}, err
	}
	if len(list) == 0 {
		return Finished{}, errors.New("the project has no files yet")
	}
	o := create.Order{Wish: strings.TrimSpace(wish)}
	for _, f := range list {
		o.Files = append(o.Files, create.File{Path: f.Path, Source: f.Source})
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
	say(fmt.Sprintf("Found %d files. The engine divides them into parts.", len(list)))
	source := sources(list)
	drawn, facts, err := create.Draft(ctx, o, create.Needs{
		Ask:   p.askInward,
		Check: func(m create.Map) []string { return revisions.Check(inward(m), source) },
		Tell:  say,
		Pass:  func(e any) { tell(e.(Event)) },
	})
	if err != nil {
		return Finished{}, err
	}
	// The engine took its time; files may have come or gone meanwhile.
	tree, err := files.Folder(ctx, p.folder)
	if err != nil {
		return Finished{}, err
	}
	if len(revisions.Check(inward(drawn), sources(tree.Files))) > 0 {
		return Finished{}, errors.New("the project's files changed while the map was drawn; draw it again")
	}
	why := o.Wish
	if why == "" {
		why = "Drawn from the code"
	}
	r, err := p.book.Save(inward(drawn), before.Revision, why)
	if err != nil {
		return Finished{}, err
	}
	say(fmt.Sprintf("The map has %d parts and %d lines.", len(r.Map.Parts), len(r.Map.Lines)))
	return Finished{Engine: facts.Engine, Model: facts.Model, TokensIn: facts.In, TokensOut: facts.Out, Took: facts.Took, Revision: r.Number, Digest: r.Digest}, nil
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

func (p *Project) askInward(ctx context.Context, text string) <-chan create.Event {
	out := make(chan create.Event)
	reply, answer := p.converse(ctx, text)
	go func() {
		defer close(out)
		var questions []string
		defer func() { p.dropQuestions(questions) }()
		for e := range reply {
			if e.Kind == KindQuestion && answer != nil {
				e.Question = p.keepQuestion(ctx, e.Question, answer) // before the user can click
				questions = append(questions, e.Question.ID)
			}
			x := create.Event{Kind: string(e.Kind), Text: e.Text, Pass: e}
			if e.Kind == KindFinished {
				x.Engine, x.Model, x.In, x.Out = e.Finished.Engine, e.Finished.Model, e.Finished.TokensIn, e.Finished.TokensOut
			}
			send(ctx, out, x) // after a cancel, the reply is still read to its end
		}
	}()
	return out
}

// Conform holds the code at a commit against the newest accepted map; "" means
// the files as they are now.
func (p *Project) Conform(ctx context.Context, commit string) (Report, error) {
	r, err := p.book.Newest(true)
	if errors.Is(err, ErrNoMap) {
		return Report{}, errors.New("no map was accepted yet, so there is nothing to compare the code with")
	}
	if err != nil {
		return Report{}, err
	}
	list, uses, problems, err := p.code(ctx, commit)
	if err != nil {
		return Report{}, err
	}
	var in conform.Input
	for _, x := range r.Map.Parts {
		in.Parts = append(in.Parts, conform.Part{ID: x.ID, Name: x.Name, Parent: x.Parent, Files: x.Files})
	}
	for _, x := range r.Map.Lines {
		in.Lines = append(in.Lines, conform.Line{ID: x.ID, From: x.From, To: x.To, Stated: x.Stated})
	}
	for _, f := range list {
		in.Files = append(in.Files, conform.File{Path: f.Path, Source: f.Source, Other: f.Source && !links.Reads(f.Path) && !links.UsesNothing(f.Path)})
	}
	for _, u := range uses {
		in.Uses = append(in.Uses, conform.Use(u))
	}
	for _, x := range problems {
		in.Unread = append(in.Unread, conform.Finding{File: x.File, At: x.Line, Text: x.Text})
	}
	out := Report{Revision: r.Number, Commit: commit, Matches: true}
	for _, f := range conform.Compare(in) {
		out.Findings = append(out.Findings, Finding(f))
		out.Matches = out.Matches && f.Unknown
	}
	if commit == "" {
		p.mu.Lock()
		p.digest, p.last = r.Digest, out.Findings
		p.mu.Unlock()
	}
	return out, nil
}
