package work

import (
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/work/events"
)

const (
	eventsKind = "work-events"
	eventsKey  = "last"
)

// happened tells and keeps what happened; job is the id of the order, or empty.
func (h *Head) happened(job string, a about, text string) {
	h.noting.Lock()
	if all, err := h.lastEvents(); err == nil { // without it only the list for the chat lacks something
		_ = h.saveJSON(eventsKind, eventsKey, events.Add(all, events.Entry{At: time.Now(), Job: job, What: a.what, Run: a.run, Title: a.title, Text: text, Chat: a.chat}))
	}
	h.noting.Unlock()
	if h.needs.Happened != nil {
		h.needs.Happened(Happening{What: a.what, Run: a.run, Title: a.title, Text: text, Chat: a.chat})
	}
}

func (h *Head) lastEvents() (all []events.Entry, err error) {
	if _, err := h.loadJSON(eventsKind, eventsKey, &all); err != nil {
		return nil, errors.New("What happened could not be read.")
	}
	return all, nil
}
