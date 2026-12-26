package marshal

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/settings"
	"github.com/Zen1th53/marshal/internal/work"
)

// The permission modes are the engines' own. The root carries the user's choice to
// the engine and the engine's changes back, and decides nothing itself.

// startMode is the permission mode that the settings have for a new session of an
// engine; "" leaves the engine in its own start mode. So it is also when the
// engine itself told its modes and the saved one is not among them. The error is a
// sentence for the user.
func (r *root) startMode(engine string) (string, error) {
	now, _ := r.settings.Values()
	mode, saved := now.Permissions[engine]
	if !saved {
		if now.PermissionsUnknown {
			return "", errors.New("Marshal could not read in Settings which permissions a conversation starts with, so nothing was sent. Choose them for this conversation, or try again.")
		}
		return "", nil
	}
	if known := r.modesOf(engine); known.Told && !slices.ContainsFunc(known.List, func(m engines.Mode) bool { return m.ID == mode }) {
		return "", nil
	}
	return mode, nil
}

// modesOf are the permission modes of an engine as far as they are known now.
func (r *root) modesOf(engine string) engines.Modes {
	for _, e := range r.engines.Engines() {
		if e.Name == engine {
			return e.Modes
		}
	}
	return engines.Modes{}
}

func nameOfMode(all engines.Modes, id string) string {
	for _, m := range all.List {
		if m.ID == id {
			return m.Name
		}
	}
	return id
}

// modeIn is the permission mode that a conversation goes on in. Without one it stays in
// what its engine starts in, whatever the settings say now; when that was unknown its
// next message begins as a new conversation does, and it is "".
func (r *root) modeIn(engine, mode string, unknown bool) string {
	if mode != "" || unknown {
		return mode
	}
	return r.modesOf(engine).Usual
}

// modesOfSettings answers at once, with what is known.
func (r *root) modesOfSettings(_ context.Context, engine string) ([]settings.Mode, error) {
	known := r.modesOf(engine)
	if len(known.List) == 0 {
		return nil, errors.New("The permission modes are not known yet.")
	}
	return convert(known.List, func(m engines.Mode) settings.Mode {
		return settings.Mode{ID: m.ID, Name: m.Name, About: m.About, Start: m.ID == known.Usual}
	}), nil
}

// talk is an engine session of a conversation, with the permission mode that the
// conversation knows it to be in.
type talk struct {
	session engines.Session
	engine  string
	account string        // the one it was opened with, or empty for the usual one
	resumed bool          // it went on with what the engine had kept
	advises bool          // the second of two models
	moved   chan struct{} // the engine may be in another mode now, for the running reply
	between atomic.Bool   // the same, for the time between two replies
	check   func()        // lets followModes look

	engineTitle string

	conversation string
	introduced   bool // its engine gets no introduction, because it knows this conversation
	// Only Send uses these, and a session answers one message at a time.
	sent bool        // a message went to it
	told memory.Told // what it knows of the memory

	mu   sync.Mutex
	mode string
	// What it is set to, for the work that is ordered in it.
	choice     work.EngineChoice
	modes      []engines.Mode
	modelTitle string
	over       chan struct{} // closed when the reply that runs is over
	plan       func()        // stops the planning of the first tree
	planAsks   string        // the question of that planning

	asks chan conversation.Event // questions that Marshal puts into the running reply
}

func (r *root) newTalk() *talk {
	return &talk{moved: make(chan struct{}, 1), asks: make(chan conversation.Event), check: r.talks.lookAgain}
}

// wake can be called at any time, also before the session is open.
func (t *talk) wake(engines.Modes) {
	t.between.Store(true)
	defer t.check()
	nudge(t.moved)
}

func (t *talk) knows(mode string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.mode = mode
}

// news is the mode the session is in, when the conversation does not know it.
func (r *root) news(t *talk) (mode string, is bool) {
	now := r.engines.Modes(t.session).Now
	t.mu.Lock()
	defer t.mu.Unlock()
	if now == "" || now == t.mode {
		return "", false
	}
	t.mode = now
	return now, true
}

// followModes tells the conversations what their engines changed between two replies,
// until life ends.
func (r *root) followModes() {
	for {
		select {
		case <-r.talks.look:
		case <-r.life.Done():
			return
		}
		for conversation, t := range r.talks.all() {
			if !t.between.Swap(false) {
				continue
			}
			t.mu.Lock()
			known := t.mode
			t.mu.Unlock()
			now := r.engines.Modes(t.session).Now
			if now == "" || now == known {
				continue
			}
			if r.conversation.ModeMoved(conversation, now) {
				t.knows(now)
			} else {
				t.between.Store(true) // a reply runs and tells it; else the end of the reply asks again
			}
		}
	}
}

// startModeOfWork is startMode for a worker, a plan, a review and the map.
func (r *root) startModeOfWork(engine string) (string, *engines.Failure) {
	mode, err := r.startMode(engine)
	if err != nil {
		return "", &engines.Failure{Text: "Marshal could not read in Settings which permissions this engine starts with, so nothing was started. Choose them there, or try again."}
	}
	return mode, nil
}

// withModes puts the engine's changes of its mode into a reply. What changed since
// the last reply comes first, and nothing comes after the end.
func (r *root) withModes(t *talk, in <-chan engines.Event) <-chan conversation.Event {
	out, over := make(chan conversation.Event), make(chan struct{})
	t.mu.Lock()
	t.over = over
	t.mu.Unlock()
	tell := func() {
		if mode, is := r.news(t); is {
			out <- conversation.Event{Kind: conversation.ModeChanged, PermissionMode: mode}
		}
	}
	go func() {
		defer close(out)
		defer close(over)
		tell()
		for {
			select {
			case e := <-t.asks:
				out <- e
			case <-t.moved:
				tell()
			case e, more := <-in:
				if !more {
					return
				}
				tell()
				if withdrawn(e) {
					continue
				}
				r.measureLimit(e, t.engine, t.account)
				out <- fromEngine(e)
				if e.Kind == engines.KindFinished || e.Kind == engines.KindFailed {
					for range in { // nobody listens any more, so a later change waits for the next reply
					}
					return
				}
			}
		}
	}()
	return out
}
