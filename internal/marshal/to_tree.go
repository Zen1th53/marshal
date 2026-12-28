package marshal

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// The cards about the project's tree in both windows, answered by branches.go.

func (r *root) treeOfWeb() web.TreeNeeds {
	if r.mapped == nil {
		return web.TreeNeeds{}
	}
	return web.TreeNeeds{
		Watch: func(ctx context.Context) <-chan web.TreeState { return relayUntil(ctx, r.watchTree(ctx), toWebTree) },
		Act: func(ctx context.Context, a web.TreeAction) error {
			switch a.Kind {
			case "study":
				// The page may be closed meanwhile; the study goes on until it is stopped.
				events, err := r.studyTree(r.life, architecture.Worker{Engine: fromWebEngineID(a.Engine), Model: a.Model, Effort: a.Effort})
				if err == nil {
					r.beside.Go(func() {
						for range events {
						}
					})
				}
				return err
			case "later":
				return r.deferStudy(a.Version)
			case "stop":
				r.stopStudy()
				return nil
			case "answer":
				return r.answerStudy(a.Question, a.Choice)
			case "choose":
				return r.chooseTree(a.Version, a.Choice)
			case "plan":
				return r.planLast(a.Version, a.Conversation, a.Turn)
			case "start":
				return r.startTree(a.Version)
			case "change":
				return r.changePlan(a.Version)
			case "suggest":
				return r.suggest(a.Version, a.Words, a.Part, a.Revision)
			case "father":
				return r.suggest(a.Version, "", a.Choice, 0)
			case "grow":
				return r.growSuggested(a.Version, work.EngineChoice{Engine: fromWebEngineID(a.Engine), Model: a.Model, Effort: a.Effort})
			case "cancel":
				return r.dropSuggestion(a.Version)
			}
			return errors.New("This is not offered here.")
		},
	}
}

func toWebTree(s standing) web.TreeState {
	out := web.TreeState{Version: s.Version, Offer: web.TreeOffer{Show: s.Offer.Show, Text: s.Offer.Text, Study: s.Offer.Study, Later: s.Offer.Later},
		Progress: s.Progress, Failure: s.Failure, Running: s.Running, Stale: s.StaleRun != "", StaleRun: s.StaleRun, CanGrow: s.Held, CanPlan: s.Said, Chosen: s.Choice}
	if q := s.Question; q != nil {
		out.Question = &web.TreeQuestion{ID: q.ID, Text: q.Text, Reason: q.Reason, Plan: q.Plan,
			Choices: convert(q.Choices, func(c architecture.Choice) web.TreeChoice { return web.TreeChoice{ID: c.ID, Label: c.Label} })}
	}
	if x := s.Study; x != nil {
		out.Study = &web.TreeStudy{Saved: s.Saved, Findings: findingsOf(x), Limits: x.Limits, Proposal: web.TreeProposal{
			Summary: x.Proposal.Summary, Choice: x.Proposal.Choice, Leave: x.Proposal.Leave, Ask: x.Proposal.Ask, Why: x.Proposal.Why}}
	}
	if p := s.Plan; p != nil {
		out.Plan = &web.TreePlan{Text: p.Text, Start: p.Start, Change: p.Change}
	}
	if g := s.Suggestion; g != nil {
		out.Suggestion = &web.TreeSuggestion{Question: g.Question, Yes: g.Yes, No: g.No, Why: sentence(g.Why),
			Choices: convert(g.Choices, func(c architecture.Choice) web.TreeChoice { return web.TreeChoice{ID: c.ID, Label: c.Label} })}
	}
	return out
}

func findingsOf(s *architecture.Study) []string {
	return convert(s.Findings, func(f architecture.TreeFinding) string { return f.String() })
}

