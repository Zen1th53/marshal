package engines

import (
	"context"
	"os"
	"slices"

	"github.com/Zen1th53/marshal/internal/engines/models"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// Engines lists the engines in the order in which Marshal prefers them. It reads
// the disk only, starts nothing and never waits for an engine.
func (h *Head) Engines() []Engine {
	list := h.keeper().List()
	h.mu.Lock()
	defer h.mu.Unlock()
	var all []Engine
	for _, s := range list {
		signIn := h.signIn[s.Engine]
		if signIn == "" {
			signIn = SignInUnknown
		}
		one := Engine{Name: s.Engine, Title: s.Title, Found: s.Found, Adapter: s.Version, SignIn: signIn}
		var told bool
		if one.Modes, told = h.modes[s.Engine]; !told {
			one.Modes = modes(session.Documented(s.Engine), false)
		}
		one.Modes.List = slices.Clone(one.Modes.List)
		if h.book != nil {
			one.Models = offered(h.book.Last(s.Engine))
		}
		all = append(all, one)
	}
	if len(all) > 0 {
		all[leading(all)].Leads = true
	}
	return all
}

// leading is the first engine that is installed and signed in. Until an engine
// was opened nobody knows about its sign-in; it then comes before one that is
// known to be signed out. One always leads, since opening it tells what is
// missing.
func leading(all []Engine) int {
	for _, signIn := range []SignIn{SignedIn, SignInUnknown, SignedOut} {
		for i, e := range all {
			if e.Found && e.SignIn == signIn {
				return i
			}
		}
	}
	return 0
}

// Models lists what an engine offers. The first time it opens the engine, without
// sending a message, and can install the adapter as Open does; then it answers at
// once for an hour. Stop ends it.
func (h *Head) Models(ctx context.Context, engine string) (Models, *Failure) {
	ctx, leave, ok := h.enter(ctx)
	if !ok {
		return Models{}, closing()
	}
	defer leave()
	h.mu.Lock()
	if h.book == nil {
		h.book = &models.Book{Open: h.source}
	}
	book := h.book
	h.mu.Unlock()
	list, err := book.Read(ctx, engine)
	if err != nil {
		return Models{}, h.failure(err)
	}
	return offered(list), nil
}

func offered(list models.List) Models {
	out := Models{Usual: list.Current}
	for _, m := range list.Models {
		model := Model{ID: m.ID, Name: m.Name, About: m.About, UsualEffort: m.Effort}
		for _, e := range m.Efforts {
			model.Efforts = append(model.Efforts, Effort{ID: e.ID, Name: e.Name})
		}
		out.List = append(out.List, model)
	}
	return out
}

// source opens a session to read the models from. It works in the folder of the
// adapters, so no project is touched.
func (h *Head) source(ctx context.Context, engine string) (models.Source, error) {
	if h.needs.AdapterFolder != "" {
		_ = os.MkdirAll(h.needs.AdapterFolder, 0o700)
	}
	one, err := h.open(ctx, Order{Engine: engine, Folder: h.needs.AdapterFolder}, nil)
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
