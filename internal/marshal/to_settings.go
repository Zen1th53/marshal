package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settings"
)

// settingKind is the kind of the records that hold settings, the user's and the
// project's.
const settingKind = "setting"

// needsOfSettings is what the settings branch needs, answered by the project and
// the engines branch.
func (r *root) needsOfSettings() settings.Needs {
	return settings.Needs{
		User: settings.Store{
			Get: func(name string) ([]byte, error) {
				p, _, err := r.project.GetUser(settingKind, name)
				return p.Bytes, err
			},
			Put: func(name string, data []byte) error {
				return r.project.PutUser(project.Record{Kind: settingKind, Key: name, Bytes: data})
			},
		},
		Project: settings.Store{
			Get: func(name string) ([]byte, error) {
				p, _, err := r.opened.Get(settingKind, name)
				return p.Bytes, err
			},
			Put: func(name string, data []byte) error {
				return r.opened.Put(project.Record{Kind: settingKind, Key: name, Bytes: data})
			},
		},
		Engines: func(context.Context) ([]settings.Named, error) {
			var found []settings.Named
			for _, e := range r.engines.Engines() {
				if e.Found {
					found = append(found, settings.Named{ID: e.Name, Name: e.Title})
				}
			}
			return found, nil
		},
		Models: func(ctx context.Context, engine string) ([]settings.Model, error) {
			all, failure := r.engines.Models(ctx, engine)
			return convert(all.List, func(m engines.Model) settings.Model {
				return settings.Model{ID: m.ID, Name: m.Name,
					Efforts: convert(m.Efforts, func(e engines.Effort) settings.Named { return settings.Named{ID: e.ID, Name: e.Name} })}
			}), failed(failure)
		},
	}
}

// start is what a new conversation starts with, as far as somebody chose it. The
// values are good also with an error.
func (r *root) start() settings.Start {
	now, _ := r.settings.Values()
	return now.Start
}

// startOrLeading is start, and the leading engine as it is when nobody chose one.
func (r *root) startOrLeading() settings.Start {
	if start := r.start(); start.Engine != "" {
		return start
	}
	return settings.Start{Engine: r.leading()}
}

// askFirst reports whether an engine has to ask before every change of a file.
// When the setting cannot be read, the settings branch says that it has to.
func (r *root) askFirst() bool {
	now, _ := r.settings.Values()
	return now.FileChanges == "ask"
}

// looks tells how a window is to look: as it is now, then after every change,
// until ctx ends.
func looks[A any](ctx context.Context, h *settings.Head, one func(settings.Values) A) <-chan A {
	out := make(chan A)
	changes := h.Watch(ctx) // before the first look, so that no change is missed
	go func() {
		defer close(out)
		now, _ := h.Values()
		for {
			select {
			case out <- one(now):
			case <-ctx.Done():
				return
			}
			change, more := <-changes
			if !more {
				return
			}
			now = change.Now
		}
	}()
	return out
}

// reset brings one setting back to its default, or all of them for "".
func (r *root) reset(id string) error {
	if id == "" {
		return r.settings.ResetAll()
	}
	return r.settings.Reset(id)
}
