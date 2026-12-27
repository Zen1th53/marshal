package terminal

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// A message that is written while a reply is coming waits for its end. Without
// Needs.Queue the window keeps and sends such messages itself; else it only shows
// them and passes the clicks on.

const pressQueue = "queue." // message.what

// What a click under a waiting message does.
const (
	sendQueued = iota
	changeQueued
	liftQueued
	removeQueued
)

// line is what waits in the conversation on the screen.
func (w *window) line() []Queued {
	id := w.main.conversation
	all := slices.Clone(w.queued)
	for _, i := range w.queue.Of(id) {
		all = append(all, Queued{ID: i.ID, Text: i.Message.Text, Files: i.Message.Files, Held: w.main.turn == nil})
	}
	return all
}

// keptElsewhere reports whether somebody else keeps this one.
func (w *window) keptElsewhere(id string) bool {
	return slices.ContainsFunc(w.queued, func(q Queued) bool { return q.ID == id })
}

func (w *window) waitingEntries() []screen.Entry {
	var out []screen.Entry
	free := w.canLetGo()
	for i, q := range w.line() {
		remote := i < len(w.queued)
		e := screen.Entry{Kind: screen.Waits, Title: "Waits for the end of the reply", Text: q.Text}
		if q.Held {
			e.Title = "Not sent yet"
		}
		for _, f := range q.Files {
			e.Files = append(e.Files, f.Name)
		}
		button := func(what int, label string) {
			e.Choices = append(e.Choices, screen.Button{ID: fmt.Sprintf("%s%d.%d", pressQueue, i, what), Label: label})
		}
		if w.main.turn == nil || remote { // whoever keeps it knows how
			button(sendQueued, "Send now")
		} else if w.stoppable(w.main) {
			button(sendQueued, "Send now, end this reply")
		}
		button(changeQueued, "Change")
		if i > 0 && i != len(w.queued) {
			button(liftQueued, "Earlier")
		}
		button(removeQueued, "Take it out")
		if free != "" && q.Held && remote { // once, at the first of them
			e.Choices = append(e.Choices, screen.Button{ID: letGo + "0", Label: free})
			free = ""
		}
		out = append(out, e)
	}
	return out
}

const letGo = "letgo."

// canLetGo is the button that lets the held messages go in their order, "" where
// "Send now" at the one message does the same.
func (w *window) canLetGo() string {
	held := 0
	for _, q := range w.queued {
		if q.Held {
			held++
		}
	}
	switch {
	case w.needs.Queue.GoOn == nil || held == 0:
		return ""
	case held > 1:
		return "Send all, one after the other"
	case w.main.turn != nil:
		return "Send it after this reply"
	}
	return ""
}

func (w *window) letGo() {
	if w.canLetGo() == "" {
		return
	}
	id := w.main.conversation
	w.moved = w.now()
	w.passQueue(func(ctx context.Context) error { return w.needs.Queue.GoOn(ctx, id) }, func() { w.notice = "The messages could not be sent. They still wait." })
}

// enqueue lets a message wait.
func (w *window) enqueue(m Message) {
	if w.needs.Queue.Add == nil || m.Conversation == "" || w.removalPending() {
		w.queue.Add(m.Conversation, m)
		w.screen.Follow()
		return
	}
	w.passQueue(func(ctx context.Context) error { return w.needs.Queue.Add(ctx, m) }, func() {
		w.queue.Add(m.Conversation, m) // it is not lost
		w.notice = "The message could not be kept with the conversation. It waits in this window only."
	})
	w.screen.Follow()
}

// nameQueue gives the messages that wait in a conversation without a name its name,
// and hands them over to whoever keeps them.
func (w *window) nameQueue(conversation string) {
	if len(w.queue.Of("")) == 0 {
		return
	}
	w.queue.Name(conversation)
	if w.needs.Queue.Add == nil {
		return
	}
	for _, i := range w.queue.Of(conversation) {
		w.queue.Take(i.ID)
		i.Message.Conversation = conversation
		w.enqueue(i.Message)
	}
}

// passQueue passes a click on, one after the other, and reads again what waits.
func (w *window) passQueue(do func(context.Context) error, failed func()) {
	w.queueRequest(do, func(err error) {
		if err != nil {
			failed()
		}
	})
}

