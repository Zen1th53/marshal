package earlier

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Reader reads what an earlier Marshal left for one folder. It never writes or
// removes anything there, nor in the histories of the engines, and holds no lock.
type Reader struct {
	Folder string // absolute, symbolic links resolved

	// anyone also reads what was said with an engine without an earlier Marshal.
	anyone bool
}

// Before is what there is.
type Before struct {
	Found         bool   // an earlier Marshal was used in this folder
	Mode          string // "manual", "auto", or "" when none was chosen
	Unfinished    []Run  // Auto runs that were not closed
	Waiting       []Built
	Planned       []Planned
	Conversations []Conversation
}

// Run is an unfinished Auto run with the branches its work is on.
type Run struct {
	ID       string
	Branches []string
	Goal     string // one line; what it was to do
	Joined   string // of Branches, the one where finished tasks were put together; "" before the first
	Whole    bool   // all its tasks are in Joined
}

// Built is a task that was finished in Manual and not merged.
type Built struct{ Title, Branch, Commit string }

// Planned is a task that has no result yet.
type Planned struct {
	ID, Title, Do, Done string
	After, Files        []string
}

// Conversation is one entry of the list, without its text.
type Conversation struct {
	ID    string // only for Turns
	Title string // one line
	Time  time.Time
}

// Turn is one thing that was said.
type Turn struct {
	Speaker string // User or Assistant
	Text    string
	Time    time.Time // zero when it is not known
}

const (
	User      = "user"
	Assistant = "assistant"
)

// ErrGone means that there is no such conversation, or not any more.
var ErrGone = errors.New("this earlier conversation is not there any more")

// Read returns what there is, newest conversation first, and a plain sentence
// for each thing that had to be left out.
func (r Reader) Read() (Before, []string) {
	var b Before
	var notes []string
	if !r.used() {
		return b, nil
	}
	b.Found = true
	st := r.state()
	notes = append(notes, st.notes...)
	b.Mode, b.Unfinished, b.Waiting, b.Planned = st.mode, st.runs, st.built, st.planned

	kept, unclear, err := r.journal()
	if err != nil {
		notes = append(notes, "The conversations saved by an earlier Marshal could not be read and were left out.")
	} else if unclear {
		notes = append(notes, "A part of the list of earlier conversations could not be read and was left out.")
	}
	began := map[string]time.Time{} // of an engine's session, when Marshal saved it itself
	for _, c := range kept {
		b.Conversations = append(b.Conversations, c.Conversation)
		if c.session != "" {
			began[c.session] = c.began
		}
	}
	add := func(found []source, note string) {
		if note != "" {
			notes = append(notes, note)
		}
		for _, h := range found {
			// The engine's copy of a conversation that is in the list already. One
			// that began earlier has more in it and stays.
			if at, ok := began[h.session]; ok && !h.began.IsZero() && !h.began.Before(at.Add(-time.Minute)) {
				continue
			}
			b.Conversations = append(b.Conversations, h.Conversation)
		}
	}
	if st.failed != nil { // what the user forbade to read is not known
		notes = append(notes, "The histories of the engines were not looked at, because the state saved by an earlier Marshal could not be read.")
	} else {
		for _, e := range engines {
			add(r.histories(e, st))
		}
		found, _, refused, err := r.openCode(st, "")
		add(found, noteFor("OpenCode", refused, err != nil))
	}
	if len(b.Conversations) == 0 {
		c, turns, err := r.tail()
		if err != nil {
			notes = append(notes, "The last messages saved by an earlier Marshal could not be read and were left out.")
		} else if len(turns) > 0 {
			b.Conversations = append(b.Conversations, c)
		}
	}
	slices.SortStableFunc(b.Conversations, func(x, y Conversation) int {
		return cmp.Or(y.Time.Compare(x.Time), cmp.Compare(x.ID, y.ID))
	})
	return b, notes
}

// Turns returns what was said in a conversation of the list, oldest first, and
// a plain sentence when something in it had to be left out.
func (r Reader) Turns(id string) ([]Turn, []string, error) {
	from, name, _ := strings.Cut(id, "/")
	if from == fromAnyone {
		r.anyone = true
		if from, name, _ = strings.Cut(name, "/"); !slices.ContainsFunc(engines, func(e engine) bool { return e.name == from }) {
			return nil, nil, ErrGone
		}
	}
	if !r.used() {
		return nil, nil, ErrGone
	}
	switch from {
	case fromJournal:
		return r.journalTurns(name)
	case fromTail:
		_, turns, err := r.tail()
		if err == nil && len(turns) == 0 {
			err = ErrGone
		}
		return turns, nil, err
	}
	st := r.state()
	if st.failed != nil {
		return nil, nil, st.failed
	}
	if from == fromOpenCode && name != "" {
		_, turns, _, err := r.openCode(st, name)
		if err == nil && len(turns[name]) == 0 {
			err = ErrGone
		}
		return turns[name], nil, err
	}
	for _, e := range engines {
		if e.name == from {
			return r.historyTurns(e, st, name)
		}
	}
	return nil, nil, ErrGone
}

// used reports whether an earlier Marshal kept anything here. Without it no
// engine's history is looked at.
func (r Reader) used() bool {
	if r.anyone {
		return true
	}
	for _, name := range []string{stateName, journalName, tailName} {
		if info, err := os.Stat(r.path(name)); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// lastUsed is when the earlier Marshal last wrote here. The engines keep what
// is said with this Marshal, or with none, in the same places as before: what
// began after that moment is nothing of the earlier one.
func (r Reader) lastUsed() time.Time {
	if r.anyone {
		return time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC) // there is no such moment
	}
	var last time.Time
	for _, name := range []string{"", "claude", "codex", "opencode", "antigravity", "agy"} {
		entries, _ := os.ReadDir(r.path(name))
		for _, e := range entries {
			if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.ModTime().After(last) {
				last = info.ModTime()
			}
		}
	}
	return last
}

func (r Reader) path(name string) string { return filepath.Join(r.Folder, ".marshal", name) }

func missing(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// title makes one short line of a message.
func title(text string) string {
	line := []rune(strings.Join(strings.Fields(text), " "))
	if len(line) > 120 {
		return strings.TrimSpace(string(line[:119])) + "…"
	}
	return string(line)
}

// firstAsked is the user's first message, or nothing.
func firstAsked(turns []Turn) string {
	for _, t := range turns {
		if t.Speaker == User {
			return t.Text
		}
	}
	return ""
}
