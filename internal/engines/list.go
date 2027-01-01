package engines

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/models"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// Engines lists every engine that Marshal knows, also one that is not installed or not
// signed in, in the order in which Marshal prefers them; see Engine.Line. It reads
// the disk only, starts nothing and never waits for an engine.
func (h *Head) Engines() []Engine {
	list := h.installed()
	h.mu.Lock()
	defer h.mu.Unlock()
	var all []Engine
	for _, s := range list {
		usual := key{engine: s.Engine}
		one := Engine{Name: s.Engine, Title: s.Title, Found: s.Found, Version: s.Program, Adapter: s.Version,
			SignIn: SignInUnknown, SignsIn: session.SignsIn(s.Engine)}
		one.Doing = h.doing[s.Engine].line
		if f := h.known[usual]; f != nil {
			one.SignIn = f.signIn
		}
		one.stands(s.Page)
		if !s.Found {
			one.Install = func(ctx context.Context, say func(string)) error {
				ctx, leave, ok := h.enter(ctx)
				if !ok {
					return context.Canceled
				}
				defer leave()
				defer h.does(s.Engine)()
				return h.keeper().Install(ctx, s.Engine, func(line string) {
					h.says(s.Engine, line)
					if say != nil {
						say(line)
					}
				})
			}
		}
		var told bool
		if one.Modes, told = h.modes[usual]; !told {
			one.Modes = modes(session.Documented(s.Engine), false)
		}
		one.Modes.List = slices.Clone(one.Modes.List)
		one.Advice = advice(s.Engine, one.Modes)
		if h.book != nil {
			one.Models = offered(s.Engine, h.book.Last(usual.String()))
			if !one.Models.Read {
				one.Soon = offered(s.Engine, h.book.Soon(usual.String()))
				one.Soon.Read = false
			}
		}
		all = append(all, one)
	}
	if len(all) > 0 {
		all[leading(all)].Leads = true
	}
	return all
}

// stands says how it stands with an engine, and what one click does about it. page is
// where its program is downloaded.
func (e *Engine) stands(page string) {
	who := key{engine: e.Name}
	switch {
	case !e.Found:
		e.Line, e.Button = "Not installed on this computer.", button("Install "+e.Title, page, false, who)
	case e.SignIn == SignedOut:
		label, page := session.SignInPage(e.Name)
		e.Line, e.Button = "Installed, but not signed in.", button(label, page, true, who)
	case e.SignIn == SignedIn:
		e.Line = "Installed and signed in."
	default:
		e.Line = "Installed. Its first use shows whether it is signed in."
	}
}

// leading is the first engine that is installed and signed in. Until an engine
// was opened nobody knows about its sign-in; it then comes before one that is
// known to be signed out. One always leads, since opening it tells what is
// missing.
func leading(all []Engine) int {
	if last := len(all) - 1; all[last].Name == playedEngine {
		return last // in a trial no real engine is used by itself
	}
	for _, signIn := range []SignIn{SignedIn, SignInUnknown, SignedOut} {
		for i, e := range all {
			if e.Found && e.SignIn == signIn {
				return i
			}
		}
	}
	return 0
}

// ModelsOf lists what an engine offers. The first time it opens the engine, without
// sending a message, and can install the adapter as OpenTelling does; then it answers at
// once for an hour. Stop ends it. It is learned beside the sessions: one that is being
// opened at this moment comes first, and none waits for the list. See also Engine.Soon.
// account is the ID of an Account, or empty for the usual one.
func (h *Head) ModelsOf(ctx context.Context, engine, account string) (Models, *Failure) {
	ctx, leave, ok := h.enter(ctx)
	if !ok {
		return Models{}, closing()
	}
	defer leave()
	who, _, err := h.whose(engine, account)
	if err != nil {
		return Models{}, h.failure(err, key{engine: engine})
	}
	list, err := h.lists().Read(ctx, who.String())
	if err != nil {
		return Models{}, h.failure(err, who)
	}
	return offered(engine, list), nil
}

// Known is what is known of the models of one account at this moment: the list that was read
// last or, while Read is false, the names as in Engine.Soon, which tells only of the usual
// account. It starts nothing and never waits for an engine. account is as for ModelsOf.
func (h *Head) Known(engine, account string) Models {
	who, _, err := h.whose(engine, account)
	if err != nil {
		return Models{}
	}
	book := h.lists()
	if last := book.Last(who.String()); last.Read {
		return offered(engine, last)
	}
	soon := offered(engine, book.Soon(who.String()))
	soon.Read = false
	return soon
}

func offered(engine string, list models.List) Models {
	out := Models{Usual: list.Current, Read: list.Read}
	for _, m := range list.Models {
		model := Model{ID: m.ID, Name: m.Name, About: m.About, UsualEffort: m.Effort, Runs: session.Runs(engine, m.ID, m.Name, m.About)}
		for _, e := range m.Efforts {
			model.Efforts = append(model.Efforts, Effort{ID: e.ID, Name: e.Name})
		}
		out.List = append(out.List, model)
	}
	return out
}

// source opens a session to read the models from. It works in the folder of the
// adapters, so no project is touched.
func (h *Head) source(ctx context.Context, page string) (models.Source, error) {
	engine, account, _ := strings.Cut(page, "/")
	done := h.does(engine)
	h.says(engine, "Asking "+session.Title(engine)+" for its models…")
	if err := h.letPass(ctx, engine); err != nil {
		done()
		return nil, err
	}
	one, err := h.apart(ctx, key{engine, account}, false)
	if err != nil {
		done()
		return nil, err
	}
	// The session is there, so the account and its limits are asked for as well.
	s := source{one, make(chan struct{}), done}
	go func() {
		defer close(s.learned)
		h.learn(ctx, one)
	}()
	return s, nil
}

// apart opens an engine beside every conversation, in the folder of the adapters.
// With bare only its adapter is started, without a session.
func (h *Head) apart(ctx context.Context, who key, bare bool) (*open, error) {
	if h.needs.AdapterFolder != "" {
		_ = os.MkdirAll(h.needs.AdapterFolder, 0o700)
	}
	return h.open(ctx, Order{Engine: who.engine, Account: who.account, Folder: h.needs.AdapterFolder}, bare, nil)
}

type source struct {
	*open
	learned chan struct{}
	done    func() // the reading is over
}

func (s source) read(category string) (all []models.Item, current string) {
	for _, c := range s.talk.Offered(category) {
		all = append(all, models.Item{ID: c.ID, Name: c.Name, About: c.About})
	}
	return all, s.talk.Current(category)
}

func (s source) Models() ([]models.Item, string)  { return s.read(session.Model) }
func (s source) Efforts() ([]models.Item, string) { return s.read(session.Effort) }

func (s source) Carries() bool { return session.Carries(s.who.engine) }

func (s source) Close() {
	defer s.done()
	select {
	case <-s.learned:
	case <-time.After(learnMore):
	}
	_ = s.end()
}

func (s source) Choose(ctx context.Context, model string) error {
	return s.talk.Choose(ctx, session.Model, model)
}
