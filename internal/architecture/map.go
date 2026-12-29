package architecture

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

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
	return p.withAccepted(outward(r))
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
	return p.withAccepted(outward(r))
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
	m := Map{imports: r.Map.Imports, Revision: r.Number, Digest: r.Digest, Made: r.Made, Accepted: r.Accepted, Title: r.Map.Title}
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

// PartFiles names the files of a part of the newest map: with those of the parts in it, or its
// own alone. "" stands for the whole map, as in Show. The list is never nil.
func (p *Project) PartFiles(part string, own bool) ([]string, error) {
	m, err := p.Map()
	if err != nil {
		return nil, err
	}
	// A part that is gone is said as Show says it.
	if _, err := draw(m, Look{Inside: part}); err != nil {
		return nil, err
	}
	names := []string{}
	in := map[string]bool{part: true}
	for grew := !own; grew; {
		grew = false
		for _, x := range m.Parts {
			if in[x.Parent] && !in[x.ID] {
				in[x.ID], grew = true, true
			}
		}
	}
	for _, x := range m.Parts {
		if in[x.ID] {
			names = append(names, x.Files...)
		}
	}
	slices.Sort(names)
	return names, nil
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
		x.Label = m.lineLabel(x)
		in.Lines = append(in.Lines, show.Line(x))
	}
	for _, x := range m.Areas {
		in.Areas = append(in.Areas, show.Area(x))
	}
	d, err := show.Draw(in, l.Inside)
	if err != nil {
		return Drawing{}, err
	}
	out := Drawing{AcceptedBreaks: m.AcceptedBreaks, Revision: m.Revision, Digest: m.Digest, Title: m.Title, Accepted: m.Accepted}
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

// Point turns a selection and the user's sentence into exact places, to be looked at.
// A selection made on another revision is ErrPlaceChanged. What goes to an engine or a
// worker comes from ResolvePlace.
func (p *Project) Point(ctx context.Context, s Selection, sentence string) (Pointed, error) {
	m, err := p.Map()
	if err != nil {
		return Pointed{}, err
	}
	return p.describe(ctx, m, s, sentence)
}

func (m Map) lineLabel(l Line) string {
	if evidence := m.imports[l.ID]; evidence != "" && evidence != l.Label {
		return evidence + " (engine description: " + l.Label + ")"
	}
	return l.Label
}

func pointMap(m Map) point.Map {
	in := point.Map{Revision: m.Revision, Digest: m.Digest}
	for _, x := range m.Parts {
		in.Parts = append(in.Parts, point.Part{ID: x.ID, Name: x.Name, Does: x.Does, Parent: x.Parent, Files: x.Files})
	}
	for _, x := range m.Lines {
		in.Lines = append(in.Lines, point.Line{ID: x.ID, From: x.From, To: x.To, Label: m.lineLabel(x), Stated: x.Stated, Package: x.Package})
	}
	return in
}

