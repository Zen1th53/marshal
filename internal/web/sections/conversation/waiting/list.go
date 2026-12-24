package waiting

import (
	"slices"
	"strconv"
	"strings"
)

// Message is one message that waits. With is what goes with it.
type Message[T any] struct {
	ID       string
	Text     string
	With     T
	Held     bool // it goes only after the user lets it go on
	Now      bool // the user wants it sent before the others
	Tries    int  // how often it went out and came back
	Revision int  // goes up with every change of the text
}

// List is what waits, the next one first. The zero value is empty.
type List[T any] struct {
	all  []*Message[T]
	next int
}

const (
	gone    = "This message does not wait any more."
	changed = "This message has changed since then. Look at it again."
)

// Add puts a message at the end.
func (l *List[T]) Add(text string, with T) *Message[T] {
	l.next++
	m := &Message[T]{ID: "wait-" + strconv.Itoa(l.next), Text: text, With: with, Revision: 1}
	l.all = append(l.all, m)
	return m
}

// Return puts a message that came back before all others.
func (l *List[T]) Return(text string, with T, tries int) *Message[T] {
	m := l.Add(text, with)
	m.Tries = tries
	l.all = append([]*Message[T]{m}, l.all[:len(l.all)-1]...)
	return m
}

// All are the messages in their order.
func (l *List[T]) All() []*Message[T] { return slices.Clone(l.all) }

// Next is the message whose turn it is: one the user wants sent now, or else the
// first that is not held. Nil when there is none.
func (l *List[T]) Next() *Message[T] {
	var first *Message[T]
	for _, m := range l.all {
		if m.Now {
			return m
		}
		if first == nil && !m.Held {
			first = m
		}
	}
	return first
}

// Find gives the message as the user saw it, or says why not.
func (l *List[T]) Find(id string, revision int) (*Message[T], string) {
	for _, m := range l.all {
		if m.ID != id {
			continue
		}
		if m.Revision != revision {
			return nil, changed
		}
		return m, ""
	}
	return nil, gone
}

// Remove takes a message out.
func (l *List[T]) Remove(id string) {
	l.all = slices.DeleteFunc(l.all, func(m *Message[T]) bool { return m.ID == id })
}

// PutBack gives a message that was removed its place again, before the one with the ID
// next or at the end.
func (l *List[T]) PutBack(m *Message[T], next string) {
	at := slices.IndexFunc(l.all, func(other *Message[T]) bool { return other.ID == next })
	if at < 0 {
		at = len(l.all)
	}
	l.all = slices.Insert(l.all, at, m)
}

// Edit gives a message another text.
func (l *List[T]) Edit(id string, revision int, text string) string {
	m, why := l.Find(id, revision)
	if why != "" {
		return why
	}
	if strings.TrimSpace(text) == "" {
		return "Write a message first, or remove this one."
	}
	m.Text, m.Revision = text, m.Revision+1
	return ""
}

// Swap exchanges the places of two messages.
func (l *List[T]) Swap(a string, revisionA int, b string, revisionB int) string {
	first, why := l.Find(a, revisionA)
	if why != "" {
		return why
	}
	second, why := l.Find(b, revisionB)
	if why != "" {
		return why
	}
	i, j := slices.Index(l.all, first), slices.Index(l.all, second)
	l.all[i], l.all[j] = l.all[j], l.all[i]
	return ""
}

// Hold keeps everything back until the user lets it go on, except when a message
// is to go now: then its reply was stopped for it.
func (l *List[T]) Hold() {
	for _, m := range l.all {
		if m.Now {
			return
		}
	}
	for _, m := range l.all {
		m.Held = true
	}
}

// Release lets the named messages go on.
func (l *List[T]) Release(ids []string) {
	for _, m := range l.all {
		if slices.Contains(ids, m.ID) {
			m.Held = false
		}
	}
}
