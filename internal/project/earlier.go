package project

import (
	"fmt"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/project/state"
)

// Earlier is what an earlier Marshal left for this folder.
type Earlier struct {
	Found         bool                  // an earlier Marshal was used in this folder
	Mode          string                // "manual", "auto", or "" when none was chosen
	Unfinished    []EarlierRun          // Auto runs that were not closed, oldest first
	Conversations []EarlierConversation // newest first
}

// EarlierRun is an unfinished Auto run with the names of its Git branches. A
// branch may be gone, or not have been made yet.
type EarlierRun struct {
	ID       string
	Branches []string
}

// EarlierConversation is an old conversation, without its text.
type EarlierConversation struct {
	ID    string // for EarlierTurns
	Title string // one line
	Time  time.Time
}

// EarlierTurn is one thing that was said in an old conversation.
type EarlierTurn struct {
	Speaker string // "user" or "assistant"
	Text    string
	Time    time.Time // zero when it is not known
}

// earlierState remembers which sentences this handle has logged.
type earlierState struct {
	sync.Mutex
	told map[string]bool
}

// Earlier reads what an earlier Marshal left for this folder. It changes
// nothing there. What cannot be read is left out, with a line in the journal.
// It reads files each time and can take a while: call it off the first screen's
// path. Open does not call it.
func (p *Project) Earlier() Earlier {
	found, notes := state.Earlier(p.Folder).Read()
	p.tell(notes)
	e := Earlier{Found: found.Found, Mode: found.Mode}
	for _, r := range found.Unfinished {
		e.Unfinished = append(e.Unfinished, EarlierRun(r))
	}
	for _, c := range found.Conversations {
		e.Conversations = append(e.Conversations, EarlierConversation(c))
	}
	return e
}

// EarlierTurns returns the text of an old conversation, oldest turn first.
func (p *Project) EarlierTurns(id string) ([]EarlierTurn, error) {
	found, notes, err := state.Earlier(p.Folder).Turns(id)
	p.tell(notes)
	if err != nil {
		return nil, fmt.Errorf("the earlier conversation cannot be read: %w", err)
	}
	var turns []EarlierTurn
	for _, t := range found {
		turns = append(turns, EarlierTurn(t))
	}
	return turns, nil
}

// tell logs each sentence once for this handle.
func (p *Project) tell(notes []string) {
	p.earlier.Lock()
	defer p.earlier.Unlock()
	for _, n := range notes {
		if p.earlier.told[n] {
			continue
		}
		if p.earlier.told == nil {
			p.earlier.told = map[string]bool{}
		}
		p.earlier.told[n] = p.Log(Line{Text: n, Kind: "earlier"}) == nil
	}
}
