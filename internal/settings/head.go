package settings

import (
	"bytes"
	"context"
	"embed"
	"io/fs"
	"sync"

	"github.com/Zen1th53/marshal/internal/settings/changes"
	"github.com/Zen1th53/marshal/internal/settings/choices"
	"github.com/Zen1th53/marshal/internal/settings/statusline"
)

// nodes is this branch's folder, so a new node below appears without an edit here.
//
//go:embed *
var nodes embed.FS

// Head is the head of this branch. It is safe for several goroutines.
type Head struct {
	mu    sync.Mutex // held while the stores are used, never while an engine is asked
	box   *choices.Box
	asked choices.Asked
	news  changes.Board[Change]
}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head {
	h := &Head{}
	h.join(Needs{})
	return h
}

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "settings", Nodes: nodes} }

// Connect gives the branch what it needs. Call it again when another project is
// opened or closed; the watchers are then told what is different there.
func (h *Head) Connect(n Needs) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = h.change(func() error { h.join(n); return nil })
}

func (h *Head) join(n Needs) {
	h.box = choices.NewBox(choices.Store(n.User), choices.Store(n.Project), choices.Line{
		Default: statusline.Default(),
		Fits:    func(data []byte) bool { _, ok := statusline.Read(data); return ok },
	})
	h.asked = choices.Asked{}
	if n.Modes != nil {
		h.asked.Modes = func(ctx context.Context, engineID string) ([]choices.Mode, error) {
			modes, err := n.Modes(ctx, engineID)
			var all []choices.Mode
			for _, m := range modes {
				all = append(all, choices.Mode(m))
			}
			return all, err
		}
	}
	if n.Engines != nil {
		h.asked.Engines = func(ctx context.Context) ([]choices.Named, error) {
			engines, err := n.Engines(ctx)
			var all []choices.Named
			for _, e := range engines {
				all = append(all, choices.Named(e))
			}
			return all, err
		}
	}
	if n.Models != nil {
		h.asked.Models = func(ctx context.Context, engineID string) ([]choices.Model, error) {
			models, err := n.Models(ctx, engineID)
			var all []choices.Model
			for _, m := range models {
				model := choices.Model{ID: m.ID, Name: m.Name}
				for _, e := range m.Efforts {
					model.Efforts = append(model.Efforts, choices.Named(e))
				}
				all = append(all, model)
			}
			return all, err
		}
	}
}

// List returns all settings under their headings, for a window to draw. It asks
// for the engines, for the permission modes of each, and for the models when an
// engine is chosen, so it takes as long as they do. The list is complete also when
// there is an error.
func (h *Head) List(ctx context.Context) ([]Group, error) {
	h.mu.Lock()
	data, _, _ := h.box.Value(choices.Start)
	asked := h.asked
	h.mu.Unlock()
	offer := asked.Ask(ctx, choices.ReadStart(data).Engine)
	menus := asked.Menus(ctx)

	h.mu.Lock()
	defer h.mu.Unlock()
	found, err := h.box.List(offer, menus)
	var groups []Group
	for _, g := range found {
		group := Group{Heading: g.Heading}
		for _, s := range g.Settings {
			group.Settings = append(group.Settings, setting(s))
		}
		groups = append(groups, group)
	}
	return groups, err
}

func setting(s choices.Setting) Setting {
	out := Setting{ID: s.ID, Title: s.Title, Why: s.Why, Kind: Kind(s.Kind), Words: s.Words,
		Default: s.Default, From: From(s.From), PerProject: s.PerProject, Note: s.Note}
	for _, p := range s.Parts {
		part := Part{Title: p.Title, About: p.About}
		for _, o := range p.Options {
			part.Options = append(part.Options, Option(o))
		}
		out.Parts = append(out.Parts, part)
	}
	if s.ID == choices.StatusLine {
		items, _ := statusline.Read(s.Value)
		for _, item := range items {
			out.Items = append(out.Items, Item(item))
		}
		out.Words = statusline.Words(items)
	}
	return out
}

