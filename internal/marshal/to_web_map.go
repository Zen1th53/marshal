package marshal

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/web"
)

// mapOfWeb is what the Web window's Architecture needs, answered by the
// architecture branch; nothing when this folder cannot have a map.
func (r *root) mapOfWeb() web.MapNeeds {
	m := r.mapped
	if m == nil {
		return web.MapNeeds{}
	}
	type lookup = func(ctx context.Context, text string, offset int) (web.MapAnswer, error)
	look := func(ask func(context.Context, string, architecture.Page) (architecture.Answer, error)) lookup {
		return func(ctx context.Context, text string, offset int) (web.MapAnswer, error) {
			return toWebAnswer(ask(ctx, text, architecture.Page{Offset: offset}))
		}
	}
	return web.MapNeeds{
		Indexed: m.Indexed,
		Index: func(ctx context.Context) <-chan web.IndexLine {
			return relay(r.index(ctx), func(p architecture.Progress) web.IndexLine { return web.IndexLine(p) })
		},
		Show: func(l web.MapLook) (web.Drawing, error) {
			r.earlierMap()
			d, err := m.Show(architecture.Look(l))
			return toWebDrawing(d), webMapError(err)
		},
		ShowAt: func(revision int, l web.MapLook) (web.Drawing, error) {
			d, err := m.ShowAt(revision, architecture.Look(l))
			return toWebDrawing(d), webMapError(err)
		},
		Restore: func(revision int) error { return webMapError(m.Restore(revision)) },
		Functions: func() (map[string][]web.PartFunction, error) {
			all, err := m.Functions()
			out := map[string][]web.PartFunction{}
			for part, list := range all {
				out[part] = convert(list, func(f architecture.Function) web.PartFunction { return web.PartFunction(f) })
			}
			return out, webMapError(err)
		},
		Logic: func() ([]web.Course, error) {
			all, err := m.Logic()
			return convert(all, func(f architecture.PartFlow) web.Course {
				return web.Course{Name: f.Name, Parts: []string{f.Part},
					Steps: convert(f.Steps, func(s architecture.FlowStep) web.CourseStep {
						return web.CourseStep{ID: s.ID, Name: s.Name, Kind: s.Kind, Who: s.Who}
					}),
					Ways: convert(f.Moves, func(w architecture.Move) web.CourseWay { return web.CourseWay(w) })}
			}), webMapError(err)
		},
		History: func() ([]web.MapRevision, error) {
			r.earlierMap()
			all, err := m.History()
			return convert(all, func(v architecture.Revision) web.MapRevision {
				return web.MapRevision{Number: v.Number, Made: v.Made.Format(time.RFC3339), Why: drawnBy(v.Why, v.DrawnBy), Accepted: v.Accepted, Parts: v.Parts, Lines: v.Lines}
			}), webMapError(err)
		},
		Create: func(ctx context.Context, wish string) <-chan web.MapEvent {
			return relay(r.drawMap(ctx, wish), toWebMapEvent)
		},
		CreateWith: func(ctx context.Context, wish string, who web.MapBuilder) <-chan web.MapEvent {
			return relay(r.drawMapWith(ctx, wish, toMapWorker(who)), toWebMapEvent)
		},
		Answer: m.Answer,
		Accept: func(revision int, digest string) error { return webMapError(m.Accept(revision, digest)) },
		Point: func(ctx context.Context, s web.Selection, sentence string) (web.Pointed, error) {
			p, err := m.Point(ctx, architecture.Selection(s), sentence)
			return web.Pointed{Text: p.Text, Gone: p.Gone}, webMapError(err)
		},
		Conform: func(ctx context.Context, commit string) (web.MapReport, error) {
			report, err := m.Conform(ctx, commit)
			return toWebReport(report), webMapError(err)
		},
		ReadPart: func(ctx context.Context, part string) <-chan web.MapEvent {
			return relay(r.readPart(ctx, part), toWebMapEvent)
		},
		ReadPartWith: func(ctx context.Context, part string, who web.MapBuilder) <-chan web.MapEvent {
			return relay(r.readPartWith(ctx, part, toMapWorker(who)), toWebMapEvent)
		},
		Inside: func(part string) (web.MapPartRead, bool, error) {
			in, found, err := m.Inside(part)
			return web.MapPartRead{Made: in.Made, Old: in.Old}, found, webMapError(err)
		},
		LastReport: func(ctx context.Context) (web.MapReport, bool, error) {
			last, found, err := m.LastReport(ctx)
			return toWebReport(last), found, webMapError(err)
		},
		Problems: func() ([]web.MapProblem, error) {
			all, err := m.Problems()
			return convert(all, func(p architecture.Problem) web.MapProblem {
				return web.MapProblem{ID: p.ID, Finding: web.MapFinding(p.Finding), State: p.State, Since: p.Since}
			}), webMapError(err)
		},
		PlanProblem: func(id string, planned bool) error { return webMapError(m.PlanProblem(id, planned)) },
		Builders: func() (map[string]web.MapBuilder, error) {
			all, err := m.Builders()
			out := map[string]web.MapBuilder{}
			for part, who := range all {
				out[part] = web.MapBuilder{Engine: toWebEngineID(who.Engine), Model: who.Model, Effort: who.Effort}
			}
			return out, webMapError(err)
		},
		ChooseBuilder: func(part string, who web.MapBuilder) error {
			return webMapError(m.ChooseBuilder(part, architecture.Builder{Engine: fromWebEngineID(who.Engine), Model: who.Model, Effort: who.Effort}))
		},
		Find:    look(m.Find),
		Uses:    look(m.Uses),
		Search:  look(m.Search),
		Related: look(m.Related),
		Overview: func(ctx context.Context, offset int) (web.MapAnswer, error) {
			return toWebAnswer(m.Overview(ctx, architecture.Page{Offset: offset}))
		},
		Lines: func(file string, from, to int) (web.MapPlace, error) {
			p, err := m.Lines(file, from, to)
			return web.MapPlace(p), err
		},
	}
}

