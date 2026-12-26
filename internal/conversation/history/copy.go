package history

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/history/copies"
)

// Copy makes a new conversation with the turns of another one, all or those
// before a given one. change gives each turn's body for the copy, or nil to
// leave it out, and goesOn is Heading.GoesOn of the copy. The first conversation
// stays as it is. The heading is saved last, so that a copy in the list is a whole one.
func (b *Book) Copy(from, to, before string, now time.Time, goesOn json.RawMessage, change func(body []byte) []byte) (Heading, error) {
	h, err := b.heading(from)
	if err != nil {
		return Heading{}, err
	}
	made := Heading{ID: to, Title: shorten("Copy of " + h.Title), Last: now, Cleared: h.Cleared,
		CopyOf: append([]string{from}, h.CopyOf...), GoesOn: goesOn}
	bodies := map[string]Record{}
	for _, id := range h.Turns {
		r, found, err := b.store.Load(kindTurn, turnKey(from, id))
		if err != nil {
			return Heading{}, errRead
		}
		if !found {
			continue
		}
		if r.Data = change(r.Data); r.Data != nil {
			r.Key = turnKey(to, id)
			bodies[id] = r
		}
	}
	turns, found := copies.Turns(h.Turns, before, func(id string) bool { return bodies[id].Data == nil })
	if !found {
		return Heading{}, ErrNoTurn
	}
	for _, id := range turns {
		if b.store.Save(bodies[id]) != nil {
			for _, saved := range turns { // nothing would ever show them
				_ = b.store.Delete(kindTurn, turnKey(to, saved))
			}
			return Heading{}, errWrite
		}
		made.measure(id, len(bodies[id].Data))
	}
	made.Turns = turns
	return made, b.save(made)
}

// CopiedFrom returns the nearest conversation behind a copy that is still there, or "".
func (b *Book) CopiedFrom(conversation string) string {
	h, err := b.heading(conversation)
	if err != nil {
		return ""
	}
	for _, id := range h.CopyOf {
		if !errors.Is(b.Has(id), ErrUnknown) {
			return id
		}
	}
	return ""
}