func (w *window) queueRequest(do func(context.Context) error, done func(error)) {
	w.queueing = append(w.queueing, func() {
		w.later(func() func() {
			err := do(w.ctx)
			return func() {
				done(err)
				w.queueing = w.queueing[1:]
				if len(w.queueing) > 0 {
					w.queueing[0]()
				} else {
					w.askQueue()
				}
			}
		})
	})
	if len(w.queueing) == 1 {
		w.queueing[0]()
	}
}

// askQueue reads what waits in the conversation on the screen.
func (w *window) askQueue() {
	w.queueRead++
	read := w.queueRead
	id := w.main.conversation
	if w.needs.Queue.List == nil {
		return
	}
	if id == "" {
		w.queued = nil
		return
	}
	w.later(func() func() {
		all, err := w.needs.Queue.List(w.ctx, id)
		return func() {
			if read != w.queueRead || err != nil || w.main.conversation != id {
				return
			}
			if !slices.EqualFunc(all, w.queued, func(a, b Queued) bool {
				return a.ID == b.ID && a.Held == b.Held && a.Text == b.Text && slices.Equal(a.Files, b.Files)
			}) {
				w.moved = w.now()
			}
			w.queued = all
		}
	})
}

// pressQueued carries out a click under a waiting message.
func (w *window) pressQueued(i, what int) {
	all := w.line()
	if i >= len(all) {
		return
	}
	q, id := all[i], w.main.conversation
	n, elsewhere := w.needs.Queue, w.keptElsewhere(q.ID)
	w.moved = w.now()
	failed := func() { w.notice = "This could not be done with the waiting message." }
	switch what {
	case sendQueued:
		if elsewhere {
			w.passQueue(func(ctx context.Context) error { return n.SendNow(ctx, id, q.ID) }, failed)
			return
		}
		if w.main.turn != nil {
			w.first = q.ID
			w.stop(w.main)
			return
		}
		w.sendQueued(q.ID)
	case changeQueued:
		w.changeQueued(q)
	case liftQueued:
		if elsewhere {
			w.passQueue(func(ctx context.Context) error { return n.Move(ctx, id, q.ID, all[i-1].ID) }, failed)
		} else {
			w.queue.Earlier(q.ID)
		}
	case removeQueued:
		if elsewhere {
			w.passQueue(func(ctx context.Context) error { return n.Remove(ctx, id, q.ID) }, failed)
		} else {
			w.queue.Take(q.ID)
		}
	}
}

func (w *window) changeQueued(q Queued) {
	id := w.main.conversation
	text := &editor.Text{}
	text.Set(q.Text)
	var p *page
	save := func() {
		if p.waiting {
			return
		}
		written := strings.TrimRight(text.String(), " \n")
		if strings.TrimSpace(written) == "" {
			w.notice = "Write something, or take the message out."
			return
		}
		const changed = "The waiting message changed or was sent. Your edit is still here."
		if w.keptElsewhere(q.ID) {
			p.waiting, p.failed = true, ""
			w.queueRequest(func(ctx context.Context) error {
				return w.needs.Queue.Change(ctx, id, q.ID, q.Text, written)
			}, func(err error) {
				p.waiting = false
				if err != nil {
					p.failed = "The message could not be changed. Your edit is still here."
				} else if w.page == p {
					q.Text = written
					if strings.TrimRight(text.String(), " \n") == written {
						w.closePage()
					}
				}
			})
			return
		}
		for _, i := range w.queue.Of(id) {
			if i.ID == q.ID && i.Message.Text == q.Text {
				i.Message.Text = written
				w.queue.Set(q.ID, i.Message)
				w.closePage()
				return
			}
		}
		p.failed = changed
	}
	p = w.openSheet(&sheet{title: "A message that waits", wide: true, back: w.closePage, field: text, label: "Message", enter: save,
		rows: func(int) []row { return []row{push("Save it", save)} }})
}

// sendQueued sends one that this window keeps.
func (w *window) sendQueued(id string) {
	if w.main.turn != nil || w.busy || w.removalPending() {
		return
	}
	if i, ok := w.queue.Take(id); ok {
		i.Message.Conversation = w.main.conversation
		w.dispatch(i.Message)
	}
}

// sendNext sends what waits here after a reply has ended: the next one after a
// good end, or the one that the user wants out at once. After a stop or a failure
// everything stays until a click.
func (w *window) sendNext(good bool) {
	first := w.first
	w.first = ""
	if first == "" && good {
		if all := w.queue.Of(w.main.conversation); len(all) > 0 {
			first = all[0].ID
		}
	}
	if first != "" {
		w.sendQueued(first)
	}
}
