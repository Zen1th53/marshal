package each

import (
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
)

// Choice is what was chosen for one engine. The names are kept to be shown when
// the engine cannot be asked. An engine without a choice has its usual one.
type Choice struct {
	Value  string `json:"value"`
	Name   string `json:"name"`
	Engine string `json:"engine"` // the engine's name
}

// Option is one thing that can be chosen.
type Option struct{ ID, Name, About string }

// Row is one engine with its options.
type Row struct {
	Engine, Name string
	Options      []Option
	Usual        string // the option that counts when nothing was chosen
}

// Drawn is a row as a window shows it.
type Drawn struct {
	Title   string
	Options []DrawnOption
	About   map[string]string // by the id of an option; nil when nothing is said
}

// DrawnOption is one thing to click.
type DrawnOption struct {
	ID, Name string
	Chosen   bool
}

// None is the value when nothing was chosen.
func None() []byte { return []byte("{}") }

// Read returns a saved value, by the id of the engine.
func Read(data []byte) map[string]Choice {
	var all map[string]Choice
	_ = json.Unmarshal(data, &all) // only what Fits is given
	return all
}

// Fits reports whether data is such a value. It does not ask whether the engines
// are there: a choice stays while its engine is away.
func Fits(data []byte) bool {
	var all map[string]Choice
	if json.Unmarshal(data, &all) != nil || all == nil {
		return false
	}
	for _, c := range all {
		if c.Value == "" {
			return false
		}
	}
	return true
}

// Merge puts the choice of one engine, from Pick, among those of the others.
func Merge(saved, one []byte) []byte {
	all := Read(saved)
	if all == nil {
		all = map[string]Choice{}
	}
	for engine, c := range Read(one) {
		if c.Value == "" {
			delete(all, engine)
		} else {
			all[engine] = c
		}
	}
	return write(all)
}

// Draw returns the rows of the setting id, then those of engines that only have a
// saved choice.
func Draw(id string, saved []byte, rows []Row) []Drawn {
	all := Read(saved)
	var drawn []Drawn
	listed := map[string]bool{}
	for _, row := range rows {
		listed[row.Engine] = true
		drawn = append(drawn, row.draw(id, all[row.Engine]))
	}
	for _, engine := range slices.Sorted(maps.Keys(all)) {
		if !listed[engine] {
			drawn = append(drawn, Row{Engine: engine, Name: all[engine].Engine}.draw(id, all[engine]))
		}
	}
	return drawn
}

func (r Row) draw(id string, chosen Choice) Drawn {
	if chosen.Value == "" {
		chosen.Value = r.Usual
	} else if !slices.ContainsFunc(r.Options, func(o Option) bool { return o.ID == chosen.Value }) {
		r.Options = append([]Option{{ID: chosen.Value, Name: chosen.Name}}, r.Options...)
	}
	d := Drawn{Title: r.Name}
	for _, o := range r.Options {
		click := id + "/" + url.PathEscape(r.Engine) + "/" + url.PathEscape(o.ID)
		d.Options = append(d.Options, DrawnOption{click, o.Name, o.ID == chosen.Value})
		if o.About != "" {
			if d.About == nil {
				d.About = map[string]string{}
			}
			d.About[click] = o.About
		}
	}
	return d
}

// Pick turns the id of a clicked option into the choice of one engine, for Merge.
// ok is false when it is not offered.
func Pick(id, click string, rows []Row) (one []byte, engine, value string, ok bool) {
	for _, row := range rows {
		for _, o := range row.Options {
			if click != id+"/"+url.PathEscape(row.Engine)+"/"+url.PathEscape(o.ID) {
				continue
			}
			c := Choice{o.ID, o.Name, row.Name}
			if o.ID == row.Usual {
				c.Value = "" // the usual one is no choice
			}
			return write(map[string]Choice{row.Engine: c}), row.Engine, o.ID, true
		}
	}
	return nil, "", "", false
}

// Words says what was chosen, or nothing when all is as usual.
func Words(saved []byte) string {
	all := Read(saved)
	var words []string
	for _, engine := range slices.Sorted(maps.Keys(all)) {
		words = append(words, all[engine].Engine+": "+all[engine].Name)
	}
	return strings.Join(words, " · ")
}

func write(all map[string]Choice) []byte {
	data, _ := json.Marshal(all) // plain strings: cannot fail
	return data
}
