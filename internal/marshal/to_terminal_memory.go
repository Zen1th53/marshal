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
				return terminal.Candidate{ID: c.ID, Title: c.Title, Body: c.Body, Kind: string(c.Kind),
					Choices: convert(c.Choices, func(o memory.Choice) terminal.QuestionChoice {
						return terminal.QuestionChoice{ID: o.ID, Label: o.Label}
					})}
			}), err
		},
		Choose: r.memory.Choose,
	}
}
