package choices

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
)

var permissions = own{
	first: write(map[string]Allowed{}),
	fits:  fitsAllowed,
	draw: func(data []byte, o Offered) ([]Part, string, string) {
		saved := ReadAllowed(data)
		maps.DeleteFunc(saved, func(engine string, _ Allowed) bool { return o.Off[engine] })
		return allowedParts(saved, o.menus), allowedWords(saved), o.menus.note
	},
	words: func(data []byte) string { return allowedWords(ReadAllowed(data)) },
	pick: func(ctx context.Context, a Asked, option string) ([]byte, error) {
		one, err := a.on().pickMode(ctx, option)
		return write(one), err
	},
	merge:  merge,
	strict: true, // the user's own may be looser than the project's
}

// Mode is one of an engine's own permission modes, in the engine's own words.
type Mode struct {
	ID, Name, About string
	Start           bool // the engine starts in this mode when nobody chooses
}

// Allowed is the mode chosen for one engine. The names are kept to be shown when
// the engine cannot be asked.
type Allowed struct {
	Mode       string `json:"mode"`
	ModeName   string `json:"modeName"`
	EngineName string `json:"engineName"`
}

// Menu is one engine with its modes, in the engine's order.
type Menu struct {
	Engine Named
	Modes  []Mode
}

// Menus are the modes that can be chosen.
type Menus struct {
	of   []Menu
	note string // one plain sentence when something could not be asked
}

const unlisted = "The permission modes could not be listed just now."

// Menus asks every engine for its modes, all at once. It may take long.
func (a Asked) Menus(ctx context.Context) Menus {
	if a.Engines == nil || a.Modes == nil {
		return Menus{note: unlisted}
	}
	engines, err := a.Engines(ctx)
	if err != nil {
		return Menus{note: unlisted}
	}
	m := Menus{of: make([]Menu, len(engines))}
	failed := make([]bool, len(engines))
	var wait sync.WaitGroup
	for i, e := range engines {
		wait.Add(1)
		go func() {
			defer wait.Done()
			modes, err := a.Modes(ctx, e.ID)
			if err != nil {
				modes, failed[i] = nil, true
			}
			m.of[i] = Menu{e, modes}
		}()
	}
	wait.Wait()
	if slices.Contains(failed, true) {
		m.note = "The permission modes of some engines could not be listed just now."
	}
	return m
}

func modeID(engine, mode string) string {
	return Permissions + "/" + url.PathEscape(engine) + "/" + url.PathEscape(mode)
}

// pickMode turns the id of an option back into the choice for one engine.
func (a Asked) pickMode(ctx context.Context, option string) (map[string]Allowed, error) {
	gone := refuse("This choice is not available just now.")
	path := strings.Split(option, "/")
	if len(path) != 3 || path[0] != Permissions || a.Engines == nil || a.Modes == nil {
		return nil, gone
	}
	engine, err := url.PathUnescape(path[1])
	if err != nil {
		return nil, gone
	}
	mode, err := url.PathUnescape(path[2])
	if err != nil {
		return nil, gone
	}
	engines, err := a.Engines(ctx)
	engineName, ok := name(engines, engine)
	if err != nil || !ok {
		return nil, gone
	}
	modes, err := a.Modes(ctx, engine)
	if err != nil {
		return nil, gone
	}
	for _, m := range modes {
		if m.ID == mode && mode != "" {
			return map[string]Allowed{engine: {Mode: mode, ModeName: m.Name, EngineName: engineName}}, nil
		}
	}
	return nil, gone
}

// ReadAllowed returns a saved choice of modes, by the id of the engine.
func ReadAllowed(data []byte) map[string]Allowed {
	var all map[string]Allowed
	_ = json.Unmarshal(data, &all) // Value returns only what fits
	return all
}

// fitsAllowed does not ask the engines: a choice stays while its engine is away.
func fitsAllowed(data []byte) bool {
	var all map[string]Allowed
	if json.Unmarshal(data, &all) != nil || all == nil {
		return false
	}
	for _, a := range all {
		if a.Mode == "" {
			return false
		}
	}
	return true
}

// merge puts the choice for one engine into a saved choice, so the others stay.
func merge(saved, one []byte) []byte {
	all := ReadAllowed(saved)
	if all == nil {
		all = map[string]Allowed{}
	}
	maps.Copy(all, ReadAllowed(one))
	return write(all)
}

// allowedParts are one row for each engine: the engines that can be asked, in
// their order, then those that only have a saved choice.
func allowedParts(saved map[string]Allowed, m Menus) []Part {
	var parts []Part
	row := func(engine Named, modes []Mode) {
		chosen, is := saved[engine.ID]
		if is && !slices.ContainsFunc(modes, func(x Mode) bool { return x.ID == chosen.Mode }) {
			modes = append([]Mode{{ID: chosen.Mode, Name: chosen.ModeName}}, modes...)
		}
		if len(modes) == 0 {
			return
		}
		part := Part{Title: engine.Name, About: map[string]string{}}
		for _, x := range modes {
			id := modeID(engine.ID, x.ID)
			part.Options = append(part.Options, Option{id, x.Name, is && x.ID == chosen.Mode || !is && x.Start})
			part.About[id] = x.About
		}
		parts = append(parts, part)
	}
	listed := map[string]bool{}
	for _, menu := range m.of {
		listed[menu.Engine.ID] = true
		row(menu.Engine, menu.Modes)
	}
	for _, id := range slices.Sorted(maps.Keys(saved)) {
		if !listed[id] {
			row(Named{id, saved[id].EngineName}, nil)
		}
	}
	return parts
}

func allowedWords(saved map[string]Allowed) string {
	var words []string
	for _, id := range slices.Sorted(maps.Keys(saved)) {
		words = append(words, saved[id].EngineName+": "+saved[id].ModeName)
	}
	if words == nil {
		return "Each engine's own start mode"
	}
	return strings.Join(words, " · ")
}
