package session

import (
	"context"
	"sync"
)

// opening is a session that is being made ready before its conversation needs it: opened,
// or, when there is one, set to what is chosen now.
type opening struct {
	choice Choice
	from   Resume
	closes bool // it only closes the session that there is
	// alone says that it has to do with no session of before, neither one that is kept nor one
	// of the engine's own. So one that is not wanted any more need not be waited for.
	alone bool

	prev     *opening // the one before, as long as that is not over
	unwanted bool
	stop     context.CancelFunc
	over     chan struct{} // closed when it is kept, has failed or is unwanted

	mu          sync.Mutex
	first, last string            // what it said
	listen      func(line string) // who waits for it; mostly nil
}

func (o *opening) say(line string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.last = line; o.first == "" {
		o.first = line
	}
	if o.listen != nil {
		o.listen(line)
	}
}

// heard tells what the opening said first and last, and from now on what it says. nil ends it.
func (o *opening) heard(by func(line string)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.listen = by; by == nil || o.first == "" {
		return
	}
	if by(o.first); o.last != o.first {
		by(o.last)
	}
}

// abandon ends an opening and those that it goes on from. It needs the keeper's lock.
func (o *opening) abandon() {
	for ; o != nil; o = o.prev {
		o.unwanted = true
		o.stop()
	}
}

// Prepare makes the session of a conversation ready for a choice before it is needed. It
// returns at once, and the caller runs opens, which ends when the session is ready or has
// failed. A failure is told to nobody: Get then opens the session itself. No Get of the
// conversation may run; a later one waits for it.
func (k *Keeper) Prepare(conversation string, choice Choice, mode string, from Resume) (opens func()) {
	return k.begin(conversation, &opening{choice: choice, from: from}, func(ctx context.Context, o *opening) {
		s, opened, err := k.ensure(ctx, conversation, choice, mode, from, o.say)
		if err != nil || !opened {
			return
		}
		k.mu.Lock()
		unwanted := o.unwanted
		if !unwanted {
			k.kept[conversation] = s
		}
		k.mu.Unlock()
		if unwanted {
			k.engine.Close(s.Handle)
			s.end()
		}
	})
}

// Discard is Prepare for a session that is to be closed. The next one is opened only when
// it is.
func (k *Keeper) Discard(conversation string) (closes func()) {
	return k.begin(conversation, &opening{closes: true}, func(context.Context, *opening) { k.Drop(conversation) })
}

func (k *Keeper) begin(conversation string, o *opening, do func(context.Context, *opening)) func() {
	ctx, stop := context.WithCancel(context.Background())
	o.stop, o.over = stop, make(chan struct{})
	k.mu.Lock()
	prev := k.early[conversation]
	o.alone = !o.closes && k.kept[conversation] == nil && o.from == Resume{} && (prev == nil || prev.alone)
	waits := prev != nil
	if prev != nil && !k.leadsTo(prev, o.choice, o.from) {
		prev.abandon()
		waits = !o.alone
	}
	o.prev = prev
	k.early[conversation] = o
	k.mu.Unlock()
	return func() {
		defer stop()
		defer close(o.over)
		if waits {
			<-prev.over
		}
		do(ctx, o)
		k.mu.Lock()
		o.prev = nil
		if k.early[conversation] == o {
			delete(k.early, conversation)
		}
		k.mu.Unlock()
	}
}

// Unprepare ends the opening of a session that is not wanted any more, without waiting for
// it. One that is open already stays.
func (k *Keeper) Unprepare(conversation string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.early[conversation].abandon()
	delete(k.early, conversation)
}

// UnprepareAll is Unprepare for every conversation.
func (k *Keeper) UnprepareAll() {
	k.mu.Lock()
	defer k.mu.Unlock()
	for conversation, o := range k.early {
		delete(k.early, conversation)
		o.abandon()
	}
}

// await waits for a session that is being made ready, or ends that when it cannot become
// what is wanted. The end of stop ends only the waiting.
func (k *Keeper) await(stop context.Context, conversation string, choice Choice, from Resume, say func(line string)) error {
	k.mu.Lock()
	o := k.early[conversation]
	k.mu.Unlock()
	if o == nil {
		return nil
	}
	if k.leadsTo(o, choice, from) {
		o.heard(say)
		defer o.heard(nil)
	} else {
		k.Unprepare(conversation)
		if o.alone {
			return nil
		}
	}
	select {
	case <-o.over:
		return nil
	case <-stop.Done():
		return stop.Err()
	}
}

// leadsTo reports whether what an opening leaves behind can be what the choice asks for,
// also after its model was set.
func (k *Keeper) leadsTo(o *opening, choice Choice, from Resume) bool {
	return o.closes || (o.choice.mayBe(choice) || k.settable(o.choice, choice)) && (from == Resume{} || from == o.from)
}

// mayBe reports whether a session that is opened with c can turn out to be what the other
// choice asks for: what c leaves open is known only when the session is open.
func (c Choice) mayBe(other Choice) bool {
	if c.Model == "" {
		c.Model = other.Model
	}
	if c.Effort == "" {
		c.Effort = other.Effort
	}
	return c == other
}
