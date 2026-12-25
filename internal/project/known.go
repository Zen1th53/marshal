package project

import (
	"context"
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
	Work     EarlierWork
	// Leads is the engine that the Marshal itself ran on here, chosen or not, with its
	// name of then; "" when that is not known.
	Leads string
	// Memory and Notices are "off" when they were switched off in this project, else "".
	Memory, Notices string
	// Unread says that some of the settings are there and could not be read, so that
	// nobody takes them for something that was never chosen. Look again another time.
	Unread bool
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

// EarlierWork is what was chosen for the workers of this project; 0 and nil are
// nothing. Engines have their names of then, such as "agy" and "opencode".
type EarlierWork struct {
	AtOnce, Minutes int
	OfEngine        map[string]int
	Silent          int                     // minutes until the word about a silent worker
	NeverSilent     bool                    // that word was switched off
	Models          map[string]EarlierStart // Engine is empty in each
	Off             []string                // engines that were off for workers
	TestCommand     bool                    // the beginning of a test command was kept
	Other           []string                // as in EarlierSettings
}

// EarlierSettings is what the user had chosen for every project, where that
// choice still exists. "" means that nothing was chosen.
type EarlierSettings struct {
	CrashReports string // "ask", "always" or "never"
	OpenWeb      string // "on" or "off"
	Appearance   string // "light" or ""
	Updates      string // "on" or "off"
	Movement     string // "on" or "off"
	CodexHome    string // the folder of the chosen Codex account, such as "~/.codex-2"
	// Other names in plain words, for the middle of a sentence, what was chosen and has
	// no like in this Marshal, such as "the look for high contrast".
	Other []string
}

// EarlierKnown reads the memories, the accepted map and what was chosen here. As
// Earlier, it changes nothing, can take a while, and leaves out what cannot be
// read with a line in the journal.
func (p *Project) EarlierKnown() EarlierKnown {
	found, notes := state.Earlier(p.Folder).Known()
	p.tell(notes)
	w := found.Work
	k := EarlierKnown{Start: EarlierStart(found.Start), Memory: found.Memory, Notices: found.Notices, Unread: found.Unread, Leads: found.Leads,
		Work: EarlierWork{AtOnce: w.AtOnce, Minutes: w.Minutes, OfEngine: w.OfEngine, Silent: w.Silent, NeverSilent: w.NeverSilent,
			Off: w.Off, TestCommand: w.TestCommand, Other: w.Other}}
	for engine, s := range w.Models {
		if k.Work.Models == nil {
			k.Work.Models = map[string]EarlierStart{}
		}
		k.Work.Models[engine] = EarlierStart(s)
	}
	for _, m := range found.Memories {
		k.Memories = append(k.Memories, EarlierMemory(m))
	}
	if m := found.Map; m != nil {
		k.Map = &EarlierMap{Purpose: m.Purpose, Accepted: m.Accepted, Rules: m.Rules}
		for _, x := range m.Parts {
			k.Map.Parts = append(k.Map.Parts, EarlierPart(x))
		}
		for _, x := range m.Lines {
			k.Map.Lines = append(k.Map.Lines, EarlierLine(x))
		}
	}
	return k
}

// EarlierRuns tells at once whether an earlier Marshal has this folder open, and then
// each time when that has changed: it can be started after this one. Of changes that
// are not taken only the last is kept. The channel is closed when ctx ends.
func (p *Project) EarlierRuns(ctx context.Context) <-chan bool {
	return state.Earlier(p.Folder).Runs(ctx, 5*time.Second)
}

// EarlierSettings reads the user's own settings of an earlier Marshal. They
// belong to no project. The choice about a hot computer is not among them, because
// HeatGuard has it by itself; Other names it when it makes no sense here.
func (h *Head) EarlierSettings() (EarlierSettings, error) {
	found, err := state.EarlierUser()
	if err != nil {
		return EarlierSettings{}, fmt.Errorf("the settings of an earlier Marshal cannot be read: %w", err)
	}
	if old := earlierHeat(); !old.Off && old.Check() != nil {
		found.Other = append(found.Other, "the temperatures for a hot computer")
	}
	return EarlierSettings(found), nil
}