func (r *root) treeOfTerminal() terminal.Tree {
	if r.mapped == nil {
		return terminal.Tree{}
	}
	return terminal.Tree{
		Open: func(context.Context) (terminal.TreeState, error) {
			r.lookAtTree(nil)
			s := r.treeNow()
			out := terminal.TreeState{Offer: terminal.StudyOffer{Text: s.Offer.Text, Study: s.Offer.Study, Later: s.Offer.Later, Show: s.Offer.Show},
				CanPlan: s.CanPlan, Choice: s.Choice, Plan: toTerminalPlan(s)}
			if x := s.Study; x != nil {
				p := x.Proposal
				out.Study = &terminal.Study{Version: s.StudySince, Summary: p.Summary, Choice: p.Choice, Leave: p.Leave, Ask: p.Ask, Why: p.Why, Findings: findingsOf(x), Limits: x.Limits}
			}
			return out, nil
		},
		DeferStudy: func(context.Context) error { return r.deferStudy(0) },
		Study: func(ctx context.Context) <-chan terminal.Event {
			events, err := r.studyTree(ctx, architecture.Worker{})
			if err != nil {
				out := make(chan terminal.Event, 1)
				out <- terminal.Event{Kind: terminal.Failed, Text: err.Error()}
				close(out)
				return out
			}
			return some(context.Background(), events, func(e architecture.Event) (terminal.Event, bool) { return toTerminalStudy(ctx, e) })
		},
		Answer: func(_ context.Context, question, choice string) error { return r.answerStudy(question, choice) },
		Choose: func(_ context.Context, version int, choice string) error { return r.chooseTree(version, choice) },
		Start:  func(_ context.Context, version int) error { return r.startTree(version) },
		Suggest: func(ctx context.Context, feature, part string) (terminal.TreeSuggestion, error) {
			s, err := r.suggestBranch(ctx, feature, part, 0)
			return terminal.TreeSuggestion{Address: s.Address, Question: s.Question, Yes: s.Yes, No: s.No, Why: sentence(s.Why),
				Choices: convert(s.Choices, func(c architecture.Choice) terminal.QuestionChoice {
					return terminal.QuestionChoice{ID: c.ID, Label: c.Label}
				})}, err
		},
		Grow: func(_ context.Context, address, feature string) error {
			return r.clicked(0, func(ctx context.Context, _ standing) error {
				return r.growAndBuild(ctx, address, feature, work.EngineChoice{})
			})
		},
		Map: r.mapOfTerminal,
		Join: func(_ context.Context, run, decision, join string, connect bool) error {
			return r.joinBranch(run, decision, join, connect)
		},
		UndoJoin:    func(_ context.Context, run, decision string) error { return r.undoJoin(run, decision) },
		ChoosePlace: r.choosePart,
	}
}

// mapOfTerminal is a map in words: the branches below each other, and which maps were before.
func (r *root) mapOfTerminal(_ context.Context, revision int) (terminal.TreeMap, error) {
	r.earlierMap()
	m, err := r.mapped.Map()
	if err == nil && revision > 0 && revision != m.Revision {
		m, err = r.mapped.MapAt(revision)
	}
	if errors.Is(err, architecture.ErrNoMap) {
		return terminal.TreeMap{}, errors.New("There is no map of this project yet.")
	}
	if err != nil {
		return terminal.TreeMap{}, plainly(err)
	}
	out := terminal.TreeMap{}
	lines := []string{m.Title}
	var below func(parent string, deep int)
	below = func(parent string, deep int) {
		for _, x := range m.Parts {
			if x.Parent == parent && deep < 20 {
				lines = append(lines, strings.Repeat("  ", deep)+strings.TrimSuffix(x.Name+": "+x.Does, ": "))
				out.Parts = append(out.Parts, terminal.QuestionChoice{ID: x.ID, Label: x.Name})
				below(x.ID, deep+1)
			}
		}
	}
	below("", 1)
	for _, b := range m.AcceptedBreaks {
		lines = append(lines, b.String())
	}
	out.Text = strings.Join(lines, "\n") + linksInWords(m)
	all, err := r.mapped.History()
	if err != nil {
		return out, plainly(err)
	}
	slices.SortFunc(all, func(a, b architecture.Revision) int { return cmp.Compare(b.Number, a.Number) })
	for _, v := range all {
		if v.Number != m.Revision {
			out.Earlier = append(out.Earlier, terminal.TreeRevision{Revision: v.Number, Title: cmp.Or(v.Why, "The project")})
		}
	}
	return out, nil
}

