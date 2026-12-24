package marshal

import (
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/web"
)

// memoryOfWeb is what the Web window's Memory needs, answered by the memory branch.
func (r *root) memoryOfWeb() web.MemoryNeeds {
	return web.MemoryNeeds{
		Waiting: func() ([]web.Candidate, error) {
			all, err := r.memory.Waiting()
			return convert(all, func(c memory.Candidate) web.Candidate {
				var replaces *web.Memory
				if c.Replaces != nil {
					old := toWebMemory(*c.Replaces)
					replaces = &old
				}
				return web.Candidate{Memory: toWebMemory(c.Memory), Replaces: replaces,
					Choices: convert(c.Choices, func(o memory.Choice) web.MemoryChoice { return web.MemoryChoice(o) })}
			}), err
		},
		Choose: r.chooseMemory,
		Search: func(text string) ([]web.Memory, error) {
			all, err := r.memory.Search(text)
			return convert(all, toWebMemory), err
		},
		Propose: func(title, body, kind string) error {
			_, err := r.memory.Propose(memory.Text{Title: title, Body: body, Kind: memory.Kind(kind)}, memory.User, "")
			return err
		},
		Edit: func(id, title, body, kind string) error {
			return r.memory.Edit(id, memory.Text{Title: title, Body: body, Kind: memory.Kind(kind)})
		},
		Delete: r.forgetMemory,
	}
}

func toWebMemory(m memory.Memory) web.Memory {
	return web.Memory{ID: m.ID, Title: m.Title, Body: m.Body, Kind: string(m.Kind), By: string(m.By),
		Conversation: m.Conversation, Made: m.Made, Changed: m.Changed}
}
