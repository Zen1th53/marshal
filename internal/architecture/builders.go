package architecture

import (
	"errors"
	"slices"

	"github.com/Zen1th53/marshal/internal/architecture/builders"
)

// Builder is who builds a part. An empty field is left to the Marshal.
type Builder struct{ Engine, Model, Effort string }

// Builders returns whom the user chose for the parts, by the part's id. A part
// without a choice is not in it.
func (p *Project) Builders() (map[string]Builder, error) {
	all, err := p.builders.All()
	if err != nil {
		return nil, err
	}
	out := map[string]Builder{}
	for part, b := range all {
		out[part] = Builder(b)
	}
	return out, nil
}

// ChooseBuilder keeps who builds a part of the newest map; an empty Builder takes
// the choice away. The Marshal reads it with the tool project_map.
func (p *Project) ChooseBuilder(part string, who Builder) error {
	m, err := p.Map()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(m.Parts, func(x Part) bool { return x.ID == part }) {
		return errors.New("this part is not on the map")
	}
	return p.builders.Choose(part, builders.Builder(who))
}
