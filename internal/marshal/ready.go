package marshal

import (
	"cmp"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/settings"
)

// The engine that a message goes to is open before the message is sent.

// nextNew is what a window chose for the next new conversation. It is told once, so it is
// kept until that conversation begins: whatever closes the engine that waits for it has to
// open it again as it was chosen.
type nextNew struct {
	mu     sync.Mutex
	chosen *conversation.Message
	start  settings.Start // what the settings said then
	begun  int            // how many new conversations have begun

	moved atomic.Bool // the lead was changed in an earlier conversation, and the engine that waits does not have it yet
}

// already is how many new conversations have begun. Whoever is told a choice asks it first.
func (n *nextNew) already() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.begun
}

// keep does nothing when the conversation that the choice was for has begun since: the one
// after it does not begin with what was chosen for that one.
func (n *nextNew) keep(m conversation.Message, start settings.Start, begun int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.begun == begun {
		n.chosen, n.start = &m, start
	}
}

// forget is called when a new conversation begins.
func (n *nextNew) forget() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.chosen = nil
	n.begun++
}

// now is what was chosen, as long as the settings say the same of a new conversation as
// they did then: a window does not tell when only the usual changes.
func (n *nextNew) now(start settings.Start) (m conversation.Message, is bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.chosen == nil || n.start != start {
		return m, false
	}
	return *n.chosen, true
}

// getReady makes the engine ready for the message that a window will send next.
func (r *root) getReady(m conversation.Message) {
	if isEarlier(m.Conversation) { // a message in it begins a new one
		m.Conversation = ""
	}
	if m.Conversation == "" {
		begun := r.next.already()
		m.Engine = cmp.Or(m.Engine, r.lead().Engine, r.leading())
		r.next.keep(m, r.start(), begun)
		defer r.leadChosen("", leadOf(m)) // it is saved last: on a slow disk the message would overtake what is made ready for it
	}
	r.conversation.PrepareFor(m)
}

// prepareNew opens the engine for the next new conversation. One that waits already is only changed
// when the lead was changed since, in an earlier conversation.
func (r *root) prepareNew() {
	if m, chosen := r.next.now(r.start()); chosen {
		r.conversation.PrepareFor(m)
		return
	}
	lead := r.lead()
	engine := cmp.Or(lead.Engine, r.leading())
	if slices.ContainsFunc(r.usable(), func(e engines.Engine) bool { return e.Name == engine && e.Found }) {
		m := conversation.Message{Engine: engine, Model: lead.Model, Effort: lead.Effort}
		if r.next.moved.Swap(false) {
			r.conversation.PrepareFor(m)
		} else {
			r.conversation.Prepare(m)
		}
	}
}

// openEarly keeps the engine that a new conversation begins with open beside the windows, so
// that no first message waits for its start: from the start of Marshal on, and again after
// each reply, since a new conversation takes the one that waits. The models are learnt beside
// it, which can take many seconds. After a change of a setting it is opened anew: an open
// session keeps the account and the services that it began with.
func (r *root) openEarly() {
	changes, news := r.settings.Watch(r.life), r.conversation.Watch(r.life)
	opened := cmp.Or(r.lead().Engine, r.leading())
	r.prepareNew()
	read := make(chan struct{})
	r.beside.Go(func() {
		defer close(read)
		r.untilModels()
	})
	for {
		select {
		case <-read: // by its models an engine tells whether somebody is signed in, so another one may lead now
			read = nil
			if r.firsts.Load() > 0 { // it took the engine that waited, and another start beside it would only slow it down; its end opens the next
				continue
			}
			if _, chosen := r.next.now(r.start()); !chosen && cmp.Or(r.lead().Engine, r.leading()) != opened {
				r.conversation.Unprepare()
			}
			r.taking.Lock()
			if r.firsts.Load() == 0 { // else one took it since that look
				r.prepareNew()
			}
			r.taking.Unlock()
		case _, more := <-changes:
			if !more {
				return
			}
			r.asked.anew()
			if r.conversation.Unprepare() {
				opened = cmp.Or(r.lead().Engine, r.leading())
				r.prepareNew()
			}
		case n, more := <-news:
			if !more {
				return
			}
			if n.Kind == conversation.NewsEnded {
				r.prepareNew()
			}
		}
	}
}

// untilModels returns when the engine that stands first has told its models, or when none
// can. Nobody waits for the others.
func (r *root) untilModels() {
	for {
		all, coming, err := r.offersSoon(r.life)
		if err != nil || !coming || len(all) > 0 && all[0].models.Read {
			return
		}
	}
}
