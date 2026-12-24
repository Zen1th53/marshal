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
