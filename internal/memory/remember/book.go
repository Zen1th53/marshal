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

	"github.com/Zen1th53/marshal/internal/memory/remember/past"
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

	Replaces string      `json:"replaces,omitempty"` // the kept memory whose place a candidate takes
	Past     []past.Step `json:"past,omitempty"`     // what happened to it, the oldest first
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
	longestWhy   = 300  // characters
)

var kinds = []string{"decision", "fact", "preference", "warning"}

var (
	errGone     = errors.New("this memory is no longer there")
	errAnswered = errors.New("this proposal was already answered")
	errStale    = errors.New("this memory was changed in the meantime; look at it again first")
)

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

// Propose adds a candidate, which can take the place of a kept memory. When the
// same text already waits or is kept, that one is returned and nothing is added.
func (b *Book) Propose(title, body, kind, by, conversation, replaces string) (Memory, error) {
	title, body, err := Clean(title, body, kind)
	if err != nil {
		return Memory{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, kept := range []bool{true, false} {
		known, _ := b.All(kept) // one that cannot be read cannot be compared
		for _, m := range known {
			if !sameText(m, title, body) {
				continue
			}
			if !m.Kept && replaces != "" && m.Replaces != replaces { // said only now
				m.Replaces, m.Changed = replaces, after(m.Changed)
				return m, b.save(m)
			}
			return m, nil
		}
	}
	now := time.Now().UTC()
	m := Memory{
		ID: newID(), Title: title, Body: body, Kind: kind,
		By: by, Conversation: conversation, Made: now, Changed: now, Replaces: replaces,
		Past: []past.Step{{What: past.Proposed, At: now, By: by, Conversation: conversation}},
	}
	return m, b.save(m)
}

// Keep makes a candidate a memory. Keeping it twice is no error. One that takes
// the place of a kept memory becomes the text of that one, so there is never a
// moment with both. seen is the Changed that the user saw, or zero to not check.
func (b *Book) Keep(id string, seen time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.get(id)
	if errors.Is(err, errGone) && !b.wasForgotten(id) {
		return errAnswered
	}
	if err != nil || m.Kept {
		return err
	}
	if stale(m, seen) {
		return errStale
	}
	if m.Replaces != "" {
		old, err := b.get(m.Replaces)
		if err == nil && old.Kept {
			if err := b.rewrite(old, m, past.Replaced); err != nil {
				return err
			}
			return b.remove(id)
		}
		if err != nil && !errors.Is(err, errGone) {
			return err
		}
		m.Replaces = "" // the user forgot it in the meantime
	}
	m.Kept, m.Changed = true, after(m.Changed)
	m.Past = past.Add(m.Past, past.Step{What: past.Kept, At: m.Changed})
	return b.save(m)
}

// Drop removes a candidate. It does not touch a memory that is kept by now, and
// says so when the candidate took the place of one.
func (b *Book) Drop(id string, seen time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.get(id)
	if errors.Is(err, errGone) {
		if !b.wasForgotten(id) {
			return errAnswered
		}
		return nil
	}
	if err != nil {
		return err
	}
	if m.Kept {
		return errors.New("this memory is already kept; delete it to remove it")
	}
	if stale(m, seen) {
		return errStale
	}
	return b.forget(m, "")
}

// Edit changes the text of a candidate or a kept memory. A candidate still waits.
// seen is as in Keep.
func (b *Book) Edit(id, title, body, kind string, seen time.Time) error {
	title, body, err := Clean(title, body, kind)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.get(id)
	if err != nil {
		return err
	}
	if stale(m, seen) {
		return errStale
	}
	return b.rewrite(m, Memory{Title: title, Body: body, Kind: kind, By: m.By, Conversation: m.Conversation}, past.Changed)
}

// BringBack gives a memory the text again that it had before the step of that time.
func (b *Book) BringBack(id string, before time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.get(id)
	if err != nil {
		return err
	}
	for _, s := range m.Past {
		if s.At.Equal(before) && s.Title != "" {
			return b.rewrite(m, Memory{Title: s.Title, Body: s.Body, Kind: s.Kind, By: m.By, Conversation: m.Conversation}, past.BroughtBack)
		}
	}
	return errors.New("this earlier text is no longer there")
}

// rewrite gives a memory another text and keeps the one it had, in one save.
func (b *Book) rewrite(m, to Memory, what string) error {
	if m.Title == to.Title && m.Body == to.Body && m.Kind == to.Kind {
		return nil
	}
	now := after(m.Changed)
	m.Past = past.Add(m.Past, past.Step{
		What: what, At: now, By: to.By, Conversation: to.Conversation,
		Title: m.Title, Body: m.Body, Kind: m.Kind,
	})
	m.Title, m.Body, m.Kind, m.By, m.Conversation, m.Changed = to.Title, to.Body, to.Kind, to.By, to.Conversation, now
	return b.save(m)
}

// after is now, and always later than the last change, so that Changed tells two
// states of a memory apart.
func after(last time.Time) time.Time {
	now := time.Now().UTC()
	if !now.After(last) {
		now = last.Add(time.Microsecond)
	}
	return now
}

func stale(m Memory, seen time.Time) bool { return !seen.IsZero() && !seen.Equal(m.Changed) }

func sameText(m Memory, title, body string) bool {
	return strings.EqualFold(m.Title, title) && strings.EqualFold(m.Body, body)
}

func newID() string {
	id := make([]byte, 12)
	rand.Read(id) // never fails
	return hex.EncodeToString(id)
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

// Clean checks a memory's text. It takes out signs that a window does not show
// or that turn the text around, because the user must see all that they keep.
func Clean(title, body, kind string) (string, string, error) {
	title = strings.Join(strings.Fields(visible(title)), " ")
	body = strings.TrimSpace(visible(body))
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

func visible(text string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
}
