package marshal

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/settings"
)

// The permission modes are the engines' own. The root carries the user's choice to
// the engine and the engine's changes back, and decides nothing itself.

// startMode is the permission mode that the settings have for new conversations
// with an engine; "" leaves the engine in its own start mode. So it is also when the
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
	resumed bool          // it went on with what the engine had kept
	moved   chan struct{} // the engine may be in another mode now

	mu   sync.Mutex
	mode string
}

func newTalk() *talk { return &talk{moved: make(chan struct{}, 1)} }

// wake can be called at any time, also before the session is open.
func (t *talk) wake(engines.Modes) {
	select {
	case t.moved <- struct{}{}:
	default:
	}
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

// withModes puts the engine's changes of its mode into a reply. What changed since
// the last reply comes first, and nothing comes after the end.
func (r *root) withModes(t *talk, in <-chan engines.Event) <-chan conversation.Event {
	out := make(chan conversation.Event)
	tell := func() {
		if mode, is := r.news(t); is {
			out <- conversation.Event{Kind: conversation.ModeChanged, PermissionMode: mode}
		}
	}
	go func() {
		defer close(out)
		tell()
		for {
			select {
			case <-t.moved:
				tell()
			case e, more := <-in:
				if !more {
					return
				}
				tell()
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
