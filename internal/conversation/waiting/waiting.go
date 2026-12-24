package waiting

import (
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
)

const kind = "waiting"

// The sentences a user can read.
var (
	ErrGone  = errors.New("This message does not wait any more.")
	errRead  = errors.New("The waiting messages could not be read.")
	errWrite = errors.New("The change could not be saved.")
)

// Item is one message. Body is opaque here.
type Item struct {
	ID   string          `json:"id"`
	Held bool            `json:"held,omitempty"` // it goes out only after a click
	Body json.RawMessage `json:"body"`
}

// Store keeps one record for each conversation.
type Store struct {
	Save   func(kind, key string, at time.Time, data []byte) error
	List   func(kind string) (map[string][]byte, error) // by key
	Delete func(kind, key string) error
}

// Line is what waits in all conversations.
type Line struct {
	store Store
	sent  func(conversation, id string) bool
	tell  func(conversation string)

	mu     sync.Mutex
	loaded bool
	all    map[string]*line
}

type line struct {
	items []Item
	// going is the item that was taken and is not known to be sent. It stays in
	// the record, so that a crash does not lose it.
	going *Item
	place int // where going stood
}

// New returns what waits in store. sent says whether an item became a turn, and
// tell is called after every change of what waits.
func New(store Store, sent func(conversation, id string) bool, tell func(conversation string)) *Line {
	return &Line{store: store, sent: sent, tell: tell, all: map[string]*line{}}
}

// load reads what an earlier Marshal left. Nobody may be there to see it go out,
// so it is held.
func (l *Line) load() error {
	if l.loaded {
		return nil
	}
	records, err := l.store.List(kind)
	if err != nil {
		return errRead
	}
	for conversation, data := range records {
		var items []Item
		if json.Unmarshal(data, &items) != nil {
			continue // one damaged record does not hide the others
		}
		items = slices.DeleteFunc(items, func(i Item) bool { return l.sent(conversation, i.ID) })
		for n := range items {
			items[n].Held = true
		}
		if len(items) > 0 {
			l.all[conversation] = &line{items: items}
		}
	}
	l.loaded = true
	return nil
}

// change changes the items of a conversation and saves them. When that fails,
// nothing has changed.
func (l *Line) change(conversation string, do func([]Item) ([]Item, error)) error {
	l.mu.Lock()
	err := l.load()
	if err == nil {
		err = l.changeLoaded(conversation, do)
	}
	l.mu.Unlock()
	if err == nil {
		l.tell(conversation)
	}
	return err
}

func (l *Line) changeLoaded(conversation string, do func([]Item) ([]Item, error)) error {
	now := l.all[conversation]
	if now == nil {
		now = &line{}
	}
	items, err := do(slices.Clone(now.items))
	if err != nil {
		return err
	}
	next := &line{items: items, going: now.going, place: min(now.place, len(items))}
	if err := l.save(conversation, next); err != nil {
		return err
	}
	l.all[conversation] = next
	return nil
}

func (l *Line) save(conversation string, now *line) error {
	items := now.items
	if now.going != nil {
		items = slices.Insert(slices.Clone(items), now.place, *now.going)
	}
	if len(items) == 0 {
		if l.store.Delete(kind, conversation) != nil {
			return errWrite
		}
		return nil
	}
	data, err := json.Marshal(items)
	if err != nil || l.store.Save(kind, conversation, time.Now(), data) != nil {
		return errWrite
	}
	return nil
}

func at(items []Item, id string) int {
	return slices.IndexFunc(items, func(i Item) bool { return i.ID == id })
}

// Add puts an item at the end, or before all others.
func (l *Line) Add(conversation string, item Item, first bool) error {
	return l.change(conversation, func(items []Item) ([]Item, error) {
		if first {
			return slices.Insert(items, 0, item), nil
		}
		return append(items, item), nil
	})
}

// Edit gives an item another body.
func (l *Line) Edit(conversation, id string, edit func(body json.RawMessage) (json.RawMessage, error)) error {
	return l.change(conversation, func(items []Item) ([]Item, error) {
		n := at(items, id)
		if n < 0 {
			return nil, ErrGone
		}
		body, err := edit(items[n].Body)
		items[n].Body = body
		return items, err
	})
}

