package session

import (
	"context"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/session/resume"
)

// Choice is the engine a session was opened with. Another one needs another
// session.
type Choice struct {
	Engine      string
	Account     string
	Model       string
	Effort      string
	FileChanges string
}

// Resume is an earlier session of the engine to go on with, or empty. Copy leaves that
// one as it is.
type Resume resume.Order

// Talk is a session of an engine in which something was said.
type Talk resume.Talk

// Which chooses the session to go on with; see the node resume.
func Which(last, origin Talk, engine, account string, since time.Time) Resume {
	return Resume(resume.Which(resume.Talk(last), resume.Talk(origin), engine, account, since))
}

// Engine opens and closes sessions. A handle is opaque here.
type Engine struct {
	// Open passes a line to say while the opening takes long. An empty mode is
	// the engine's own.
	Open func(ctx context.Context, conversation string, c Choice, mode string, from Resume, say func(line string)) (any, error)
	// SetMode changes the permission mode of an open session. It may be nil: then
	// another mode needs another session.
	SetMode func(ctx context.Context, handle any, mode string) error

	Alive func(handle any) bool // whether the session still takes messages
	Close func(handle any)
}

// Session is one open engine session. Only the conversation's running turn
// uses it, and a conversation runs one turn at a time.
type Session struct {
	Handle     any
	Introduced bool   // the engine was told that it is the Marshal
	Noted      bool   // the notes about it were told
	Failures   int    // turns that failed in a row
	Mode       string // the permission mode it is in; empty when that is not known
	Told       string // what the engine was told last about the project's work
	From       Resume // what it was opened to go on with
	KnowsFirst bool   // it knows what was said before the conversation, as a copy of that session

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
// when it is not alive any more or when another choice was made. The session is
// in the given permission mode; an empty mode leaves it as it is. Cancelling
// stop ends the opening and the change of the mode; it does not close a session
// that is open. What the opening has to say goes to say.
func (k *Keeper) Get(stop context.Context, conversation string, choice Choice, mode string, from Resume, say func(line string)) (*Session, error) {
	k.mu.Lock()
	s := k.kept[conversation]
	k.mu.Unlock()
	if s != nil && s.choice == choice && k.engine.Alive(s.Handle) {
		if mode == "" || mode == s.Mode {
			return s, nil
		}
		if k.engine.SetMode != nil {
			return s, k.setMode(stop, conversation, s, mode)
		}
	}
	k.Drop(conversation)

	life, end := context.WithCancel(context.WithoutCancel(stop))
	release := context.AfterFunc(stop, end)
	handle, err := k.engine.Open(life, conversation, choice, mode, from, say)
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
	s = &Session{Handle: handle, Mode: mode, From: from, choice: choice, end: end}
	k.mu.Lock()
	k.kept[conversation] = s
	k.mu.Unlock()
	return s, nil
}

// setMode puts an open session into another mode. After an error nobody knows
// which mode it is in, so the next message sets it again.
func (k *Keeper) setMode(stop context.Context, conversation string, s *Session, mode string) error {
	s.Mode = ""
	if err := k.engine.SetMode(stop, s.Handle, mode); err != nil {
		if stop.Err() == nil {
			if s.Failures++; s.Failures > 1 { // a new session is opened in the mode
				k.Drop(conversation)
			}
		}
		return err
	}
	s.Mode = mode
	return nil
}

// Moved notes that the engine itself put a conversation's session into another
// mode, and returns the one before. ok is false when no session of that engine is
// kept. No turn of the conversation may run.
func (k *Keeper) Moved(conversation, engine, mode string) (before string, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	s := k.kept[conversation]
	if s == nil || s.choice.Engine != engine {
		return "", false
	}
	before, s.Mode = s.Mode, mode
	return before, true
}

// Has reports whether the conversation has a session.
func (k *Keeper) Has(conversation string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.kept[conversation] != nil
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
