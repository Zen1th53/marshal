package project

import (
	"time"

	"github.com/Zen1th53/marshal/internal/project/state"
)

// EngineConversation is a conversation that the user had with an engine itself,
// outside Marshal. EarlierTurns reads it by its ID.
type EngineConversation struct {
	ID     string // for EarlierTurns; never show it
	Title  string // one line
	Engine string // the engine's name for the user
	Time   time.Time
}

// LookForConversations lists the conversations that were held in this folder
// with Claude Code, Codex or Antigravity themselves, newest first, and a plain
// sentence for each thing that was left out. Nothing looks for them without a
// click of the user, and it can take a while.
//
// Sessions of this Marshal lie in the same places. Those that OwnSession was
// told of are left out. known, which may be nil, can name more of them, by the
// engine ("claude", "codex", "agy") and the engine's own id of the session.
func (p *Project) LookForConversations(known func(engine, session string) bool) ([]EngineConversation, []string) {
	found, notes := state.Earlier(p.Folder).Look(func(engine, session string) bool {
		return p.owns(engine, session) || known != nil && known(engine, session)
	})
	var all []EngineConversation
	for _, c := range found {
		all = append(all, EngineConversation{ID: c.ID, Title: c.Title, Engine: c.Engine, Time: c.Time})
	}
	return all, notes
}

// SessionsHere is for the conversations that an engine itself tells of. here says of
// one, by the engine and its own id of the session as in LookForConversations, that it
// is not to be offered as one that only the engine can read: Marshal opened it itself,
// or an earlier one did, or its text can be read here. ok is false when that cannot be
// known, because it is not known which folders Marshal may read; then offer none.
//
// It looks through the engines' histories as LookForConversations does, so only after a
// click of the user, and it can take a while. here itself is quick.
func (p *Project) SessionsHere() (here func(engine, session string) bool, ok bool) {
	there, ok := state.Earlier(p.Folder).Sessions()
	if !ok {
		return nil, false
	}
	return func(engine, session string) bool { return there(engine, session) || p.owns(engine, session) }, true
}

// owns reports whether OwnSession was told of a session. One that is there but damaged
// was written by it too.
func (p *Project) owns(engine, session string) bool {
	_, ours, err := p.sessions.Get(engine, session)
	return ours || err != nil
}

// OwnSession remembers that Marshal itself opened this session of an engine, for
// a plan, a review, the map or a conversation, so that LookForConversations does
// not take it for one that the user held. engine and session are as in
// LookForConversations. Call it when the session is open and before anything is
// said in it. It outlives a restart and RestoreCopy, and is in no copy. Without a
// session id there is nothing to remember, which is no error.
func (p *Project) OwnSession(engine, session string) error {
	if session == "" {
		return nil
	}
	return put(p.sessions, Record{Kind: engine, Key: session})
}