// EditAll is Edit for every item. It does nothing where none waits.
func (l *Line) EditAll(conversation string, edit func(body json.RawMessage) json.RawMessage) error {
	if l.Count(conversation) == 0 {
		return nil
	}
	return l.change(conversation, func(items []Item) ([]Item, error) {
		for n := range items {
			items[n].Body = edit(items[n].Body)
		}
		return items, nil
	})
}

// Move puts an item in front of another one, or at the end when before is empty.
func (l *Line) Move(conversation, id, before string) error {
	return l.change(conversation, func(items []Item) ([]Item, error) {
		n := at(items, id)
		if n < 0 {
			return nil, ErrGone
		}
		if id == before {
			return items, nil
		}
		item := items[n]
		items = slices.Delete(items, n, n+1)
		to := len(items)
		if before != "" {
			if to = at(items, before); to < 0 {
				return nil, ErrGone
			}
		}
		return slices.Insert(items, to, item), nil
	})
}

// Remove takes an item out.
func (l *Line) Remove(conversation, id string) error {
	return l.change(conversation, func(items []Item) ([]Item, error) {
		n := at(items, id)
		if n < 0 {
			return nil, ErrGone
		}
		return slices.Delete(items, n, n+1), nil
	})
}

// Hold holds everything that waits now, or lets it go on. What is added later is
// not held.
func (l *Line) Hold(conversation string, held bool) error {
	if l.Count(conversation) == 0 {
		return nil
	}
	return l.change(conversation, func(items []Item) ([]Item, error) {
		for n := range items {
			items[n].Held = held
		}
		return items, nil
	})
}

// List returns what waits, in order.
func (l *Line) List(conversation string) ([]Item, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.load(); err != nil {
		return nil, err
	}
	if now := l.all[conversation]; now != nil {
		return slices.Clone(now.items), nil
	}
	return nil, nil
}

// Count is how many items wait. It is 0 when they cannot be read.
func (l *Line) Count(conversation string) int {
	items, _ := l.List(conversation)
	return len(items)
}

// Ready reports whether an item waits that may go out without a click.
func (l *Line) Ready(conversation string) bool {
	items, _ := l.List(conversation)
	return slices.ContainsFunc(items, func(i Item) bool { return !i.Held })
}

// Take takes the item with the id, also a held one, or without an id the first
// that is not held. Gone or Back has to follow before the next Take.
func (l *Line) Take(conversation, id string) (Item, bool, error) {
	item, taken, err := l.take(conversation, id)
	if taken {
		l.tell(conversation)
	}
	return item, taken, err
}

func (l *Line) take(conversation, id string) (Item, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.load(); err != nil {
		return Item{}, false, err
	}
	now := l.all[conversation]
	if now == nil || now.going != nil {
		return Item{}, false, nil
	}
	n := slices.IndexFunc(now.items, func(i Item) bool { return id == "" && !i.Held || id != "" && i.ID == id })
	if n < 0 {
		return Item{}, false, nil
	}
	item := now.items[n]
	now.going, now.place = &item, n
	now.items = slices.Delete(slices.Clone(now.items), n, n+1)
	return item, true, nil
}

// Gone says that the taken item was sent and is saved elsewhere.
func (l *Line) Gone(conversation string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := l.all[conversation]; now != nil && now.going != nil {
		now.going = nil
		// When this fails, the next start finds the item among the turns.
		_ = l.save(conversation, now)
	}
}

// Back puts the taken item back where it stood, held or not.
func (l *Line) Back(conversation string, held bool) {
	l.mu.Lock()
	now := l.all[conversation]
	back := now != nil && now.going != nil
	if back {
		item := *now.going
		item.Held = held
		now.going = nil
		now.items = slices.Insert(now.items, now.place, item)
		_ = l.save(conversation, now) // it never left the record
	}
	l.mu.Unlock()
	if back {
		l.tell(conversation)
	}
}

// Drop forgets everything that waits in a conversation.
func (l *Line) Drop(conversation string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.load(); err != nil {
		return err
	}
	if l.all[conversation] == nil {
		return nil
	}
	if l.store.Delete(kind, conversation) != nil {
		return errWrite
	}
	delete(l.all, conversation)
	return nil
}
