package tree

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"slices"
	"strings"
	"sync"
)

//go:embed *.js *.css
var files embed.FS

func Files() fs.FS { return files }

// Needs follows the project across windows. Watch sends an initial snapshot
// and immutable replacements until cancellation. Act checks Version and the
// offered choice before acting and returns without waiting for an engine.
type Needs struct {
	Watch func(context.Context) <-chan State
	Act   func(context.Context, Action) error
}

// State contains only words for the screen and opaque keys for presses.
type State struct {
	Version                 int
	Offer                   Offer
	Progress, Failure       string
	Running, Stale, CanGrow bool
	CanPlan                 bool   // the current conversation has an order for a first tree
	StaleRun                string // run whose place must be chosen again
	Question                *Question
	Study                   *Study
	Chosen                  string
	Plan                    *Plan
	Suggestion              *Suggestion
}

type Offer struct {
	Show               bool
	Text, Study, Later string
}

type Study struct {
	Saved            bool // an earlier study kept in Architecture only
	Proposal         Proposal
	Findings, Limits []string
}

type Proposal struct {
	Summary, Choice, Leave, Ask, Why string
}

type Plan struct{ Text, Start, Change string }

type Question struct {
	Withdrawn              bool
	ID, Text, Reason, Plan string
	Choices                []Choice
}

type Choice struct{ ID, Label string }

type Suggestion struct {
	Question, Yes, No, Why string
	Choices                []Choice
}

// Action names a press on the current snapshot. The server supplies the lead.
type Action struct {
	Version, Revision                   int
	Kind, Question, Choice, Words, Part string
	Engine, Model, Effort               string
	Conversation, Turn                  string // saved message shown when planning
}

type Page struct {
	needs        Needs
	leads        func() (string, string, string)
	ctx          context.Context
	wg           sync.WaitGroup
	mu           sync.Mutex
	state        *State
	runningSince int
}

func New(n Needs, leads func() (string, string, string)) *Page {
	return &Page{needs: n, leads: leads}
}

func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx = ctx
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		updates := p.needs.Watch(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case s, ok := <-updates:
				if !ok {
					return
				}
				p.mu.Lock()
				if s.Question != nil && s.Question.Withdrawn {
					s.Question = nil
				}
				if s.Running && (p.state == nil || !p.state.Running) {
					p.runningSince = s.Version
				}
				p.state = &s
				p.mu.Unlock()
				changed()
			}
		}
	}()
}

func (p *Page) Wait()                        { p.wg.Wait() }
func (p *Page) Read(func(string) string) any { return nil }
func (p *Page) Frame() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *Page) Do(kind string, body json.RawMessage) any {
	var a Action
	refuse := func(text string) any { return map[string]string{"status": "refused", "text": text} }
	if json.Unmarshal(body, &a) != nil {
		return refuse("The request could not be read.")
	}
	p.mu.Lock()
	s := p.state
	// Progress can advance between drawing a button and receiving its click.
	// Keep Stop within this study and check the exact answer below.
	if s != nil && a.Version < s.Version && (kind == "answer" || kind == "stop" && a.Version >= p.runningSince) {
		a.Version = s.Version
	}
	p.mu.Unlock()
	a.Kind = kind
	if s == nil || s.Version != a.Version || !s.offers(a) {
		if kind == "answer" && (s == nil || s.Question == nil || s.Question.ID != a.Question) {
			return refuse("This question is no longer open.")
		}
		return refuse("This choice is not offered.")
	}
	a.Engine, a.Model, a.Effort = p.leads()
	if err := p.needs.Act(p.ctx, a); err != nil {
		return refuse(err.Error())
	}
	return map[string]string{"status": "done"}
}

// Reject a press that does not belong to the displayed decision. The root
// also checks that another window has not answered it in the meantime.
func (s State) offers(a Action) bool {
	has := func(choices []Choice) bool {
		return slices.ContainsFunc(choices, func(c Choice) bool { return c.ID == a.Choice })
	}
	switch a.Kind {
	case "stop":
		return s.Running
	case "answer":
		return s.Question != nil && s.Question.ID == a.Question && has(s.Question.Choices)
	}
	if s.Running {
		return false
	}
	switch a.Kind {
	case "plan":
		return a.Conversation != "" && a.Turn != "" && s.CanPlan && s.Plan == nil && s.Suggestion == nil && s.Question == nil
	case "study":
		return s.Offer.Study != "" || s.Study != nil
	case "later":
		return s.Offer.Show
	case "choose":
		return s.Study != nil && a.Choice != s.Chosen && (a.Choice == s.Study.Proposal.Choice || a.Choice == s.Study.Proposal.Leave)
	case "start", "change":
		return s.Plan != nil
	case "suggest":
		return s.CanGrow && s.Suggestion == nil && strings.TrimSpace(a.Words) != ""
	case "father":
		return s.Suggestion != nil && has(s.Suggestion.Choices)
	case "grow":
		return s.Suggestion != nil && len(s.Suggestion.Choices) == 0
	case "cancel":
		return s.Suggestion != nil
	}
	return false
}
