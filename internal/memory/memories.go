package memory

import (
	"errors"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/recall"
	"github.com/Zen1th53/marshal/internal/memory/remember"
)

var errNotConnected = errors.New("the memory of this project is not open")

// Connect gives this branch the store of the open project.
func (h *Head) Connect(n Needs) {
	n.Store = h.counted(n.Store)
	h.needs = n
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
	m, err := h.book.Propose(t.Title, t.Body, string(t.Kind), string(by), conversation, "")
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
	var kept map[string]Memory
	var waiting []Candidate
	for _, m := range list {
		c := Candidate{Memory: shown(m), Choices: []Choice{{keep, "Keep"}, {drop, "Drop"}}}
		if m.Replaces != "" {
			if kept == nil {
				_, kept, _ = h.kept() // one that cannot be read is not shown beside it
			}
			if old, ok := kept[m.Replaces]; ok {
				c.Replaces = &old
				// Not every window shows Replaces, and the user must know it before the click.
				c.Choices[0].Label = "Keep instead of “" + short(old.Title) + "”"
			}
		}
		waiting = append(waiting, c)
	}
	return waiting, err
}

// Choose carries out the choice that the user clicked for a candidate.
func (h *Head) Choose(id, choice string) error { return h.ChooseSeen(id, choice, time.Time{}) }

// short makes a title fit on a button.
func short(title string) string {
	if letters := []rune(title); len(letters) > 40 {
		return strings.TrimSpace(string(letters[:39])) + "…"
	}
	return title
}

// ChooseSeen is Choose for the candidate as the user saw it: seen is its Changed.
// When it was changed since then, nothing happens and the error says so.
func (h *Head) ChooseSeen(id, choice string, seen time.Time) error {
	if h.book == nil {
		return errNotConnected
	}
	switch choice {
	case keep:
		return h.book.Keep(id, seen)
	case drop:
		return h.book.Drop(id, seen)
	}
	return errors.New("this choice is not offered")
}

// Keep makes a candidate a memory. When it takes the place of a kept one, that one
// gets its text and the candidate goes. Only a click of the user may lead here.
func (h *Head) Keep(id string) error {
	if h.book == nil {
		return errNotConnected
	}
	return h.book.Keep(id, time.Time{})
}

// Drop removes a candidate.
func (h *Head) Drop(id string) error {
	if h.book == nil {
		return errNotConnected
	}
	return h.book.Drop(id, time.Time{})
}

// Edit changes a candidate, which then still waits, or a kept memory.
// The text it had stays in its History.
func (h *Head) Edit(id string, t Text) error { return h.EditSeen(id, t, time.Time{}) }

// EditSeen is Edit for the memory as the user saw it, as ChooseSeen.
func (h *Head) EditSeen(id string, t Text, seen time.Time) error {
	if h.book == nil {
		return errNotConnected
	}
	return h.book.Edit(id, t.Title, t.Body, string(t.Kind), seen)
}

// Delete removes a candidate or a kept memory with all its earlier texts. Its
// title stays in Gone.
func (h *Head) Delete(id string) error { return h.Forget(id, "", time.Time{}) }

// Forget is Delete with the user's reason, which may be empty, for the memory as
// the user saw it, as ChooseSeen.
func (h *Head) Forget(id, why string, seen time.Time) error {
	if h.book == nil {
		return errNotConnected
	}
	return h.book.Delete(id, why, seen)
}

// Search returns the kept memories that have all words of the text, the newest
// first, and every kept memory for an empty text.
func (h *Head) Search(text string) ([]Memory, error) {
	kept, byID, err := h.kept()
	return pick(recall.Search(kept, text), byID), err
}

// Recall returns the kept memories that fit a task or a question. Found.Text has
// at most limit characters, and says so when more fit than it has room for.
func (h *Head) Recall(task string, limit int) (Found, error) {
	kept, byID, err := h.kept()
	f := recall.ForTask(kept, task, limit)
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
	return recall.Introduce(kept, err == nil, limit), err
}

// ForSecond is ForNewSession for an engine session without the memory tools, such as
// that of the second of two models in a conversation, which only advises. It names no
// tool, and says that this model can save nothing.
func (h *Head) ForSecond(limit int) (string, error) {
	kept, _, err := h.kept()
	return recall.IntroduceWithoutTools(kept, limit), err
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
