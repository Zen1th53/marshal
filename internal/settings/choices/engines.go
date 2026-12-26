package choices

import (
	"context"
	"maps"
	"slices"

	"github.com/Zen1th53/marshal/internal/settings/choices/each"
)

// Account is one account of an engine.
type Account struct {
	Engine, ID, Name, About string
	Usual                   bool // the one that counts when nobody chooses
}

const notNow = "This choice is not available just now."

// enginesUsed keeps only what is off, so an engine that comes later is on.
var enginesUsed = own{
	first: each.None(),
	fits:  each.Fits,
	draw: func(data []byte, o Offered) ([]Part, string, string) {
		return drawn(Engines, data, onOffRows(withSaved(o.engines, data))), usedWords(data), o.enginesNote
	},
	words: usedWords,
}

// EngineChange asks for the available engines before locking. The returned
// function checks the click against the record it will replace under the lock.
func (a Asked) EngineChange(ctx context.Context, option string) (func(*Box) error, error) {
	engines, note := a.listed(ctx)
	if note != "" {
		return nil, refuse(note)
	}
	return func(b *Box) error {
		saved, from, err := b.present(Engines)
		if err != nil {
			return err
		}
		// An absent engine may be switched back on, but cannot keep another off.
		one, _, value, ok := each.Pick(Engines, option, onOffRows(withSaved(engines, saved)))
		if !ok {
			return refuse(notNow)
		}
		data := each.Merge(saved, one)
		if value == "off" {
			off := ReadOff(data)
			if !slices.ContainsFunc(engines, func(e Named) bool { return !off[e.ID] }) {
				return refuse("One engine must stay on.")
			}
		}
		return b.put(from == FromProject, Engines, data)
	}, nil
}

// workersOfEngine is how many workers of one engine run at the same time.
var workersOfEngine = own{
	first: each.None(),
	fits:  each.Fits,
	draw: func(data []byte, o Offered) ([]Part, string, string) {
		engines := slices.DeleteFunc(slices.Clone(o.engines), func(e Named) bool { return o.Off[e.ID] })
		return drawn(WorkersOfEngine, data, limitRows(withSaved(engines, data))), limitWords(data), o.enginesNote
	},
	words: limitWords,
	pick: func(ctx context.Context, a Asked, option string) ([]byte, error) {
		engines, note := a.listed(ctx)
		if note != "" {
			return nil, refuse(note)
		}
		one, _, _, ok := each.Pick(WorkersOfEngine, option, limitRows(engines))
		if !ok {
			return nil, refuse(notNow)
		}
		return one, nil
	},
	merge:  each.Merge,
	strict: true, // the user's own may let more run than the project's
}

// accounts is which account of an engine is used.
var accounts = own{
	first: each.None(),
	fits:  each.Fits,
	draw: func(data []byte, o Offered) ([]Part, string, string) {
		note := o.accountsNote
		if note == "" {
			note = o.enginesNote
		}
		return drawn(Accounts, data, accountRows(o.engines, o.accounts, data)), accountWords(data), note
	},
	words: accountWords,
	pick: func(ctx context.Context, a Asked, option string) ([]byte, error) {
		engines, note := a.listed(ctx)
		if note != "" {
			return nil, refuse(note)
		}
		all, note := a.accounts(ctx)
		if note != "" {
			return nil, refuse(note)
		}
		// A row for every engine that has an account, so that the only one left can
		// be chosen in place of one that is gone.
		one, _, _, ok := each.Pick(Accounts, option, everyAccount(engines, all))
		if !ok {
			return nil, refuse(notNow)
		}
		return one, nil
	},
	merge: each.Merge,
}

func (a Asked) accounts(ctx context.Context) ([]Account, string) {
	const unlisted = "The accounts could not be listed just now."
	if a.Accounts == nil {
		return nil, unlisted
	}
	all, err := a.Accounts(ctx)
	if err != nil {
		return nil, unlisted
	}
	return all, ""
}

// ReadEach returns what was chosen for each engine.
func ReadEach(data []byte) map[string]string {
	all := map[string]string{}
	for engine, c := range each.Read(data) {
		all[engine] = c.Value
	}
	return all
}

// ReadOff returns the engines that are switched off, from the value of Engines.
func ReadOff(data []byte) map[string]bool {
	off := map[string]bool{}
	for engine, c := range each.Read(data) {
		if c.Value == "off" {
			off[engine] = true
		}
	}
	return off
}

func usedWords(data []byte) string {
	if words := each.Words(data); words != "" {
		return words
	}
	return "All"
}

func limitWords(data []byte) string {
	if words := each.Words(data); words != "" {
		return words
	}
	return "No limit for a single engine"
}

func accountWords(data []byte) string {
	if words := each.Words(data); words != "" {
		return words
	}
	return "Each engine's usual one"
}

// withSaved adds the engines that only have a saved choice: their options do not
// depend on them.
func withSaved(engines []Named, data []byte) []Named {
	all := each.Read(data)
	for _, id := range slices.Sorted(maps.Keys(all)) {
		if _, there := name(engines, id); !there {
			engines = append(engines[:len(engines):len(engines)], Named{id, all[id].Engine})
		}
	}
	return engines
}

func rows(engines []Named, usual string, options []each.Option) []each.Row {
	var all []each.Row
	for _, e := range engines {
		all = append(all, each.Row{Engine: e.ID, Name: e.Name, Options: options, Usual: usual})
	}
	return all
}

func onOffRows(engines []Named) []each.Row {
	return rows(engines, "on", []each.Option{{ID: "on", Name: "On"}, {ID: "off", Name: "Off"}})
}

var limitOptions = []each.Option{{ID: "0", Name: "No limit of its own"}, {ID: "1", Name: "1"}, {ID: "2", Name: "2"},
	{ID: "3", Name: "3"}, {ID: "4", Name: "4"}, {ID: "6", Name: "6"}, {ID: "8", Name: "8"}}

func limitRows(engines []Named) []each.Row {
	return rows(engines, "0", limitOptions)
}

// accountRows has a row for each engine where there is something to choose: it has
// several accounts, or the chosen one may be gone.
func accountRows(engines []Named, accounts []Account, data []byte) []each.Row {
	saved := each.Read(data)
	return slices.DeleteFunc(everyAccount(engines, accounts), func(r each.Row) bool {
		_, chosen := saved[r.Engine]
		return len(r.Options) < 2 && !chosen
	})
}

func everyAccount(engines []Named, accounts []Account) []each.Row {
	var all []each.Row
	for _, e := range engines {
		row := each.Row{Engine: e.ID, Name: e.Name}
		for _, a := range accounts {
			if a.Engine == e.ID {
				row.Options = append(row.Options, each.Option{ID: a.ID, Name: a.Name, About: a.About})
				if a.Usual {
					row.Usual = a.ID
				}
			}
		}
		if row.Options != nil {
			all = append(all, row)
		}
	}
	return all
}

func drawn(id string, data []byte, rows []each.Row) []Part {
	var parts []Part
	for _, d := range each.Draw(id, data, rows) {
		part := Part{Title: d.Title, About: d.About}
		for _, o := range d.Options {
			part.Options = append(part.Options, Option(o))
		}
		parts = append(parts, part)
	}
	return parts
}
