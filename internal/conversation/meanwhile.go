package conversation

import (
	"encoding/json"
	"slices"
	"sync"

	"github.com/Zen1th53/marshal/internal/conversation/history"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
)

// meanwhile keeps on the disk what has come of a turn that still runs. It is what Open finds
// when Marshal ends before the turn does. Both models of a turn write here, each its own part.
type meanwhile struct {
	saver reply.Saver[Turn]
	err   error // written by the saver, read only after Wait

	mu   sync.Mutex
	turn Turn
}

// saves begins with a turn as it was saved first. then gets each state after it was saved.
func (h *Head) saves(conversation string, t Turn, then func(Turn)) *meanwhile {
	w := &meanwhile{turn: t}
	w.saver = reply.NewSaver(func(t Turn) {
		body, err := json.Marshal(t)
		if err == nil {
			// An error is told at the end, when the whole turn cannot be saved either.
			err = h.book.Renew(conversation, history.Turn{ID: t.ID, Sent: t.Facts.Sent, Body: body})
			if err == nil {
				then(t)
			}
		}
		w.err = err
	})
	return w
}

// lead saves the turn without the reply of the second model.
func (w *meanwhile) lead(t Turn) {
	t.Reply, t.Notes = slices.Clone(t.Reply), slices.Clone(t.Notes)
	w.mu.Lock()
	defer w.mu.Unlock()
	t.SecondReply = w.turn.SecondReply
	w.turn = t
	w.saver.Offer(w.turn)
}

// second saves the reply of the second model.
func (w *meanwhile) second(r SecondReply) {
	r.Reply, r.Notes = slices.Clone(r.Reply), slices.Clone(r.Notes)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.turn.SecondReply = &r
	w.saver.Offer(w.turn)
}

// leadSoFar saves what has come of a reply that is not over. t has what came before it.
func (live *running) leadSoFar(t Turn, notes []string, now reply.Result) {
	t.Reply = slices.Concat(t.Reply, convertParts(now.Parts, live.given))
	t.Notes = slices.Concat(t.Notes, notes, now.Notes)
	if now.Mode != "" {
		t.PermissionMode = now.Mode
	}
	if now.Steps != nil {
		t.Steps = steps(now.Steps)
	}
	live.saved.lead(t)
}

// soFar is leadSoFar for the second model.
func (a *adviser) soFar(notes []string, now reply.Result) {
	r := a.came
	r.Notes, r.Reply = slices.Concat(r.Notes, notes, now.Notes), slices.Concat(r.Reply, a.parts(now))
	if now.Steps != nil {
		r.Steps = steps(now.Steps)
	}
	a.live.saved.second(r)
}
