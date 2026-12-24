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
// Sessions of this Marshal lie in the same places. known says which they are,
// by the engine ("claude", "codex", "agy") and the engine's own id of the
// session; with nil they are listed too.
func (p *Project) LookForConversations(known func(engine, session string) bool) ([]EngineConversation, []string) {
	found, notes := state.Earlier(p.Folder).Look(known)
	var all []EngineConversation
	for _, c := range found {
		all = append(all, EngineConversation{ID: c.ID, Title: c.Title, Engine: c.Engine, Time: c.Time})
	}
	return all, notes
}
