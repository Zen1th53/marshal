package project

import (
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/project/state"
)

// EarlierKnown is what an earlier Marshal knew about this project. Whoever
// takes it over does so once and remembers that: what the user forgets or
// changes afterwards must not come back from here.
type EarlierKnown struct {
	Memories []EarlierMemory // oldest first
	Map      *EarlierMap     // nil when no map was accepted
	Start    EarlierStart    // empty when nothing was chosen
}

// EarlierMemory is one remembered thing.
type EarlierMemory struct {
	ID        string // the same each time; never show it
	Title     string // may be empty
	Body      string // up to 16 KB
	Category  string // "decision", "requirement", "preference", "architecture", "done" or "note"
	Confirmed bool   // the user had confirmed it; otherwise it still waited for an answer
	Time      time.Time
}

// EarlierMap is the map that the user accepted last, as it was then.
type EarlierMap struct {
	Purpose  string // what the project is for
	Revision int64
	Accepted time.Time
	Parts    []EarlierPart
	Lines    []EarlierLine
	Rules    []string // what must stay true, and what must not be done
}

// EarlierPart is a piece of the project.
type EarlierPart struct {
	ID     string
	Does   string
	Parent string // "" when it lies in no other part
	// Paths are relative to the project's folder: a file, a folder with all that
	// is in it, or "folder/*" for only the files directly in the folder. Some may
	// be gone by now. Where two parts name a file, the longer path counts.
	Paths []string
}

// EarlierLine says that one part uses another.
type EarlierLine struct {
	From, To string
	Label    string // may be empty
	Stated   bool   // somebody said so; it was not read from the code
	Planned  bool   // it was not in the code yet
}

// EarlierStart is what the Marshal's conversation was started with here.
type EarlierStart struct{ Engine, Model, Effort string }

// EarlierSettings is what the user had chosen for every project, where that
// choice still exists. "" means that nothing was chosen.
type EarlierSettings struct {
	CrashReports string // "ask", "always" or "never"
	OpenWeb      string // "on" or "off"
	Appearance   string // "light" or ""
	Limits       string // "on" or "off": read the limits with the user's Claude sign-in
	Animation    string // "on" or "off"
}

// EarlierKnown reads the memories, the accepted map and the chosen model. As
// Earlier, it changes nothing, can take a while, and leaves out what cannot be
// read with a line in the journal.
func (p *Project) EarlierKnown() EarlierKnown {
	found, notes := state.Earlier(p.Folder).Known()
	p.tell(notes)
	k := EarlierKnown{Start: EarlierStart(found.Start)}
	for _, m := range found.Memories {
		k.Memories = append(k.Memories, EarlierMemory(m))
	}
	if m := found.Map; m != nil {
		k.Map = &EarlierMap{Purpose: m.Purpose, Revision: m.Revision, Accepted: m.Accepted, Rules: m.Rules}
		for _, x := range m.Parts {
			k.Map.Parts = append(k.Map.Parts, EarlierPart(x))
		}
		for _, x := range m.Lines {
			k.Map.Lines = append(k.Map.Lines, EarlierLine(x))
		}
	}
	return k
}

// EarlierRunning reports whether an earlier Marshal has this folder open now.
// It answers at once and stops nothing.
func (p *Project) EarlierRunning() bool { return state.Earlier(p.Folder).Running() }

// EarlierSettings reads the user's own settings of an earlier Marshal. They
// belong to no project.
func (h *Head) EarlierSettings() (EarlierSettings, error) {
	found, err := state.EarlierUser()
	if err != nil {
		return EarlierSettings{}, fmt.Errorf("the settings of an earlier Marshal cannot be read: %w", err)
	}
	return EarlierSettings(found), nil
}
