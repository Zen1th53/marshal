package project

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/project/state"
)

// Earlier is what an earlier Marshal left for this folder.
type Earlier struct {
	Found bool   // an earlier Marshal was used in this folder
	Mode  string // "manual", "auto", or "" when none was chosen
	// Running says that an earlier Marshal has the folder open now. Its unfinished
	// runs then go on there and can still be delivered by it: nothing was closed.
	Running       bool
	Unfinished    []EarlierRun          // Auto runs that were not closed, oldest first
	Waiting       []EarlierTask         // tasks finished in Manual and not merged, oldest first
	Planned       []EarlierPlanned      // tasks without a result, oldest first
	Conversations []EarlierConversation // newest first
}

// EarlierRun is an unfinished Auto run with the names of its Git branches. A
// branch may be gone, or not have been made yet.
type EarlierRun struct {
	ID       string
	Branches []string
	Goal     string // what it was to do, one line; may be empty
	// Joined is the one of Branches with all its finished tasks together, "" when no
	// task got that far. Whole says that every task is in it.
	Joined string
	Whole  bool
}

// EarlierTask is work that a worker of an earlier Marshal finished in Manual, and that
// waited there for a merge. The state of then is all that is known here: the branch may
// be gone, and Commit may have been merged since by other means. Whoever has Git looks.
type EarlierTask struct {
	Title  string // one line
	Branch string
	Commit string // the finished work, on Branch
}

// EarlierPlanned is a task that was planned in an earlier Marshal and has no result: of a
// Manual plan, or of an Auto plan that was not started. While Running, a worker there may
// be at it just now.
type EarlierPlanned struct {
	ID    string   // the same each time, and of no other task here; never show it
	Title string   // one line
	Do    string   // what is to be done; may be empty
	Done  string   // when it is done, a line for each point; may be empty
	After []string // the IDs of those it waits for, also of finished ones that are not in the list
	Files []string // relative to the project's folder; it was to keep to these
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

// EarlierFound is an old conversation in which a text was found.
type EarlierFound struct {
	EarlierConversation
	Excerpt string // one line around the first place; "" when only the title has it
}

// earlierState remembers which sentences this handle has logged, and the texts that
// FindEarlier has read.
type earlierState struct {
	sync.Mutex
	told  map[string]bool
	texts state.EarlierTexts
}

// Earlier reads what an earlier Marshal left for this folder. It changes
// nothing there. What cannot be read is left out, with a line in the journal.
// It reads files each time and can take a while: call it off the first screen's
// path. Open does not call it.
func (p *Project) Earlier() Earlier {
	running := p.EarlierRunning() // before its state, which it may be changing
	found, notes := state.Earlier(p.Folder).Read()
	p.tell(notes)
	e := Earlier{Found: found.Found, Running: running, Mode: found.Mode}
	for _, t := range found.Waiting {
		e.Waiting = append(e.Waiting, EarlierTask(t))
	}
	for _, t := range found.Planned {
		e.Planned = append(e.Planned, EarlierPlanned(t))
	}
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

// FindEarlier looks for a text in the titles and the words of the conversations that
// Earlier lists, newest first, without regard to capital letters. The first search reads
// them all and can take a while. Later ones look through the list again, but not through
// the long texts of Claude Code and Codex, unless something was added. So search when the
// user has stopped typing, not at each letter. It ends early with ctx.
func (p *Project) FindEarlier(ctx context.Context, text string) []EarlierFound {
	hits, notes := state.Earlier(p.Folder).Find(ctx, text, &p.earlier.texts)
	p.tell(notes)
	var all []EarlierFound
	for _, h := range hits {
		all = append(all, EarlierFound{EarlierConversation(h.Conversation), h.Excerpt})
	}
	return all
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
