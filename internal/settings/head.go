package settings

import (
	"bytes"
	"context"
	"embed"
	"io/fs"
	"strings"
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
	mu     sync.Mutex // held while the stores are used, never while an engine is asked
	box    *choices.Box
	asked  choices.Asked
	line   statusline.Line
	stores map[bool]Store // the user's, and with true the project's
	who    string         // who makes the change that is being made
	news   changes.Board[Change]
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
	line := statusline.New(n.LineItems)
	h.line = line
	h.box = choices.NewBox(choices.Store(n.User), choices.Store(n.Project), choices.Line{
		Default: line.Default(),
		Fits:    func(data []byte) bool { _, ok := line.Read(data); return ok },
		Words:   func(data []byte) string { items, _ := line.Read(data); return statusline.Words(items) },
	})
	h.stores = map[bool]Store{false: n.User, true: n.Project}
	h.box.Wrote = h.wrote
	h.asked = choices.Asked{Commands: n.TestCommands, Remembered: n.Remembered, Known: func() (all []choices.Named) {
		if n.Known != nil {
			for _, e := range n.Known() {
				all = append(all, choices.Named(e))
			}
		}
		return all
	}, Shown: map[string]bool{}}
	for _, id := range n.Obeyed {
		h.asked.Shown[id] = true
	}
	if n.Accounts != nil {
		h.asked.Accounts = func(ctx context.Context) ([]choices.Account, error) {
			accounts, err := n.Accounts(ctx)
			var all []choices.Account
			for _, a := range accounts {
				all = append(all, choices.Account{Engine: a.Engine, ID: a.ID, Name: a.Name, About: a.About, Usual: a.Usual})
			}
			return all, err
		}
	}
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
// for the engines, for the permission modes of each, and for the models of the
// chosen ones, so it takes as long as they do. The list is complete also when
// there is an error.
func (h *Head) List(ctx context.Context) ([]Group, error) {
	h.mu.Lock()
	start, _, _ := h.box.Value(choices.Start)
	workers, _, _ := h.box.Value(choices.Workers)
	asked := h.askedNow()
	h.mu.Unlock()
	offered := asked.All(ctx, choices.ReadStart(start).Engine, choices.ReadWorkers(workers).Engine)

	h.mu.Lock()
	defer h.mu.Unlock()
	found, err := h.box.List(offered)
	outside := h.outside()
	var groups []Group
	for _, g := range found {
		group := Group{Heading: g.Heading}
		for _, s := range g.Settings {
			if s.ID == choices.StatusLine {
				group.Settings = append(group.Settings, h.arrangements(s))
			}
			one := h.setting(s)
			h.lastChange(&one)
			if one.Outside = outside[s.ID]; one.Outside {
				one.Note = strings.TrimSpace(one.Note + " " + changedOutside)
			}
			group.Settings = append(group.Settings, one)
		}
		groups = append(groups, group)
	}
	return groups, err
}

// askedNow is asked with the engines that are off now.
func (h *Head) askedNow() choices.Asked {
	a := h.asked
	data, _, _ := h.box.Value(choices.Engines)
	a.Off = choices.ReadOff(data)
	return a
}

// arrangement is the id of the setting that puts a ready arrangement in the place
// of the status line. It has no value of its own.
const arrangement = "status-arrangement"

func (h *Head) arrangements(line choices.Setting) Setting {
	s := Setting{ID: arrangement, Title: "Arrangement of the status line", Kind: KindChoice, Words: "Your own",
		Why:     "Take a ready one if you do not want to arrange the items yourself.",
		Default: line.Default, From: From(line.From), PerProject: line.PerProject}
	part := Part{About: map[string]string{}}
	for _, r := range h.line.Arrangements(line.Value) {
		part.Options = append(part.Options, Option{r.ID, r.Name, r.Chosen})
		part.About[r.ID] = r.Shows
		if r.Chosen {
			s.Words = r.Name
		}
	}
	s.Parts = []Part{part}
	return s
}

// record is the id of the record that a setting changes.
func record(id string) string {
	if id == arrangement {
		return choices.StatusLine
	}
	return id
}

func (h *Head) setting(s choices.Setting) Setting {
	out := Setting{ID: s.ID, Title: s.Title, Why: s.Why, Kind: Kind(s.Kind), Words: s.Words,
		Default: s.Default, From: From(s.From), PerProject: s.PerProject, Note: s.Note,
		OwnText: s.ID == choices.TestCommand}
	for _, p := range s.Parts {
		part := Part{Title: p.Title, About: p.About}
		for _, o := range p.Options {
			part.Options = append(part.Options, Option(o))
		}
		out.Parts = append(out.Parts, part)
	}
	if s.ID == choices.StatusLine {
		items, _ := h.line.Read(s.Value)
		for _, item := range items {
			out.Items = append(out.Items, Item(item))
		}
		out.Words = statusline.Words(items)
	}
	return out
}

// Set keeps the clicked option of a setting. When this project has its own value
// that one is changed, else the user's. What is chosen for one engine changes only
// that engine's.
func (h *Head) Set(ctx context.Context, id, optionID string) error {
	return h.As("").Set(ctx, id, optionID)
}

// ShowInStatusLine turns an item of the status line on or off.
func (h *Head) ShowInStatusLine(itemID string, on bool) error {
	return h.As("").ShowInStatusLine(itemID, on)
}

// MoveInStatusLine moves an item of the status line one place.
func (h *Head) MoveInStatusLine(itemID string, earlier bool) error {
	return h.As("").MoveInStatusLine(itemID, earlier)
}

// OnlyHere gives this project its own value of a setting, at first the present
// one; with own false the user's value counts here again.
func (h *Head) OnlyHere(id string, own bool) error { return h.As("").OnlyHere(id, own) }

// Reset puts one setting back to its default. When this project has its own
// value, only that one is changed.
func (h *Head) Reset(id string) error { return h.As("").Reset(id) }

// ResetAll puts every setting back to its default, the user's and this project's.
func (h *Head) ResetAll() error { return h.As("").ResetAll() }

// Values returns what counts now. With an error, what could not be read has its
// default, except FileChanges, which is then "ask". No mode of an engine is safe
// for all of them, so when the choice of modes is what could not be read,
// Permissions is empty and PermissionsUnknown is true: do not start a conversation
// on it without saying so. Memory, ClaudeServices and Updates that could not be read
// are off, and such limits of workers are the usual ones.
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
		if was, is := before.of[id], after.of[id]; was.from != is.from || !bytes.Equal(was.data, is.data) {
			h.news.Tell(id, Change{ID: id, Now: after.values()})
		}
	}
	return err
}
