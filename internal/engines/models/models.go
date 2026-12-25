package models

import (
	"context"
	"slices"
	"sync"
	"time"
)

// fresh is how long a list is shown again without asking the engine.
const fresh = time.Hour

// Item is a model or an effort level.
type Item struct{ ID, Name, About string }

// Model is one model with the levels that it has.
type Model struct {
	Item
	Efforts []Item // empty when the model has none
	Effort  string // the one it starts with
}

// List is what an engine offers, and what it takes when nothing is chosen.
type List struct {
	Models  []Model
	Current string
	Read    bool // the engine has told it
}

// Source is an open session that no message is sent to. The engine tells the
// levels only of the model that is set, so each model is set once.
type Source interface {
	Models() (all []Item, current string)
	Efforts() (all []Item, current string)
	Choose(ctx context.Context, model string) error
	// Carries says that the level stays when the model is changed, where the other one has it.
	Carries() bool
	Close()
}

// Book keeps the lists. Open opens a session to ask.
type Book struct {
	Open func(ctx context.Context, engine string) (Source, error)

	mu    sync.Mutex
	pages map[string]*page
	last  map[string]List
	soon  map[string]List
}

type page struct {
	mu   sync.Mutex // held while the engine is asked, so that it is asked once
	list List
	at   time.Time
}

// Last is the list that was read last, also while the engine is asked again. It
// is empty before that.
func (b *Book) Last(engine string) List {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.last[engine]
}

// Start is what a session tells without a question: every model by its name, and the levels
// of the one that is set.
func Start(s Source) List {
	items, current := s.Models()
	list := List{Current: current, Read: true}
	for _, item := range items {
		m := Model{Item: item}
		if item.ID == current {
			m.Efforts, m.Effort = s.Efforts()
		}
		list.Models = append(list.Models, m)
	}
	return list
}

// Tell keeps what is known of a list that is not read yet. What was known before stays.
func (b *Book) Tell(engine string, list List) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.soon[engine].Models) == 0 {
		b.learned(engine, list)
	}
}

// learned needs mu.
func (b *Book) learned(engine string, list List) {
	if b.soon == nil {
		b.soon = map[string]List{}
	}
	list.Models = slices.Clone(list.Models)
	b.soon[engine] = list
}

// Soon is what is known of the list of an engine while it is being read. The levels of a
// model that was not asked about yet are missing.
func (b *Book) Soon(engine string) List {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.soon[engine]
}

// Forget makes the next Read ask the engine again.
func (b *Book) Forget(engine string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.pages, engine)
	delete(b.last, engine)
	delete(b.soon, engine)
}

// Read returns the list of an engine. The error is the one of Open, or the end of
// ctx.
func (b *Book) Read(ctx context.Context, engine string) (List, error) {
	b.mu.Lock()
	p := b.pages[engine]
	if p == nil {
		p = &page{}
		if b.pages == nil {
			b.pages = map[string]*page{}
		}
		b.pages[engine] = p
	}
	b.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.at.IsZero() && time.Since(p.at) < fresh {
		return p.list, nil
	}
	source, err := b.Open(ctx, engine)
	if err != nil {
		return List{}, err
	}
	defer source.Close()
	list := Start(source)
	_, first := source.Efforts()
	for i := range list.Models {
		m := &list.Models[i]
		if _, now := source.Models(); now == m.ID || source.Choose(ctx, m.ID) == nil {
			m.Efforts, m.Effort = source.Efforts()
			// It can still have the level of the model asked before, which lacks the first one.
			if source.Carries() && slices.ContainsFunc(m.Efforts, func(e Item) bool { return e.ID == first }) {
				m.Effort = first
			}
		}
		if err := ctx.Err(); err != nil {
			return List{}, err
		}
		b.mu.Lock()
		b.learned(engine, list)
		b.mu.Unlock()
	}
	if len(list.Models) > 0 {
		p.list, p.at = list, time.Now()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(list.Models) > 0 || len(b.last[engine].Models) == 0 {
		if b.last == nil {
			b.last = map[string]List{}
		}
		b.last[engine] = list
	}
	return list, nil
}
