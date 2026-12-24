package marshal

import (
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// memoryOfTerminal is what the memory cards of the terminal window need, answered
// by the memory branch.
func (r *root) memoryOfTerminal() terminal.Memory {
	return terminal.Memory{
		Waiting: func() ([]terminal.Candidate, error) {
			all, err := r.memory.Waiting()
			return convert(all, func(c memory.Candidate) terminal.Candidate {
				var replaces *terminal.Remembered
				if c.Replaces != nil {
					old := toTerminalMemory(*c.Replaces)
					replaces = &old
				}
				return terminal.Candidate{Replaces: replaces, ID: c.ID, Title: c.Title, Body: c.Body, Kind: string(c.Kind),
					Choices: convert(c.Choices, func(o memory.Choice) terminal.QuestionChoice {
						return terminal.QuestionChoice{ID: o.ID, Label: o.Label}
					})}
			}), err
		},
		Choose: r.chooseMemory,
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
		Edit: func(id, title, body, kind string) error {
			return r.memory.Edit(id, memory.Text{Title: title, Body: body, Kind: memory.Kind(kind)})
		},
		Delete: r.forgetMemory,
	}
}

func toTerminalMemory(m memory.Memory) terminal.Remembered {
	return terminal.Remembered{ID: m.ID, Title: m.Title, Body: m.Body, Kind: string(m.Kind),
		By: map[memory.Proposer]string{memory.User: "you", memory.Agent: "an engine"}[m.By], Made: m.Made, Changed: m.Changed}
}