func toTerminalPlan(s standing) *terminal.TreePlan {
	if s.Plan == nil {
		return nil
	}
	return &terminal.TreePlan{Version: s.PlanSince, Text: s.Plan.Text, Start: s.Plan.Start, Change: s.Plan.Change}
}

func toTerminalStudy(ctx context.Context, e architecture.Event) (terminal.Event, bool) {
	switch e.Kind {
	case architecture.KindProgress:
		return terminal.Event{Kind: terminal.Progress, Text: e.Text}, true
	case architecture.KindQuestion:
		return terminal.Event{Kind: terminal.Question, QuestionID: e.Question.ID, Text: e.Question.Text, Reason: e.Question.Reason, Plan: e.Question.Plan,
			Choices: convert(e.Question.Choices, func(c architecture.Choice) terminal.QuestionChoice {
				return terminal.QuestionChoice{ID: c.ID, Label: c.Label, No: c.No}
			})}, true
	case architecture.KindWithdrawn:
		return terminal.Event{Kind: terminal.Question, QuestionID: e.Question.ID, Withdrawn: true}, true
	case architecture.KindFinished:
		return terminal.Event{Kind: terminal.Finished, Text: "The project is studied."}, true
	case architecture.KindFailed:
		if ctx.Err() != nil {
			return terminal.Event{Kind: terminal.Finished, Stopped: true, Text: "Stopped."}, true
		}
		return terminal.Event{Kind: terminal.Failed, Text: sentence(e.Text)}, true
	}
	return terminal.Event{}, false
}

func toWebTreeCheck(c *keptCheck) *web.TreeCheck {
	if c == nil {
		return nil
	}
	return &web.TreeCheck{Fixing: c.Fixing, Refused: c.Refused, Unclear: c.Unclear, First: c.First, Limits: c.Limits,
		Findings: convert(c.Findings, func(f checkFinding) web.TreeFinding { return web.TreeFinding(f) })}
}

func toTerminalTreeCheck(c *keptCheck) *terminal.TreeCheck {
	if c == nil {
		return nil
	}
	return &terminal.TreeCheck{Refused: c.Refused, Unclear: c.Unclear, First: c.First, Limits: c.Limits,
		Findings: convert(c.Findings, func(f checkFinding) terminal.TreeFinding { return terminal.TreeFinding(f) })}
}

// withPlan marks the events of a reply that plans the first tree, for the terminal window.
func (r *root) withPlan(one func(conversation.Event) terminal.Event) func(conversation.Event) terminal.Event {
	return func(e conversation.Event) terminal.Event {
		out := one(e)
		if e.Voice == conversation.SeatSecond || !r.planOf(e.Conversation) {
			return out
		}
		switch {
		case e.Kind == conversation.Finished && !e.Stopped:
			if plan := toTerminalPlan(r.treeNow()); plan != nil {
				out.TreePlan, out.Text = plan, treePlanned
			}
		case e.Kind == conversation.Progress || e.Kind == conversation.Failed:
			out.TreePlan = &terminal.TreePlan{}
		}
		return out
	}
}

// linksInWords are the links of a map, and apart from them what only the engine has said.
func linksInWords(m architecture.Map) string {
	names := map[string]string{}
	for _, p := range m.Parts {
		names[p.ID] = p.Name
	}
	var read, stated string
	for _, l := range m.Lines {
		line := "\n  " + names[l.From] + " → " + names[l.To]
		if l.Label != "" {
			line += ": " + l.Label
		}
		if l.Stated {
			stated += line
		} else {
			read += line
		}
	}
	if read != "" {
		read = "\n\nLinks in the code" + read
	}
	if stated != "" {
		stated = "\n\nSaid by the engine, not found in the code" + stated
	}
	return read + stated
}
