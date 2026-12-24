package remember

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Memory is a candidate until the user keeps it.
type Memory struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Body         string    `json:"body"`
	Kind         string    `json:"kind"`
	By           string    `json:"by"`
	Conversation string    `json:"conversation"`
	Kept         bool      `json:"kept"`
	Made         time.Time `json:"made"`
	Changed      time.Time `json:"changed"` // the last time it was kept or edited
}

// Record is a memory as the store has it.
type Record struct {
	Kind, Key string
	Bytes     []byte
	Time      time.Time
}

// Store keeps records. List can return what it could read together with an error.
type Store struct {
	Put    func(Record) error
	Get    func(kind, key string) (Record, bool, error)
	List   func(kind string) ([]Record, error)
	Delete func(kind, key string) error
}

const (
	recordKind   = "memory"
	longestTitle = 120  // characters
	longestBody  = 2000 // characters
)

var kinds = []string{"decision", "fact", "preference", "warning"}

var errGone = errors.New("this memory is no longer there")

// Book holds the candidates and the kept memories of one project. It keeps no
// copy of its own, because another process may add candidates to the same store.
type Book struct {
	Store Store
	mu    sync.Mutex // one change at a time
}

// All returns the candidates or the kept memories, the oldest first. Those that
// could be read are returned also with an error.
func (b *Book) All(kept bool) ([]Memory, error) {
	records, err := b.Store.List(recordKind)
	if err != nil {
		err = fmt.Errorf("the memories could not all be read: %w", err)
	}
	var list []Memory
	for _, r := range records {
		m, bad := read(r)
		switch {
		case bad == nil && m.Kept == kept:
			list = append(list, m)
		case bad != nil && err == nil: // one sentence is enough
			err = bad
		}
	}
	slices.SortStableFunc(list, func(x, y Memory) int { return x.Made.Compare(y.Made) })
	return list, err
}

// Propose adds a candidate. When the same text already waits or is kept, that one
// is returned and nothing is added.
func (b *Book) Propose(title, body, kind, by, conversation string) (Memory, error) {
	title, body, err := clean(title, body, kind)
	if err != nil {
		return Memory{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, kept := range []bool{true, false} {
		known, _ := b.All(kept) // one that cannot be read cannot be compared
		for _, m := range known {
			if strings.EqualFold(m.Title, title) && strings.EqualFold(m.Body, body) {
				return m, nil
			}
		}
	}
	id := make([]byte, 12)
	rand.Read(id) // never fails
	now := time.Now().UTC()
	m := Memory{
		ID: hex.EncodeToString(id), Title: title, Body: body, Kind: kind,
		By: by, Conversation: conversation, Made: now, Changed: now,
	}
	return m, b.save(m)
}

// Keep makes a candidate a memory. Keeping it twice is no error.
func (b *Book) Keep(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.get(id)
	if err != nil || m.Kept {
		return err
	}
	m.Kept, m.Changed = true, time.Now().UTC()
	return b.save(m)
}

// Drop removes a candidate. It does not touch a memory that is kept by now.
func (b *Book) Drop(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.get(id)
	if errors.Is(err, errGone) {
		return nil
	}
	if err != nil {
		return err
	}
	if m.Kept {
		return errors.New("this memory is already kept; delete it to remove it")
	}
	return b.remove(id)
}

// Edit changes the text of a candidate or a kept memory. A candidate still waits.
func (b *Book) Edit(id, title, body, kind string) error {
	title, body, err := clean(title, body, kind)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.get(id)
	if err != nil {
		return err
	}
	m.Title, m.Body, m.Kind, m.Changed = title, body, kind, time.Now().UTC()
	return b.save(m)
}

// Delete removes a candidate or a kept memory. One that is gone is no error.
func (b *Book) Delete(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.remove(id)
}

func (b *Book) get(id string) (Memory, error) {
	r, ok, err := b.Store.Get(recordKind, id)
	if err != nil {
		return Memory{}, fmt.Errorf("the memory could not be read: %w", err)
	}
	if !ok {
		return Memory{}, errGone
	}
	return read(r)
}

func (b *Book) save(m Memory) error {
	data, err := json.Marshal(m)
	if err == nil {
		err = b.Store.Put(Record{Kind: recordKind, Key: m.ID, Bytes: data, Time: m.Made})
	}
	if err != nil {
		return fmt.Errorf("the memory could not be saved: %w", err)
	}
	return nil
}

func (b *Book) remove(id string) error {
	if err := b.Store.Delete(recordKind, id); err != nil {
		return fmt.Errorf("the memory could not be removed: %w", err)
	}
	return nil
}

func read(r Record) (Memory, error) {
	var m Memory
	if json.Unmarshal(r.Bytes, &m) != nil || m.ID != r.Key {
		return Memory{}, errors.New("a saved memory is damaged and cannot be read")
	}
	return m, nil
}

// clean checks a memory's text. It takes out signs that a window does not show
// or that turn the text around, because the user must see all that they keep.
func clean(title, body, kind string) (string, string, error) {
	visible := func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}
	title = strings.Join(strings.Fields(strings.Map(visible, strings.ToValidUTF8(title, ""))), " ")
	body = strings.TrimSpace(strings.Map(visible, strings.ToValidUTF8(body, "")))
	switch {
	case title == "":
		return "", "", errors.New("the title is empty")
	case body == "":
		return "", "", errors.New("the text is empty")
	case utf8.RuneCountInString(title) > longestTitle:
		return "", "", fmt.Errorf("the title is longer than %d characters", longestTitle)
	case utf8.RuneCountInString(body) > longestBody:
		return "", "", fmt.Errorf("the text is longer than %d characters", longestBody)
	case !slices.Contains(kinds, kind):
		return "", "", errors.New("the kind must be one of: " + strings.Join(kinds, ", "))
	}
	return title, body, nil
}
