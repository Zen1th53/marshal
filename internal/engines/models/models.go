package models

import (
	"context"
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
	Close()
}

// Book keeps the lists. Open opens a session to ask.
type Book struct {
	Open func(ctx context.Context, engine string) (Source, error)

	mu    sync.Mutex
	pages map[string]*page
	last  map[string]List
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

// Forget makes the next Read ask the engine again.
func (b *Book) Forget(engine string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.pages, engine)
	delete(b.last, engine)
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
	items, current := source.Models()
	list := List{Current: current, Read: true}
	for _, item := range items {
		m := Model{Item: item}
		if _, now := source.Models(); now == item.ID || source.Choose(ctx, item.ID) == nil {
			m.Efforts, m.Effort = source.Efforts()
		}
		if err := ctx.Err(); err != nil {
			return List{}, err
		}
		list.Models = append(list.Models, m)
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
