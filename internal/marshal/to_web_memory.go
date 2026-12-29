package marshal

import (
	"time"

	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/web"
)

// memoryOfWeb is what the Web window's Memory needs, answered by the memory branch.
func (r *root) memoryOfWeb() web.MemoryNeeds {
	return web.MemoryNeeds{
		Changed: r.memory.Changed,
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
		ChooseSeen: r.chooseMemoryBeside,
		Search: func(text string) ([]web.Memory, error) {
			all, err := r.memory.Search(text)
			return convert(all, toWebMemory), err
		},
		Propose: func(title, body, kind string) error {
			_, err := r.memory.Propose(memory.Text{Title: title, Body: body, Kind: memory.Kind(kind)}, memory.User, "")
			return err
		},
		EditSeen: func(id, title, body, kind string, seen time.Time) error {
			return r.thenWithheld(r.memory.EditSeen(id, memory.Text{Title: title, Body: body, Kind: memory.Kind(kind)}, seen))
		},
		TellAgain: func(id string, seen time.Time) error { return r.thenWithheld(r.memory.TellAgain(id, seen)) },
		Forget:    r.forgetMemory,
		Stays:     r.staysAfterForget,
		History: func(id string) ([]web.MemoryStep, error) {
			all, err := r.memory.History(id)
			return convert(all, func(s memory.Step) web.MemoryStep {
				out := web.MemoryStep{What: string(s.What), At: s.At, By: string(s.By), Conversation: s.Conversation}
				if s.Before != nil {
					out.Before = &web.MemoryText{Title: s.Before.Title, Body: s.Before.Body, Kind: string(s.Before.Kind)}
				}
				return out
			}), err
		},
		BringBack: func(id string, at time.Time) error { return r.thenWithheld(r.memory.BringBack(id, at)) },
		Gone: func() ([]web.MemoryGone, error) {
			all, err := r.memory.Gone()
			return convert(all, func(g memory.Gone) web.MemoryGone {
				return web.MemoryGone{Title: g.Title, Kind: string(g.Kind), By: string(g.By), Kept: g.Kept, Why: g.Why, At: g.At}
			}), err
		},
		WriteFile: func() (string, []byte, error) {
			content, err := r.memory.WriteFile()
			return memory.FileName, content, err
		},
		LookInFile: func(content []byte) ([]web.MemoryInFile, error) {
			all, err := r.memory.LookInFile(content)
			return convert(all, func(m memory.InFile) web.MemoryInFile {
				return web.MemoryInFile{ID: m.ID, Title: m.Title, Body: m.Body, Kind: string(m.Kind), Made: m.Made, Known: m.Known}
			}), err
		},
		TakeFromFile: func(content []byte, ids []string) (int, error) {
			n, err := r.memory.TakeFromFile(content, ids)
			return n, r.thenWithheld(err)
		},
		NotTold: func() ([]web.MemoryHidden, error) {
			all, err := r.memory.NotTold()
			return convert(all, func(h memory.Hidden) web.MemoryHidden {
				return web.MemoryHidden{Reader: toWebEngineID(h.Reader), Author: toWebEngineID(h.Author)}
			}), err
		},
		Tell: func(reader, author string, told bool) error {
			return r.memory.Tell(fromWebEngineID(reader), fromWebEngineID(author), told)
		},
	}
}

func toWebMemory(m memory.Memory) web.Memory {
	return web.Memory{ID: m.ID, Title: m.Title, Body: m.Body, Kind: string(m.Kind), By: string(m.By),
		Conversation: m.Conversation, Made: m.Made, Changed: m.Changed, Withheld: m.Withheld}
}
