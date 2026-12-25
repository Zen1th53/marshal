package session

import (
	"context"
	"sync"
)

// opening is a session that is being opened before its conversation needs it.
type opening struct {
	choice Choice
	stop   context.CancelFunc
	over   chan struct{} // closed when it is kept, has failed or is unwanted

	mu     sync.Mutex
	line   string            // what the opening said last
	listen func(line string) // who waits for it; mostly nil
}

func (o *opening) say(line string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.line = line
	if o.listen != nil {
		o.listen(line)
	}
}

// heard tells what the opening said last, and from now on what it says. nil ends it.
func (o *opening) heard(by func(line string)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.listen = by; by != nil && o.line != "" {
		by(o.line)
	}
}

// Prepare begins a session for a conversation that has none yet. It returns at once, and
// the caller runs opens, which ends when the session is open or has failed. A failure is
// told to nobody: Get then opens the session itself.
func (k *Keeper) Prepare(conversation string, choice Choice, mode string) (opens func()) {
	ctx, stop := context.WithCancel(context.Background())
	o := &opening{choice: choice, stop: stop, over: make(chan struct{})}
	k.mu.Lock()
	k.early[conversation] = o
	k.mu.Unlock()
	return func() {
		defer stop()
		defer close(o.over)
		s, err := k.open(ctx, conversation, choice, mode, Resume{}, o.say)
		k.mu.Lock()
		wanted := k.early[conversation] == o
		if wanted {
			delete(k.early, conversation)
			if err == nil {
				k.kept[conversation] = s
			}
		}
		k.mu.Unlock()
		if !wanted && err == nil {
			k.engine.Close(s.Handle)
			s.end()
		}
	}
}

// Unprepare ends the opening of a session that is not wanted any more, without waiting for
// it. One that is open already stays.
func (k *Keeper) Unprepare(conversation string) {
	k.mu.Lock()
	o := k.early[conversation]
	delete(k.early, conversation)
	k.mu.Unlock()
	if o != nil {
		o.stop()
	}
}

// UnprepareAll is Unprepare for every conversation.
func (k *Keeper) UnprepareAll() {
	k.mu.Lock()
	defer k.mu.Unlock()
	for conversation, o := range k.early {
		delete(k.early, conversation)
		o.stop()
	}
}

// await waits for a session that is being opened, or ends the opening when the choice is
// surely another one. The end of stop ends only the waiting.
func (k *Keeper) await(stop context.Context, conversation string, choice Choice, say func(line string)) error {
	k.mu.Lock()
	o := k.early[conversation]
	k.mu.Unlock()
	if o == nil {
		return nil
	}
	if !o.choice.mayBe(choice) {
		k.Unprepare(conversation)
		return nil
	}
	o.heard(say)
	defer o.heard(nil)
	select {
	case <-o.over:
		return nil
	case <-stop.Done():
		return stop.Err()
	}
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
