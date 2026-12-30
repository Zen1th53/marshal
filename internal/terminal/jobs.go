package terminal

import (
	"context"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// Work that was not begun in this window: ordered in the chat, or in another window. It
// becomes a job like the others, without taking the screen, so that its questions can be
// answered here.

// jobsEvery is how often the window asks what is at work.
const jobsEvery = 2 * time.Second

func (w *window) followJobs() {
	if w.needs.Work.Jobs == nil || w.needs.Work.Watch == nil {
		return
	}
	w.stream(func(ctx context.Context) {
		every := time.NewTicker(jobsEvery)
		defer every.Stop()
		for {
			w.post(w.askJobs)
			select {
			case <-ctx.Done():
				return
			case <-every.C:
			}
		}
	})
}

// askJobs asks what is at work. Watch tells every question of a job again, also those
// that have their answer. So a card that was open before the asking, and does not wait any
// more after it, has been answered elsewhere. With what, its stream can still tell.
func (w *window) askJobs() {
	if w.asking {
		return
	}
	w.asking = true
	open := map[*talk][]questionOnCard{}
	for _, k := range w.jobs {
		if k.turn != nil && !k.turn.stopped && k.job.told { // the questions of a stopped one just end
			open[k] = k.openCards()
		}
	}
	w.later(func() func() {
		all := w.needs.Work.Jobs()
		return func() {
			w.asking = false
			before := w.calls()
			for _, j := range all {
				k := w.withID(j.ID)
				if k == nil {
					w.join(j)
				} else if k.turn != nil && !k.turn.stopped {
					w.answeredElsewhere(k, open[k], j.Asks)
					if k.job.paused != j.Paused { // another button stands in the place of the one there
						w.moved = w.now()
					}
					if j.What == "build" && !j.Started.IsZero() && !j.Started.Equal(k.turn.since) {
						// A new start already excludes the wait for a place.
						k.turn.since = j.Started
						k.turn.rested, k.turn.restingSince = 0, time.Time{}
					}
					k.job.asks, k.job.standing, k.job.paused = j.Asks, j.Waits, j.Paused
					w.updateWorkClock(k)
				}
			}
			if w.calls() != before {
				w.moved = w.now()
			}
		}
	})
}

// withID is the job with that ID that this window follows, or nil.
func (w *window) withID(id string) *talk {
	for _, k := range slices.Backward(w.jobs) {
		if k.job.id == id && k.job.told {
			return k
		}
	}
	return nil
}

// openCards are the questions of a talk that have no answer yet, the oldest first.
func (k *talk) openCards() []questionOnCard {
	return slices.DeleteFunc(slices.Clone(k.turn.asked), func(q questionOnCard) bool {
		card := k.entry(q.entry)
		return card == nil || card.Answer != ""
	})
}

// answeredElsewhere closes those of the cards that come before the first question that
// still waits. One that was clicked here meanwhile waits for the receipt of that click.
func (w *window) answeredElsewhere(k *talk, cards []questionOnCard, first string) {
	for _, q := range cards {
		if q.id == first {
			return
		}
		if k.turn.pending[q.entry] != nil {
			k.turn.clicked[q.entry].gone = true
			continue
		}
		w.answered(k, k.turn, q, "", "")
	}
}

// waits reports whether a question waits for the user in a talk. Of a job that was found
// it counts only once it is known to wait still.
func (w *window) waits(k *talk) bool {
	if k.asking() == nil {
		return false
	}
	return k.job == nil || !k.job.found ||
		slices.ContainsFunc(k.openCards(), func(q questionOnCard) bool { return q.id == k.job.asks })
}

// asker is the work that waits for the user, with its question, while the conversation is on
// the screen: then the question can be answered there too.
func (w *window) asker() (*talk, *screen.Entry) {
	if w.at != w.main || w.busy || w.needs.Work.AnswerJob == nil || w.main.turn != nil && w.main.asking() != nil {
		return nil, nil
	}
	for _, k := range w.jobs {
		if k.turn == nil || k.turn.stopped || !w.waits(k) {
			continue
		}
		for _, q := range k.openCards() {
			if !k.job.found || q.id == k.job.asks {
				return k, k.entry(q.entry)
			}
		}
	}
	return nil, nil
}

// askerNote is that question as a card of the conversation. Its buttons name the question
// itself, so a click never answers another one that has come in its place.
func (w *window) askerNote() *note {
	k, card := w.asker()
	if card == nil {
		return nil
	}
	n := &note{entry: *card}
	n.entry.Title = k.job.title
	return n
}

// seeAsker holds clicks back for a moment when another card has come, or none.
func (w *window) seeAsker() {
	key := 0
	if _, card := w.asker(); card != nil {
		key = card.Key
	}
	if key != w.asked {
		w.asked, w.moved = key, w.now()
	}
}

// holder is the talk with that entry: the one on the screen, or the work whose question
// stands there as a card.
func (w *window) holder(key int) *talk {
	if w.at.entry(key) == nil {
		for _, k := range w.jobs {
			if k.entry(key) != nil {
				return k
			}
		}
	}
	return w.at
}

// join follows a job that was begun elsewhere. One of this window has no ID before its
// first event, so as long as there is such a one nothing new is taken for a stranger.
func (w *window) join(j WorkJob) {
	if j.ID == "" || w.joining[j.ID] || slices.ContainsFunc(w.jobs, func(k *talk) bool { return k.turn != nil && !k.job.told }) {
		return
	}
	w.joining[j.ID] = true
	ctx, cancel := context.WithCancel(w.ctx)
	w.later(func() func() {
		events, ok := w.needs.Work.Watch(ctx, j.ID)
		var run Run
		if ok && j.What == "build" && w.needs.Work.Runs != nil { // it knows the engine
			all, _ := w.needs.Work.Runs()
			if at := slices.IndexFunc(all, func(r Run) bool { return r.ID == j.ID }); at >= 0 {
				run = all[at]
			}
		}
		return func() {
			delete(w.joining, j.ID)
			if !ok {
				cancel()
				return
			}
			if w.withID(j.ID) != nil {
				standing{events: events, cancel: cancel}.drop()
				return
			}
			before, moved := w.calls(), w.moved
			one := foundJob(j)
			if run.ID != "" {
				one.worker(run)
			}
			k := &talk{job: &one}
			w.add(k, screen.Entry{Kind: screen.You, At: w.clock(j.Started), Text: oneLine(one.title)})
			w.jobs = append(w.jobs, k)
			w.begin(k, &turn{cancel: cancel, followed: true, since: j.Started}, func() <-chan Event { return events })
			if w.at != k && w.calls() == before {
				w.moved = moved // nothing on the screen has moved
			}
		}
	})
}

func foundJob(j WorkJob) job {
	out := job{id: j.ID, what: j.What, run: j.Run, told: true, found: true, asks: j.Asks, standing: j.Waits, paused: j.Paused, with: j.With, permission: j.Mode.ID}
	name := map[string]string{"plan": "Plan", "build": "Build", "review": "Review", "design": "Design", "check": "Tests"}[j.What]
	if name == "" {
		name = "Work"
	}
	if out.title = name; oneLine(j.Title) != "" {
		out.title += ": " + oneLine(j.Title)
	}
	if j.What == "review" && j.Run == "" { // of something that is no worker's: there is no page of a run
		out.what = "look"
	}
	return out
}
