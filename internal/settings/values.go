package settings

import (
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/Zen1th53/marshal/internal/settings/choices"
	"github.com/Zen1th53/marshal/internal/settings/statusline"
)

// state is every value at one moment.
type state struct {
	line statusline.Line
	of   map[string]entry // by the id of the setting
}

type entry struct {
	data []byte
	from choices.From
	lost bool   // it could not be read, so data is only the safe value
	note string // says that and what counts instead; also for a damaged record
}

func (h *Head) look() (state, error) {
	var problem error
	now := state{h.line, map[string]entry{}}
	for _, id := range choices.IDs() {
		data, from, note, err := h.box.Look(id)
		if err != nil {
			problem = err
		}
		now.of[id] = entry{data, from, err != nil, note}
	}
	return now, problem
}

func (s state) values() Values {
	word := func(id string) string { return choices.Text(s.of[id].data) }
	each := func(id string) map[string]string { return choices.ReadEach(s.of[id].data) }
	limit := func(id string) Limit {
		n, err := strconv.Atoi(word(id)) // choices.Usual is no number
		return Limit{Chosen: err == nil, Most: n}
	}
	v := Values{
		Appearance:     word(choices.Appearance),
		Navigation:     word(choices.Navigation),
		StatusLine:     s.line.Shown(s.of[choices.StatusLine].data),
		OpenWeb:        word(choices.OpenWeb) == "on",
		CrashReports:   word(choices.CrashReports),
		Memory:         word(choices.Memory) == "on",
		ClaudeServices: word(choices.ClaudeServices) == "on",
		Movement:       word(choices.Movement) == "on",
		Notices:        word(choices.Notices) == "on",
		Updates:        word(choices.Updates) == "on",
		EnginesOff:     slices.Sorted(maps.Keys(choices.ReadOff(s.of[choices.Engines].data))),
		Workers: Workers{
			AtOnce:      limit(choices.WorkersAtOnce),
			Minutes:     limit(choices.WorkerMinutes),
			Silent:      limit(choices.WorkerSilence),
			TestCommand: word(choices.TestCommand),
		},
	}
	var seconds int
	v.Heat.Off, v.Heat.From, v.Heat.Until, seconds = choices.ReadHeat(s.of[choices.Heat].data)
	v.Heat.Over = time.Duration(seconds) * time.Second
	off := func(engine string) bool { return slices.Contains(v.EnginesOff, engine) }
	if start := choices.ReadStart(s.of[choices.Start].data); !off(start.Engine) {
		v.Start = Start{start.Engine, start.Model, start.Effort}
	}
	for engine, chosen := range choices.ReadAllowed(s.of[choices.Permissions].data) {
		put(&v.Permissions, engine, chosen.Mode)
	}
	for _, id := range choices.IDs() {
		if note := s.of[id].note; note != "" {
			v.Unread = append(v.Unread, Unread{id, note})
		}
	}
	v.PermissionsUnknown = s.of[choices.Permissions].lost
	if accounts := each(choices.Accounts); len(accounts) > 0 {
		v.Accounts = accounts
	}
	workers := choices.ReadWorkers(s.of[choices.Workers].data)
	if !off(workers.Engine) {
		v.Workers.Engine = workers.Engine
	}
	for engine, b := range workers.Of {
		if !off(engine) {
			put(&v.Workers.Of, engine, Start{engine, b.Model, b.Effort})
		}
	}
	for engine, most := range each(choices.WorkersOfEngine) {
		if n, err := strconv.Atoi(most); err == nil && n > 0 {
			put(&v.Workers.OfEngine, engine, n)
		}
	}
	return v
}

func put[V any](m *map[string]V, key string, value V) {
	if *m == nil {
		*m = map[string]V{}
	}
	(*m)[key] = value
}