// drawnBy says behind the reason of a revision who drew it.
func drawnBy(why string, by architecture.DrawnBy) string {
	for _, name := range []string{by.Engine, by.Model} {
		if name != "" {
			why += " · " + name
		}
	}
	return why
}

func toWebReport(r architecture.Report) web.MapReport {
	return web.MapReport{Matches: r.Matches, Made: r.Made, Old: r.Old,
		Findings: convert(r.Findings, func(f architecture.Finding) web.MapFinding { return web.MapFinding(f) })}
}

// webMapError says in the Web window's own words what it tells apart.
func webMapError(err error) error {
	switch {
	case errors.Is(err, architecture.ErrNoMap):
		return web.ErrNoMap
	case errors.Is(err, architecture.ErrMapChanged):
		return web.ErrMapChanged
	}
	return err
}

func toWebAnswer(a architecture.Answer, err error) (web.MapAnswer, error) {
	return web.MapAnswer{Total: a.Total, Next: a.Next, Note: a.Note,
		Places: convert(a.Places, func(p architecture.Place) web.MapPlace { return web.MapPlace(p) })}, err
}

func toWebDrawing(d architecture.Drawing) web.Drawing {
	return web.Drawing{
		Revision: d.Revision, Digest: d.Digest, Title: d.Title, Accepted: d.Accepted,
		Parts: convert(d.Parts, func(b architecture.Box) web.MapBox {
			return web.MapBox{ID: b.ID, Name: b.Name, Does: b.Does, Files: b.Files, Inner: b.Inner}
		}),
		Lines: convert(d.Lines, func(l architecture.Edge) web.MapLine {
			return web.MapLine{ID: l.ID, From: l.From, To: l.To, Label: l.Label, FromPart: l.FromPart, ToPart: l.ToPart, Stated: l.Stated}
		}),
		Areas: convert(d.Areas, func(g architecture.Group) web.MapArea { return web.MapArea{ID: g.ID, Name: g.Name, Parts: g.Parts} }),
	}
}

var toWebMapKind = map[architecture.Kind]string{
	architecture.KindText:     web.MapTextPiece,
	architecture.KindThinking: web.MapThinking,
	architecture.KindActivity: web.MapActivityStep,
	architecture.KindQuestion: web.MapAsked,
	architecture.KindFinished: web.MapFinished,
	architecture.KindFailed:   web.MapFailed,
	architecture.KindProgress: web.MapProgress,
}

func toWebMapEvent(e architecture.Event) web.MapEvent {
	return web.MapEvent{
		Kind: toWebMapKind[e.Kind], Text: e.Text, On: e.Thinking.On, Activity: web.MapActivity(e.Activity),
		Question: web.MapQuestion{ID: e.Question.ID, Text: e.Question.Text,
			Choices: convert(e.Question.Choices, func(c architecture.Choice) web.MapChoice { return web.MapChoice(c) })},
	}
}

func toMapWorker(who web.MapBuilder) architecture.Worker {
	return architecture.Worker{Engine: fromWebEngineID(who.Engine), Model: who.Model, Effort: who.Effort}
}
