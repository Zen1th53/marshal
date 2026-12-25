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

	// Chosen is the model and the effort that an open session is set to, "" for what is
	// not known. It may be nil.
	Chosen func(handle any) (model, effort string)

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

	mu    sync.Mutex
	kept  map[string]*Session
	early map[string]*opening // see Prepare

	beside sync.WaitGroup // sessions that are being closed while others open
}

// New returns a keeper without sessions.
func New(engine Engine) *Keeper {
	return &Keeper{engine: engine, kept: map[string]*Session{}, early: map[string]*opening{}}
}

// Get returns the conversation's session, or opens one when there is none,
// when it is not alive any more or when another choice was made. The session is
// in the given permission mode; an empty mode leaves it as it is. Cancelling
// stop ends the opening and the change of the mode; it does not close a session
// that is open. What the opening has to say goes to say.
//
// A session that is being opened already, see Prepare, is waited for when it can be the
// one that is wanted.
func (k *Keeper) Get(stop context.Context, conversation string, choice Choice, mode string, from Resume, say func(line string)) (*Session, error) {
	if err := k.await(stop, conversation, choice, say); err != nil {
		return nil, err
	}
	k.mu.Lock()
	s := k.kept[conversation]
	k.mu.Unlock()
	if s != nil && k.runs(s, choice) && k.engine.Alive(s.Handle) {
		if mode == "" || mode == s.Mode {
			return s, nil
		}
		if k.engine.SetMode != nil {
			return s, k.setMode(stop, conversation, s, mode)
		}
	}
	if s != nil && !s.Introduced && s.From == (Resume{}) {
		// Nothing was said in it, so the new one goes on with nothing of it and need not
		// wait until it is closed.
		k.beside.Go(k.release(conversation))
	} else {
		k.Drop(conversation)
	}
	s, err := k.open(stop, conversation, choice, mode, from, say)
	if err != nil {
		return nil, err
	}
	k.mu.Lock()
	k.kept[conversation] = s
	k.mu.Unlock()
	return s, nil
}

// open opens a session that is not kept yet.
func (k *Keeper) open(stop context.Context, conversation string, choice Choice, mode string, from Resume, say func(line string)) (*Session, error) {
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
	return &Session{Handle: handle, Mode: mode, From: from, choice: choice, end: end}, nil
}

// Ready reports whether Get has a session for the choice, so that it opens none and waits
// for none.
func (k *Keeper) Ready(conversation string, choice Choice) bool {
	k.mu.Lock()
	s := k.kept[conversation]
	k.mu.Unlock()
	return s != nil && k.runs(s, choice) && k.engine.Alive(s.Handle)
}

// runs reports whether a session is what the choice asks for. One that was opened without a
// model or an effort runs with the engine's own, so a message that names just these needs
// no other session.
func (k *Keeper) runs(s *Session, choice Choice) bool {
	has := s.choice
	if has != choice && k.engine.Chosen != nil {
		model, effort := k.engine.Chosen(s.Handle)
		if has.Model == "" && choice.Model != "" {
			has.Model = model
		}
		if has.Effort == "" && choice.Effort != "" {
			has.Effort = effort
		}
	}
	return has == choice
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
func (k *Keeper) Drop(conversation string) { k.release(conversation)() }

// release takes the conversation's session away, and returns what closes it.
func (k *Keeper) release(conversation string) (closes func()) {
	k.mu.Lock()
	s := k.kept[conversation]
	delete(k.kept, conversation)
	k.mu.Unlock()
	return func() {
		if s != nil {
			k.engine.Close(s.Handle)
			s.end()
		}
	}
}

// DropAll closes every session. No Get may run.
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
	k.beside.Wait()
}
