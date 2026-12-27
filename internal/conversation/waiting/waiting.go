package waiting

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
	"unicode/utf8"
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
	Turn string          `json:"turn,omitempty"` // the reply this message may have joined
	ID   string          `json:"id"`
	Held bool            `json:"held,omitempty"` // it goes out only after a click
	Body json.RawMessage `json:"body"`
}

// Store keeps one record for each conversation.
type Store struct {
	Save   func(kind, key string, at time.Time, data []byte) error
	Load   func(kind, key string) ([]byte, bool, error)
	Delete func(kind, key string) error
}

// Line is what waits in all conversations.
type Line struct {
	store Store
	sent  func(conversation string, item Item) (bool, error)
	tell  func(conversation string)

	mu      sync.Mutex
	records map[string][]byte
	all     map[string]*line
}

type line struct {
	items   []Item
	pending []Item // additions awaiting the final turn save
	// going is the item that was taken and is not known to be sent. It stays in
	// the record, so that a crash does not lose it.
	going *Item
	place int // where going stood
}

// New returns what waits in store. sent says whether an item became a turn, and
// tell is called after every change of what waits.
func New(store Store, sent func(conversation string, item Item) (bool, error), tell func(conversation string)) *Line {
	return &Line{store: store, sent: sent, tell: tell, records: map[string][]byte{}, all: map[string]*line{}}
}

// load reads what an earlier Marshal left. Nobody may be there to see it go out,
// so it is held.
func (l *Line) load(conversation string) error {
	data, found, err := l.store.Load(kind, conversation)
	if err != nil {
		return errRead
	}
	if previous, known := l.records[conversation]; known {
		if found != (previous != nil) || !bytes.Equal(previous, data) {
			return errors.New("The waiting messages changed elsewhere. Reopen the project before changing them.")
		}
		return nil
	}
	if found {
		var items []Item
		if !utf8.Valid(data) || json.Unmarshal(data, &items) != nil || items == nil {
			return errRead
		}
		seen := map[string]bool{}
		held := items[:0]
		for _, item := range items {
			if item.ID == "" || seen[item.ID] {
				return errRead
			}
			seen[item.ID] = true
			sent, err := l.sent(conversation, item)
			if err != nil {
				return errRead
			}
			if !sent {
				item.Held, item.Turn = true, ""
				held = append(held, item)
			}
		}
		l.all[conversation] = &line{items: held}
	}
	l.records[conversation] = data
	return nil
}

// change changes the items of a conversation and saves them. When that fails,
// nothing has changed.
func (l *Line) change(conversation string, do func([]Item) ([]Item, error)) error {
	l.mu.Lock()
	err := l.load(conversation)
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
	next := &line{pending: now.pending, items: items, going: now.going, place: min(now.place, len(items))}
	if err := l.save(conversation, next); err != nil {
		return err
	}
	l.all[conversation] = next
	return nil
}

func (l *Line) save(conversation string, now *line) error {
	// Delivery callbacks also save after releasing the lock for an engine call.
	if err := l.load(conversation); err != nil {
		return err
	}
	items := now.items
	if now.going != nil {
		items = slices.Insert(slices.Clone(items), now.place, *now.going)
	}
	if len(now.pending) != 0 {
		items = slices.Concat(items, now.pending)
	}
	if len(items) == 0 {
		if l.store.Delete(kind, conversation) != nil {
			return errWrite
		}
		l.records[conversation] = nil
		return nil
	}
	data, err := json.Marshal(items)
	if err != nil || l.store.Save(kind, conversation, time.Now(), data) != nil {
		return errWrite
	}
	l.records[conversation] = data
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
func (l *Line) EditAll(conversation string, edit func(*Item)) error {
	if items, err := l.List(conversation); err != nil || len(items) == 0 {
		return err
	}
	return l.change(conversation, func(items []Item) ([]Item, error) {
		for n := range items {
			edit(&items[n])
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
	l.mu.Lock()
	err := l.load(conversation)
	now := l.all[conversation]
	if err != nil && !held || now == nil || len(now.items) == 0 && now.going == nil {
		l.mu.Unlock()
		return err
	}
	next := *now
	next.items = slices.Clone(now.items)
	for n := range next.items {
		next.items[n].Held = held
	}
	if now.going != nil {
		item := *now.going
		item.Held = held
		next.going = &item
	}
	if err == nil {
		err = l.save(conversation, &next)
	}
	// A stop takes effect even when the disk is full. Releasing it must succeed first.
	if held || err == nil {
		l.all[conversation] = &next
	}
	l.mu.Unlock()
	if held || err == nil {
		l.tell(conversation)
	}
	return err
}

// List returns what waits, in order.
func (l *Line) List(conversation string) ([]Item, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.load(conversation); err != nil {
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
	if err := l.load(conversation); err != nil {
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
	going := item
	going.Held = false // an explicit send releases a previous hold
	now.going, now.place = &going, n
	now.items = slices.Delete(slices.Clone(now.items), n, n+1)
	return item, true, nil
}

// Mark records the possible destination before asking the engine to add a message.
func (l *Line) Mark(conversation, turn string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.all[conversation]
	if now == nil || now.going == nil {
		return ErrGone
	}
	now.going.Turn = turn
	return l.save(conversation, now)
}

// Added frees the line for another addition. The record still holds both.
func (l *Line) Added(conversation string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.all[conversation]
	if now == nil || now.going == nil { // the conversation was deleted during delivery
		return
	}
	now.pending = append(now.pending, *now.going)
	now.going = nil
}

// Finish releases additions after the final save. If it failed, only an
// earlier saved copy of the addition can justify removing it.
func (l *Line) Finish(conversation string, saved bool) {
	l.mu.Lock()
	now := l.all[conversation]
	restored := false
	if now != nil && len(now.pending) != 0 {
		for _, item := range now.pending {
			if saved {
				continue
			}
			if sent, err := l.sent(conversation, item); err != nil || !sent {
				item.Turn, item.Held = "", true
				now.items = append(now.items, item)
				restored = true
			}
		}
		now.pending = nil
		_ = l.save(conversation, now) // load also checks the saved turn
	}
	l.mu.Unlock()
	if restored {
		l.tell(conversation)
	}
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
		item.Turn = ""
		item.Held = item.Held || held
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
	if err := l.load(conversation); err != nil {
		return err
	}
	if l.all[conversation] == nil {
		return nil
	}
	if l.store.Delete(kind, conversation) != nil {
		return errWrite
	}
	delete(l.records, conversation)
	delete(l.all, conversation)
	return nil
}