// Set keeps the clicked option of a setting. When this project has its own value
// that one is changed, else the user's. A permission mode changes only its own
// engine's.
func (h *Head) Set(ctx context.Context, id, optionID string) error {
	h.mu.Lock()
	asked := h.asked
	h.mu.Unlock()
	data, err := choices.Chosen(ctx, asked, id, optionID)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.change(func() error { return h.box.Keep(id, data) })
}

// ShowInStatusLine turns an item of the status line on or off.
func (h *Head) ShowInStatusLine(itemID string, on bool) error {
	return h.changeLine(func(data []byte) ([]byte, bool) { return statusline.Show(data, itemID, on) })
}

// MoveInStatusLine moves an item of the status line one place.
func (h *Head) MoveInStatusLine(itemID string, earlier bool) error {
	return h.changeLine(func(data []byte) ([]byte, bool) { return statusline.Move(data, itemID, earlier) })
}

func (h *Head) changeLine(f func([]byte) ([]byte, bool)) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.change(func() error {
		data, _, _ := h.box.Value(choices.StatusLine) // Keep refuses when this failed
		data, ok := f(data)
		if !ok {
			return &choices.Problem{Sentence: "The status line does not have this item."}
		}
		return h.box.Keep(choices.StatusLine, data)
	})
}

// OnlyHere gives this project its own value of a setting, at first the present
// one; with own false the user's value counts here again.
func (h *Head) OnlyHere(id string, own bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.change(func() error { return h.box.Here(id, own) })
}

// Reset puts one setting back to its default. When this project has its own
// value, only that one is changed.
func (h *Head) Reset(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.change(func() error { return h.box.Back(id) })
}

// ResetAll puts every setting back to its default, the user's and this project's.
func (h *Head) ResetAll() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.change(h.box.BackAll)
}

// Values returns what counts now. With an error, what could not be read has its
// default, except FileChanges, which is then "ask". No mode of an engine is safe
// for all of them, so Permissions is then empty although one may have been chosen:
// do not start a conversation on it without saying so.
func (h *Head) Values() (Values, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now, err := h.look()
	return now.values(), err
}

// Watch returns every change from now on, until ctx ends. A slow reader misses
// only values that were changed again meanwhile.
func (h *Head) Watch(ctx context.Context) <-chan Change { return h.news.Watch(ctx) }

// change does f and tells the watchers what is different after it, also when f
// failed half way.
func (h *Head) change(f func() error) error {
	before, _ := h.look()
	err := f()
	after, _ := h.look()
	for _, id := range choices.IDs() {
		if was, is := before[id], after[id]; was.from != is.from || !bytes.Equal(was.data, is.data) {
			h.news.Tell(id, Change{ID: id, Now: after.values()})
		}
	}
	return err
}

// state is every value at one moment, by the id of its setting.
type state map[string]struct {
	data []byte
	from choices.From
}

func (h *Head) look() (state, error) {
	var problem error
	now := state{}
	for _, id := range choices.IDs() {
		data, from, err := h.box.Value(id)
		if err != nil {
			problem = err
		}
		entry := now[id]
		entry.data, entry.from = data, from
		now[id] = entry
	}
	return now, problem
}

func (s state) values() Values {
	word := func(id string) string { return choices.Text(s[id].data) }
	start := choices.ReadStart(s[choices.Start].data)
	var modes map[string]string
	for engine, chosen := range choices.ReadAllowed(s[choices.Permissions].data) {
		if modes == nil {
			modes = map[string]string{}
		}
		modes[engine] = chosen.Mode
	}
	return Values{
		Start:        Start{Engine: start.Engine, Model: start.Model, Effort: start.Effort},
		Appearance:   word(choices.Appearance),
		Navigation:   word(choices.Navigation),
		StatusLine:   statusline.Shown(s[choices.StatusLine].data),
		OpenWeb:      word(choices.OpenWeb) == "on",
		CrashReports: word(choices.CrashReports),
		Permissions:  modes,
		FileChanges:  word(choices.FileChanges),
	}
}
