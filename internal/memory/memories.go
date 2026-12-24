package memory

import (
	"errors"

	"github.com/Zen1th53/marshal/internal/memory/recall"
	"github.com/Zen1th53/marshal/internal/memory/remember"
)

var errNotConnected = errors.New("the memory of this project is not open")

// Connect gives this branch the store of the open project.
func (h *Head) Connect(n Needs) {
	put, get, list := n.Store.Put, n.Store.Get, n.Store.List
	h.book = &remember.Book{Store: remember.Store{
		Put: func(r remember.Record) error { return put(Record(r)) },
		Get: func(kind, key string) (remember.Record, bool, error) {
			r, ok, err := get(kind, key)
			return remember.Record(r), ok, err
		},
		List: func(kind string) ([]remember.Record, error) {
			records, err := list(kind)
			var converted []remember.Record
			for _, r := range records {
				converted = append(converted, remember.Record(r))
			}
			return converted, err
		},
		Delete: n.Store.Delete,
	}}
}

// Propose adds a candidate, which waits for the user. When the same text already
// waits or is kept, that memory is returned instead.
func (h *Head) Propose(t Text, by Proposer, conversation string) (Memory, error) {
	if h.book == nil {
		return Memory{}, errNotConnected
	}
	m, err := h.book.Propose(t.Title, t.Body, string(t.Kind), string(by), conversation)
	return shown(m), err
}

const (
	keep = "keep"
	drop = "drop"
)

// Waiting returns the candidates, the oldest first. Those that could be read are
// returned also with an error.
func (h *Head) Waiting() ([]Candidate, error) {
	if h.book == nil {
		return nil, errNotConnected
	}
	list, err := h.book.All(false)
	var waiting []Candidate
	for _, m := range list {
		waiting = append(waiting, Candidate{shown(m), []Choice{{keep, "Keep"}, {drop, "Drop"}}})
	}
	return waiting, err
}

// Choose carries out the choice that the user clicked for a candidate.
func (h *Head) Choose(id, choice string) error {
	switch choice {
	case keep:
		return h.Keep(id)
	case drop:
		return h.Drop(id)
	}
	return errors.New("this choice is not offered")
}

// Keep makes a candidate a memory. Only a click of the user may lead here.
func (h *Head) Keep(id string) error {
	if h.book == nil {
		return errNotConnected
	}
	return h.book.Keep(id)
}

// Drop removes a candidate.
func (h *Head) Drop(id string) error {
	if h.book == nil {
		return errNotConnected
	}
	return h.book.Drop(id)
}

// Edit changes a candidate, which then still waits, or a kept memory.
func (h *Head) Edit(id string, t Text) error {
	if h.book == nil {
		return errNotConnected
	}
	return h.book.Edit(id, t.Title, t.Body, string(t.Kind))
}

// Delete removes a candidate or a kept memory.
func (h *Head) Delete(id string) error {
	if h.book == nil {
		return errNotConnected
	}
	return h.book.Delete(id)
}

// Search returns the kept memories that have all words of the text, the newest
// first, and every kept memory for an empty text.
func (h *Head) Search(text string) ([]Memory, error) {
	kept, byID, err := h.kept()
	return pick(recall.Search(kept, text), byID), err
}

// Recall returns the kept memories that fit a task or a question. Found.Text has
// at most limit characters.
func (h *Head) Recall(task string, limit int) (Found, error) {
	kept, byID, err := h.kept()
	f := recall.Fit(kept, task, limit)
	return Found{pick(f.Memories, byID), f.Text, f.Left}, err
}

// ForNewConversation returns the text to put in front of the first message, with
// at most limit characters; "" when there is nothing to say.
func (h *Head) ForNewConversation(limit int) (string, error) {
	kept, _, err := h.kept()
	return recall.Block(kept, limit), err
}

// ForNewSession returns the text for the first message of an engine session that
// has the memory tools: when to use them, also while nothing is kept, and what
// ForNewConversation gives. It has at most limit characters. It is good also with
// an error.
func (h *Head) ForNewSession(limit int) (string, error) {
	kept, _, err := h.kept()
	return recall.Introduce(kept, limit), err
}

// kept returns the kept memories as recall takes them, and by ID as they are.
func (h *Head) kept() ([]recall.Memory, map[string]Memory, error) {
	if h.book == nil {
		return nil, nil, errNotConnected
	}
	list, err := h.book.All(true)
	var kept []recall.Memory
	byID := map[string]Memory{}
	for _, m := range list {
		kept = append(kept, recall.Memory{ID: m.ID, Title: m.Title, Body: m.Body, Kind: m.Kind, Changed: m.Changed})
		byID[m.ID] = shown(m)
	}
	return kept, byID, err
}

func pick(found []recall.Memory, byID map[string]Memory) []Memory {
	var list []Memory
	for _, m := range found {
		list = append(list, byID[m.ID])
	}
	return list
}

func shown(m remember.Memory) Memory {
	return Memory{
		ID: m.ID, Text: Text{m.Title, m.Body, Kind(m.Kind)},
		By: Proposer(m.By), Conversation: m.Conversation,
		Kept: m.Kept, Made: m.Made, Changed: m.Changed,
	}
}