func (p *Project) describe(ctx context.Context, m Map, s Selection, sentence string) (Pointed, error) {
	in := pointMap(m)
	chosen := point.Selection(s)
	among, err := point.Files(in, chosen)
	if errors.Is(err, point.ErrChanged) {
		return Pointed{}, ErrPlaceChanged
	}
	if err != nil {
		return Pointed{}, err
	}
	var uses []point.Use
	if chosen.OnlyLines() {
		tree, err := p.files(ctx, "")
		if err != nil {
			return Pointed{}, err
		}
		_, found, _, err := scanCode(ctx, tree)
		if err != nil {
			return Pointed{}, err
		}
		owner := map[string]string{}
		for _, x := range m.Parts {
			for _, f := range x.Files {
				owner[f] = x.ID
			}
		}
		inside, _, err := scanSplit(ctx, tree, owner)
		if err != nil {
			return Pointed{}, err
		}
		found = append(found, inside...)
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
	return Pointed{Gone: r.Gone, Text: r.Text}, nil
}

// CreateWith drafts the map with an engine's help, or revises the newest one when
// there is one. wish is the user's sentence and may be empty. The new revision is
// kept but not accepted. When the engine draws the same map again there is no new one,
// and the Text of the last event says so. A question in the stream waits for Answer.
// Only one map is drawn at a time. who is the engine and the model that the user chose
// for it; an empty one stands for that of Needs.Who.
func (p *Project) CreateWith(ctx context.Context, wish string, who Worker) <-chan Event {
	return p.stream(ctx, func(tell func(Event)) (Finished, string, error) { return p.create(ctx, wish, who, tell) })
}

// stream runs one piece of work with an engine. It refuses a second one, for example
// after a second press. work returns the facts and what the user has to know at the
// end, mostly "".
func (p *Project) stream(ctx context.Context, work func(tell func(Event)) (Finished, string, error)) <-chan Event {
	return p.streamOr(ctx, Event{Kind: KindFailed, Text: "a map of this project is being drawn already, or a part of it is being read"}, work)
}

func (p *Project) streamOr(ctx context.Context, busy Event, work func(tell func(Event)) (Finished, string, error)) <-chan Event {
	out := make(chan Event, 16)
	go func() {
		defer close(out)
		p.mu.Lock()
		if p.busy {
			p.mu.Unlock()
			end(out, busy)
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

func (p *Project) create(ctx context.Context, wish string, who Worker, tell func(Event)) (Finished, string, error) {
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
	inputs, err := files.Folder(ctx, p.folder)
	if err != nil {
		return Finished{}, "", err
	}
	inputs.Watch()
	list, uses, problems, err := scanCode(ctx, inputs)
	if err != nil {
		return Finished{}, "", err
	}
	if len(list) == 0 {
		return Finished{}, "", errors.New("the project has no files yet")
	}
	source := sources(list)
	o := create.Order{Source: source, Wish: strings.TrimSpace(wish)}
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
		for _, line := range before.Lines {
			if line.Stated {
				b.Lines = append(b.Lines, create.Line(line))
			}
		}
		o.Before = b
	}
	say(fmt.Sprintf("Found %d files. %s divides them into parts.", len(list), named(who)))
	begun := time.Now()
	var facts Finished
	drawn, err := create.Draft(ctx, o, create.Needs{
		Ask: func(ctx context.Context, text string) (string, error) { return p.reply(ctx, ask, text, &facts, pass) },
		Check: func(m create.Map) []string {
			return revisions.Check(inward(m), source)
		},
		Tell: say,
	})
	if err != nil {
		return Finished{}, "", err
	}
	facts.Took = time.Since(begun)
	draft := inward(drawn)
	if err := drawSplit(ctx, inputs, &draft); err != nil {
		return Finished{}, "", err
	}
	// The engine took its time; files may have come or gone meanwhile.
	tree, err := files.Folder(ctx, p.folder)
	if err != nil {
		return Finished{}, "", err
	}
	if same, err := inputs.Matches(ctx, tree, readable); err != nil {
		return Finished{}, "", err
	} else if !same {
		return Finished{}, "", errors.New("the project's files changed while the map was drawn; draw it again")
	}
	why := o.Wish
	if why == "" {
		why = "Drawn from the code"
	}
	draft.Limit = strings.TrimSpace(strings.Join(drawn.Omissions, " ") + " " + mapLimit(list, problems))
	if draft.Limit != "" {
		why += ". " + draft.Limit
	}
	r, err := p.book.Save(draft, before.Revision, why, revisions.By{Engine: facts.Engine, Model: facts.Model})
	if err != nil {
		return Finished{}, "", err
	}
	note := ""
	if r.Number == before.Revision {
		note = same(r, Worker{EngineName: facts.Engine, ModelName: facts.Model})
	} else {
		stated, inside := 0, 0
		for _, line := range r.Map.Lines {
			if line.Stated {
				stated++
			} else if line.Package {
				inside++
			}
		}
		counts := fmt.Sprintf("Parts: %d. Connections from imports: %d. Other stated connections: %d.", len(r.Map.Parts), len(r.Map.Lines)-stated-inside, stated)
		if inside > 0 {
			counts += fmt.Sprintf(" Uses inside one package: %d.", inside)
		}
		say(counts)
	}
	if drawn.NoConnections {
		say("The engine supplied no connections. I checked the imports in the code.")
	}
	if draft.Limit != "" {
		say(draft.Limit)
	}
	return facts, note, nil
}

// drawSplit adds the uses between parts that share a Go package, which has no
// imports of its own files.
func drawSplit(ctx context.Context, tree *files.Tree, m *revisions.Map) error {
	uses, split, err := scanSplit(ctx, tree, owners(m.Parts))
	if err != nil {
		return err
	}
	var parts []create.Part
	for _, x := range m.Parts {
		parts = append(parts, create.Part(x))
	}
	var inside []create.Use
	for _, u := range uses {
		inside = append(inside, create.Use{From: u.From, Name: u.Name, To: u.To, Package: true})
	}
	for _, l := range create.Lines(parts, inside) {
		// What the engine stated about these two parts is seen in the code now.
		if i := slices.IndexFunc(m.Lines, func(x revisions.Line) bool { return x.Stated && x.From == l.From && x.To == l.To }); i >= 0 {
			l.Label = m.Lines[i].Label + " (" + l.Label + ")"
			m.Lines = slices.Delete(m.Lines, i, i+1)
		}
		m.Lines = append(m.Lines, revisions.Line(l))
	}
	m.Split = split
	return nil
}

// owners names the part of every file on a map.
func owners(parts []revisions.Part) map[string]string {
	out := map[string]string{}
	for _, x := range parts {
		for _, f := range x.Files {
			out[f] = x.ID
		}
	}
	return out
}

// mapLimit says what the lines of a map do not show: files that were read but not to the end of
// their imports are named, and code that is not read for imports is counted by its kind.
func mapLimit(list []files.File, problems []links.Problem) string {
	var unclear, said []string
	for _, p := range problems {
		unclear = append(unclear, p.File)
	}
	if slices.Sort(unclear); len(unclear) > 0 {
		unclear = slices.Compact(unclear)
		more := ""
		if len(unclear) > 5 {
			more = fmt.Sprintf(" and %d more", len(unclear)-5)
			unclear = unclear[:5]
		}
		said = append(said, "Some imports could not be followed in "+strings.Join(unclear, ", ")+more+".")
	}
	kinds, others, read := map[string]int{}, 0, false
	for _, f := range list {
		read = read || f.Source && links.Reads(f.Path)
		if f.Source && !links.Reads(f.Path) && !links.UsesNothing(f.Path) {
			kind := strings.ToLower(path.Ext(f.Path))
			if strings.HasSuffix(f.Path, ".min.js") {
				kind = ".min.js"
			} else if links.Reads("x" + kind) {
				kind = path.Ext(f.Path) // only the ending in capitals is not read
			}
			kinds[kind]++
			others++
		}
	}
	if others > 0 {
		names := slices.SortedFunc(maps.Keys(kinds), func(a, b string) int { return cmp.Or(kinds[b]-kinds[a], strings.Compare(a, b)) })
		if len(names) > 4 {
			names = append(names[:4], "others")
		}
		files, their := "files are", "their"
		if others == 1 {
			files, their = "file is", "its"
		}
		more, too := "", ""
		if read {
			more, too = "more ", " too,"
		}
		said = append(said, fmt.Sprintf("Lines are read from Go, JavaScript, TypeScript, Python, Vue and Svelte; %d %scode %s on the map%s without lines of %s own (%s).", others, more, files, too, their, strings.Join(names, ", ")))
	}
	return strings.Join(said, " ")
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
	out := revisions.Map{Imports: m.Imports, Exact: true, Title: m.Title}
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
