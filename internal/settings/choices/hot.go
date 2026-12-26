package choices

import (
	"context"

	"github.com/Zen1th53/marshal/internal/settings/choices/heat"
)

// hot is what was chosen about the warnings of a hot computer.
var hot = own{
	first: heat.Choice{}.Write(),
	fits:  heat.Fits,
	draw: func(data []byte, o Offered) ([]Part, string, string) {
		var parts []Part
		for _, row := range heat.Read(data).Draw(Heat, o.degrees) {
			part := Part{Title: row.Title}
			for _, option := range row.Options {
				part.Options = append(part.Options, Option(option))
			}
			parts = append(parts, part)
		}
		return parts, hotWords(data), ""
	},
	words: hotWords,
	pick: func(_ context.Context, a Asked, option string) ([]byte, error) {
		if a.Degrees == nil || !a.Degrees() && option != "heat/on" && option != "heat/off" {
			return nil, refuse(notNow)
		}
		return write(option), nil
	},
	// What was picked is the clicked option, so that it changes only its own part.
	merge: func(saved, picked []byte) []byte {
		now, ok := heat.Read(saved).Click(Heat, Text(picked))
		if !ok {
			return nil
		}
		return now.Write()
	},
}

func hotWords(data []byte) string { return heat.Read(data).Words() }

// ReadHeat returns a saved choice about heat. Every zero is the usual value.
func ReadHeat(data []byte) (off bool, from, until float64, seconds int) {
	c := heat.Read(data)
	return c.Off, c.From, c.Until, c.Seconds
}

// EarlierHeat is a choice about heat of an earlier Marshal, nil when it was the usual
// one. Without degrees only the switch is left of it, and lost says that there was more.
func EarlierHeat(off bool, from, until float64, seconds int, degrees bool) (data []byte, lost bool) {
	c := heat.Choice{Off: off, From: from, Until: until, Seconds: seconds}.Usual()
	if !degrees {
		lost = c != heat.Choice{Off: off}
		c = heat.Choice{Off: off}
	}
	if c == (heat.Choice{}) {
		return nil, lost
	}
	return c.Write(), lost
}
