package engines

import (
	"context"
	"time"
)

// Function is something that an engine offers by a name: one of its own functions, a
// skill, or a command that the user has made.
type Function struct {
	Name, About string
	Asks        string // what it wants to be told besides, in a few words; empty for nothing
	Text        string // what one click puts into the message; what it asks for comes after a space
}

// Functions are what the engine of an open session offers by a name, for a list to
// choose from. The engine tells them soon after the opening, and again when they change.
func (h *Head) Functions(s Session) (all []Function) {
	if one := h.find(s); one != nil {
		for _, f := range one.talk.Functions() {
			all = append(all, Function(f))
		}
	}
	return all
}

// EngineID is the engine's own ID of an open conversation, for Order.Resume. It is not
// for a screen. It is "" when the session is not open.
func (h *Head) EngineID(s Session) string {
	if one := h.find(s); one != nil {
		return one.talk.ID()
	}
	return ""
}

// Talk is a conversation that an engine has kept, also one from outside Marshal.
type Talk struct {
	ID    string    // for Order.Resume; not for a screen
	Title string    // in the engine's words
	At    time.Time // when it was used last; zero is not known
}

// Talks lists the conversations that an engine has kept of a folder, the newest first,
// for one account. more says that there are older ones that are not in the list. It
// starts the engine for it and sends no message.
func (h *Head) Talks(ctx context.Context, engine, account, folder string) (all []Talk, more bool, _ *Failure) {
	ctx, leave, ok := h.enter(ctx)
	if !ok {
		return nil, false, closing()
	}
	defer leave()
	who, _, err := h.whose(engine, account)
	if err != nil {
		return nil, false, h.failure(err, key{engine: engine})
	}
	one := h.openOf(who)
	if one == nil {
		if one, err = h.apart(ctx, who, true, nil); err != nil {
			return nil, false, h.failure(err, who)
		}
		defer func() { _ = one.end() }()
	}
	list, more, err := one.talk.Talks(ctx, folder)
	if err != nil {
		return nil, false, h.failure(err, who)
	}
	for _, t := range list {
		all = append(all, Talk(t))
	}
	return all, more, nil
}
