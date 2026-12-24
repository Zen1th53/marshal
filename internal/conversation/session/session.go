package session

import (
	"context"
	"sync"
)

// Choice is the engine a session was opened with.
type Choice struct {
	Engine      string
	Model       string
	Effort      string
	FileChanges string
}

// Engine opens and closes sessions. A handle is opaque here.
type Engine struct {
	// Open passes a line to say while the opening takes long.
	Open  func(ctx context.Context, conversation string, c Choice, say func(line string)) (any, error)
	Alive func(handle any) bool // whether the session still takes messages
	Close func(handle any)
}

// Session is one open engine session. Only the conversation's running turn
// uses it, and a conversation runs one turn at a time.
type Session struct {
	Handle     any
	Introduced bool // the engine was told that it is the Marshal
	Noted      bool // the notes about it were told
	Failures   int  // turns that failed in a row

	choice Choice
	end    context.CancelFunc
}

// Keeper keeps one session for each conversation.
type Keeper struct {
	engine Engine

	mu   sync.Mutex
	kept map[string]*Session
}

// New returns a keeper without sessions.
func New(engine Engine) *Keeper {
	return &Keeper{engine: engine, kept: map[string]*Session{}}
}

// Get returns the conversation's session, or opens one when there is none,
// when it is not alive any more or when another choice was made. Cancelling stop ends the opening; it does not touch a session that is
// open. What the opening has to say goes to say.
func (k *Keeper) Get(stop context.Context, conversation string, choice Choice, say func(line string)) (*Session, error) {
	k.mu.Lock()
	s := k.kept[conversation]
	k.mu.Unlock()
	if s != nil && s.choice == choice && k.engine.Alive(s.Handle) {
		return s, nil
	}
	k.Drop(conversation)

	life, end := context.WithCancel(context.WithoutCancel(stop))
	release := context.AfterFunc(stop, end)
	handle, err := k.engine.Open(life, conversation, choice, say)
	stoppedMeanwhile := !release()
	if err != nil {
		end()
		return nil, err
	}
	if stoppedMeanwhile { // its context has ended, so the session cannot be kept
		k.engine.Close(handle)
		end()
		return nil, stop.Err()
	}
	s = &Session{Handle: handle, choice: choice, end: end}
	k.mu.Lock()
	k.kept[conversation] = s
	k.mu.Unlock()
	return s, nil
}

// Drop closes the conversation's session, if it has one.
func (k *Keeper) Drop(conversation string) {
	k.mu.Lock()
	s := k.kept[conversation]
	delete(k.kept, conversation)
	k.mu.Unlock()
	if s != nil {
		k.engine.Close(s.Handle)
		s.end()
	}
}

// DropAll closes every session.
func (k *Keeper) DropAll() {
	k.mu.Lock()
	var all []string
	for conversation := range k.kept {
		all = append(all, conversation)
	}
	k.mu.Unlock()
	for _, conversation := range all {
		k.Drop(conversation)
	}
}
