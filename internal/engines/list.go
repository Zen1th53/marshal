package engines

import (
	"context"
	"os"

	"github.com/Zen1th53/marshal/internal/engines/models"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// Engines lists the engines. It reads the disk only and starts nothing.
func (h *Head) Engines() []Engine {
	var all []Engine
	for _, s := range h.keeper().List() {
		h.mu.Lock()
		signIn := h.signIn[s.Engine]
		h.mu.Unlock()
		if signIn == "" {
			signIn = SignInUnknown
		}
		all = append(all, Engine{Name: s.Engine, Title: s.Title, Found: s.Found, Adapter: s.Version, SignIn: signIn})
	}
	return all
}

// Models lists what an engine offers. The first time it opens the engine, without
// sending a message, and can install the adapter as Open does; then it answers at
// once for an hour.
func (h *Head) Models(ctx context.Context, engine string) (Models, *Failure) {
	h.mu.Lock()
	if h.book == nil {
		h.book = &models.Book{Open: h.source}
	}
	book := h.book
	h.mu.Unlock()
	list, err := book.Read(ctx, engine)
	if err != nil {
		return Models{}, failure(err)
	}
	out := Models{Usual: list.Current}
	for _, m := range list.Models {
		model := Model{ID: m.ID, Name: m.Name, About: m.About, UsualEffort: m.Effort}
		for _, e := range m.Efforts {
			model.Efforts = append(model.Efforts, Effort{ID: e.ID, Name: e.Name})
		}
		out.List = append(out.List, model)
	}
	return out, nil
}

// source opens a session to read the models from. It works in the folder of the
// adapters, so no project is touched.
func (h *Head) source(ctx context.Context, engine string) (models.Source, error) {
	if h.needs.AdapterFolder != "" {
		_ = os.MkdirAll(h.needs.AdapterFolder, 0o700)
	}
	one, err := h.open(ctx, Order{Engine: engine, Folder: h.needs.AdapterFolder})
	if err != nil {
		return nil, err
	}
	return source{one}, nil
}

type source struct{ *open }

func (s source) read(category string) (all []models.Item, current string) {
	for _, c := range s.talk.Offered(category) {
		all = append(all, models.Item{ID: c.ID, Name: c.Name, About: c.About})
	}
	return all, s.talk.Current(category)
}

func (s source) Models() ([]models.Item, string)  { return s.read(session.Model) }
func (s source) Efforts() ([]models.Item, string) { return s.read(session.Effort) }
func (s source) Close()                           { _ = s.end() }

func (s source) Choose(ctx context.Context, model string) error {
	return s.talk.Choose(ctx, session.Model, model)
}
