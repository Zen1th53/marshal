package marshal

import (
	"time"

	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// memoryOfTerminal is what the memory cards of the terminal window need, answered
// by the memory branch.
func (r *root) memoryOfTerminal() terminal.Memory {
	return terminal.Memory{
		WaitingChanged: r.memory.WaitingChanged,
		Waiting: func() ([]terminal.Candidate, error) {
			all, err := r.memory.Waiting()
			return convert(all, func(c memory.Candidate) terminal.Candidate {
				var replaces *terminal.Remembered
				if c.Replaces != nil {
					old := toTerminalMemory(*c.Replaces)
					replaces = &old
				}
				return terminal.Candidate{Replaces: replaces, ID: c.ID, Title: c.Title, Body: c.Body, Kind: string(c.Kind), Changed: c.Changed,
					Choices: convert(c.Choices, func(o memory.Choice) terminal.QuestionChoice {
						return terminal.QuestionChoice{ID: o.ID, Label: o.Label}
					})}
			}), err
		},
		ChooseSeen: func(id, choice string, seen time.Time) error {
			return r.noteChosen(choice, r.memory.ChooseSeen(id, choice, seen))
		},
		Search: func(text string) ([]terminal.Remembered, error) {
			all, err := r.memory.Search(text)
			return convert(all, toTerminalMemory), err
		},
		Add: func(title, body, kind string) error {
			m, err := r.memory.Propose(memory.Text{Title: title, Body: body, Kind: memory.Kind(kind)}, memory.User, "")
			if err != nil {
				return err
			}
			return r.chooseMemory(m.ID, "keep")
		},
		EditSeen: func(id, title, body, kind string, seen time.Time) error {
			return r.memory.EditSeen(id, memory.Text{Title: title, Body: body, Kind: memory.Kind(kind)}, seen)
		},
		Forget: func(id, why string, seen time.Time) error { return r.noteForgotten(r.memory.Forget(id, why, seen)) },
		History: func(id string) ([]terminal.MemoryStep, error) {
			all, err := r.memory.History(id)
			return convert(all, func(s memory.Step) terminal.MemoryStep {
				out := terminal.MemoryStep{What: string(s.What), At: s.At, By: toTerminalProposer[s.By]}
				if s.Before != nil {
					out.Before = &terminal.MemoryText{Title: s.Before.Title, Body: s.Before.Body, Kind: string(s.Before.Kind)}
				}
				return out
			}), err
		},
		BringBack: r.memory.BringBack,
		Gone: func() ([]terminal.MemoryGone, error) {
			all, err := r.memory.Gone()
			return convert(all, func(g memory.Gone) terminal.MemoryGone {
				return terminal.MemoryGone{Title: g.Title, Kind: string(g.Kind), Kept: g.Kept, Why: g.Why, At: g.At}
			}), err
		},
		WriteFile: func() (string, []byte, error) {
			content, err := r.memory.WriteFile()
			return memory.FileName, content, err
		},
		LookInFile: func(content []byte) ([]terminal.MemoryInFile, error) {
			all, err := r.memory.LookInFile(content)
			return convert(all, func(m memory.InFile) terminal.MemoryInFile {
				return terminal.MemoryInFile{ID: m.ID, Title: m.Title, Body: m.Body, Kind: string(m.Kind), Known: m.Known}
			}), err
		},
		TakeFromFile: r.memory.TakeFromFile,
		NotTold: func() ([]terminal.NotTold, error) {
			all, err := r.memory.NotTold()
			return convert(all, func(h memory.Hidden) terminal.NotTold { return terminal.NotTold(h) }), err
		},
		Tell: r.memory.Tell,
	}
}

var toTerminalProposer = map[memory.Proposer]string{memory.User: "you", memory.Agent: "an engine"}

func toTerminalMemory(m memory.Memory) terminal.Remembered {
	return terminal.Remembered{ID: m.ID, Title: m.Title, Body: m.Body, Kind: string(m.Kind),
		By: toTerminalProposer[m.By], Made: m.Made, Changed: m.Changed}
}
