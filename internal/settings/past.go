package settings

import (
	"bytes"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/settings/choices"
	"github.com/Zen1th53/marshal/internal/settings/history"
)

const changedOutside = "This setting differs from the last recorded change. If it is not what you want, choose again."

// booked is the name of the record with the history of a setting. Each has its
// own, so that two running Marshals do not overwrite each other's.
func booked(id string) string { return id + "-history" }

// wrote puts a change that was just saved into the history. When that fails the
// setting is saved all the same.
func (h *Head) wrote(inProject bool, id string, before, after []byte) {
	s := h.stores[inProject]
	if s.Get == nil || s.Put == nil {
		return
	}
	book, ok := h.book(inProject, id)
	if !ok {
		return
	}
	e := history.Entry{At: time.Now(), Was: h.say(inProject, id, before), Is: h.say(inProject, id, after), By: h.who}
	changed := !bytes.Equal(before, after) && !(empty(before) && empty(after))
	_ = s.Put(booked(id), book.Add(e, after, changed))
}

func empty(data []byte) bool { return data == nil || string(data) == "null" }

// say puts a saved value of one level into words.
func (h *Head) say(inProject bool, id string, data []byte) string {
	if empty(data) {
		if inProject && id != choices.TestCommand {
			return "The same as in every project"
		}
		return "The default"
	}
	if words := h.box.Say(id, data); words != "" {
		return words
	}
	return "Something that Marshal does not know"
}

// book reads the history of a setting in one level.
func (h *Head) book(inProject bool, id string) (history.Book, bool) {
	s := h.stores[inProject]
	if s.Get == nil {
		return history.Book{}, true
	}
	data, err := s.Get(booked(id))
	if err != nil {
		return history.Book{}, false
	}
	return history.Read(data)
}

// outside reports missing history and changes since the last recorded value.
func (h *Head) outside() map[string]string {
	look := func() map[string]string {
		found := map[string]string{}
		for _, id := range choices.IDs() {
			for inProject, s := range h.stores {
				if s.Get == nil {
					continue
				}
				book, ok := h.book(inProject, id)
				if !ok {
					found[id] = "Marshal could not read the history of this setting."
				} else if data, err := s.Get(id); err == nil && book.Outside(data) && found[id] == "" {
					found[id] = changedOutside
				}
			}
		}
		return found
	}
	found := look()
	if len(found) == 0 {
		return found
	}
	// Another running Marshal writes the value and its history one after the other.
	time.Sleep(20 * time.Millisecond)
	still := look()
	for id := range found {
		if still[id] != found[id] {
			delete(found, id)
		}
	}
	return found
}

// History returns the last changes of the settings, the newest first: the user's
// and those of this project, at most twenty of each setting. A change made outside
// Marshal is not among them; Setting.Note tells it.
func (h *Head) History() []Past {
	h.mu.Lock()
	defer h.mu.Unlock()
	var all []Past
	for _, id := range choices.IDs() {
		for inProject := range h.stores {
			book, _ := h.book(inProject, id)
			for _, e := range book.Entries {
				all = append(all, Past{At: e.At, Title: choices.Title(id), Was: e.Was, Is: e.Is, By: e.By, OnlyHere: inProject})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b Past) int { return b.At.Compare(a.At) })
	return all
}
