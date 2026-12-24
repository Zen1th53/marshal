package memory

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Needs is what this section needs from outside. Each may be nil: then the
// section, or the button, is not offered. A list can be good although there is
// an error; the error is then shown above it.
type Needs struct {
	// Waiting are the proposals that wait for the user.
	Waiting func() ([]Candidate, error)
	// Choose answers a proposal with the ID of one of its choices.
	Choose func(id, choice string) error
	// Search finds kept memories; "" gives all, the newest first.
	Search func(text string) ([]Memory, error)
	// Propose makes a proposal in the user's name. Kind is one of the kinds below.
	Propose func(title, body, kind string) error
	Edit    func(id, title, body, kind string) error
	Delete  func(id string) error
}

// The kinds of a memory.
const (
	Decision   = "decision"
	Fact       = "fact"
	Preference = "preference"
	Warning    = "warning"
)

// Memory is one memory.
type Memory struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Body         string    `json:"body"`
	Kind         string    `json:"kind"`
	By           string    `json:"by"`           // "user" or "agent"
	Conversation string    `json:"conversation"` // where it was proposed; may be empty
	Made         time.Time `json:"made"`
	Changed      time.Time `json:"changed"`
}

// Candidate is a proposal with its answers.
type Candidate struct {
	Memory
	Choices []Choice `json:"choices"`
	// Replaces is the kept memory whose place it takes; nil when there is none.
	Replaces *Memory `json:"replaces"`
}

// Choice is one answer.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Page keeps what waits for the user.
type Page struct {
	needs   Needs
	ctx     context.Context
	changed func()
	running sync.WaitGroup

	asking  sync.Mutex // one question to the store at a time, so the last answer counts
	mu      sync.Mutex
	waiting []Candidate
	trouble string
	version int // grows when the kept memories may have changed
}

// New makes the page.
func New(needs Needs) *Page { return &Page{needs: needs, changed: func() {}} }

// Begin asks what waits.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx, p.changed = ctx, changed
	p.Again()
}

// Wait returns when nothing of the page runs any more.
func (p *Page) Wait() { p.running.Wait() }

// Again asks once more, beside the page: the engine's tools run in another
// process, which tells nobody.
func (p *Page) Again() {
	if p.needs.Waiting == nil || p.ctx.Err() != nil {
		return
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		p.ask()
		p.changed()
	}()
}

func (p *Page) ask() {
	if p.needs.Waiting == nil {
		return
	}
	p.asking.Lock()
	defer p.asking.Unlock()
	waiting, err := p.needs.Waiting()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trouble = ""
	if err != nil {
		p.trouble = err.Error()
	}
	p.waiting = waiting
	p.version++
}

// Frame is what the page draws.
func (p *Page) Frame() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.needs
	return map[string]any{
		"ready": n.Waiting != nil || n.Search != nil, "waiting": append([]Candidate{}, p.waiting...), "trouble": p.trouble, "version": p.version,
		"can": map[string]bool{"choose": n.Choose != nil, "propose": n.Propose != nil, "edit": n.Edit != nil, "delete": n.Delete != nil},
	}
}

// Read finds kept memories.
func (p *Page) Read(ask func(string) string) any {
	if p.needs.Search == nil {
		return map[string]any{"entries": []Memory{}}
	}
	found, err := p.needs.Search(ask("find"))
	trouble := ""
	if err != nil {
		trouble = err.Error()
	}
	return map[string]any{"entries": append([]Memory{}, found...), "trouble": trouble}
}

// Do carries out one press.
func (p *Page) Do(action string, body json.RawMessage) any {
	var q struct {
		ID     string `json:"id"`
		Choice string `json:"choice"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		Kind   string `json:"kind"`
	}
	err := json.Unmarshal(body, &q)
	n := p.needs
	switch {
	case err != nil:
		err = errors.New("The request could not be read.")
	case action == "reload":
	case action == "choose" && n.Choose != nil:
		err = n.Choose(q.ID, q.Choice)
	case action == "propose" && n.Propose != nil:
		err = n.Propose(q.Title, q.Body, q.Kind)
	case action == "edit" && n.Edit != nil:
		err = n.Edit(q.ID, q.Title, q.Body, q.Kind)
	case action == "delete" && n.Delete != nil:
		err = n.Delete(q.ID)
	default:
		err = errors.New("This is not offered here.")
	}
	p.ask()
	p.changed()
	if err != nil {
		return map[string]any{"status": "refused", "text": err.Error()}
	}
	return map[string]any{"status": "done"}
}

// Waiting are the names of the memories that wait for the user's word.
func (p *Page) Waiting() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, m := range p.waiting {
		name := m.Title
		if name == "" {
			name = "A memory"
		}
		out = append(out, name)
	}
	return out
}
