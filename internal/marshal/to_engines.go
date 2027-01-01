package marshal

import (
	"context"
	"errors"
	"slices"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// How the engines stand, their sign-in and their limits for both windows, answered by
// the engines and the install branch.

func (r *root) teamOfWeb() web.TeamNeeds {
	return web.TeamNeeds{
		Changed: r.moved.watch,
		Engines: func(ctx context.Context) ([]web.TeamEngine, error) {
			_, _ = r.offers(ctx) // by its models an engine tells whether somebody is signed in
			return convert(r.engines.Engines(), r.toWebTeamEngine), nil
		},
		Check: func(ctx context.Context, id string) (web.TeamEngine, error) {
			e, err := r.checkEngine(ctx, fromWebEngineID(id))
			return r.toWebTeamEngine(e), err
		},
		SignInTo: func(ctx context.Context, id, account string) error {
			engine := fromWebEngineID(id)
			if account == "" {
				account = r.accounts()[engine]
			}
			_, failure := r.engines.SignIn(ctx, engine, account)
			r.asked.anew()
			return failed(failure)
		},
		SignIn: func(ctx context.Context, id, _ string) error {
			_, failure := r.signIn(ctx, fromWebEngineID(id))
			return failed(failure)
		},
		Skills: func() []web.EngineSkill {
			return convert(r.engines.Skills(r.opened.Folder), func(s engines.Skill) web.EngineSkill {
				return web.EngineSkill{Name: s.Name, About: s.About, Engine: toWebEngineID(s.Engine), Whose: s.Whose, Plugin: s.Plugin}
			})
		},
	}
}

func (r *root) signIn(ctx context.Context, engine string) (engines.Account, *engines.Failure) {
	defer r.asked.anew()
	return r.engines.SignIn(ctx, engine, r.accounts()[engine])
}

// checkEngine looks at one engine anew, with the account that it works with.
func (r *root) checkEngine(ctx context.Context, engine string) (engines.Engine, error) {
	_, failure := r.engines.Check(ctx, engine, r.accounts()[engine])
	r.asked.anew()
	all := r.engines.Engines() // only now: Check can bring the adapter
	at := slices.IndexFunc(all, func(e engines.Engine) bool { return e.Name == engine })
	if at < 0 {
		return engines.Engine{Name: engine}, errors.New("Marshal does not know this engine.")
	}
	return all[at], failed(failure)
}

func (r *root) toWebTeamEngine(e engines.Engine) web.TeamEngine {
	a := r.accountOf(e.Name)
	out := web.TeamEngine{ID: toWebEngineID(e.Name), Installed: web.No, SignedIn: web.NotKnown,
		Version: e.Version, Adapter: e.Adapter, Account: a.Email, Checked: a.Checked}
	out.Install = e.Install
	if e.Found {
		out.Installed = web.Yes
	}
	switch a.SignIn {
	case engines.SignedIn:
		out.SignedIn = web.Yes
	case engines.SignedOut:
		out.SignedIn = web.No
	}
	switch {
	case r.off(e.Name):
		out.Why = "It is switched off in Settings."
	case !e.Found || e.SignIn == engines.SignedOut:
		out.Why = e.Line
	case a.SignIn == engines.SignedOut:
		out.Why = "Nobody is signed in to the chosen account."
	}
	switch b := e.Button; {
	case e.Found && a.SignIn == engines.SignedOut && e.SignsIn:
		out.Ways = []web.SignInWay{{ID: "usual", Name: "Sign in"}}
	case b != nil:
		out.Button = web.TeamButton{Title: b.Label, Address: b.Page}
	}
	return out
}

// off says that the settings switch an engine off.
func (r *root) off(engine string) bool {
	now, _ := r.settings.Values()
	return slices.Contains(now.EnginesOff, engine)
}

// allLimits asks the open sessions, then tells what is known of every account of the
// engines on this computer.
func (r *root) allLimits(ctx context.Context) []engines.Account {
	r.engines.Limits(ctx)
	all := r.engines.Engines()
	return slices.DeleteFunc(slices.Clone(r.engines.Accounts()), func(a engines.Account) bool {
		return !slices.ContainsFunc(all, func(e engines.Engine) bool { return e.Name == a.Engine && e.Found })
	})
}

// limitsNow are the limits that count for the next message of each engine. Where an engine
// counts by groups of models, they are those of the model that its last conversation has. The
// page has also those that are for other models only.
func (r *root) limitsNow(ctx context.Context) []engines.Limit {
	return slices.DeleteFunc(slices.Clone(r.engines.Limits(ctx)), func(l engines.Limit) bool { return !countsNow(l, r.modelNow(l.Engine)) })
}

// countsNow says whether a limit counts for that model.
func countsNow(l engines.Limit, model string) bool {
	if l.Engine != antigravity {
		return l.Pool == ""
	}
	mine, _ := engines.Account{Engine: l.Engine, Limits: []engines.Limit{l}}.LimitsFor(model)
	return len(mine) > 0
}

// modelNow is the model that an engine works with: that of its last conversation, or else what
// a new one starts with.
func (r *root) modelNow(engine string) string {
	r.talks.mu.Lock()
	s, open := r.talks.ofEngine[engine]
	r.talks.mu.Unlock()
	if open {
		if model, _ := r.engines.Chosen(s); model != "" {
			return model
		}
	}
	if start := r.start(); start.Engine == engine && start.Model != "" {
		return start.Model
	}
	return r.engines.Known(engine, r.accounts()[engine]).Usual
}

// toWebAccount tells an account with the limits that count for that model beside the box.
func (r *root) toWebAccount(a engines.Account, model string) web.Account {
	out := web.Account{Engine: toWebEngineID(a.Engine), Name: a.Name, Plan: a.Plan, Why: a.NoLimits,
		InUse: r.accountOf(a.Engine).ID == a.ID}
	out.Spans = convert(a.Limits, func(l engines.Limit) web.LimitSpan {
		if countsNow(l, model) && l.Pool != "" { // it stands beside the box too, by its own name, which says the group
			return web.LimitSpan{Name: l.Name, Used: l.Used, Resets: l.Resets}
		}
		return web.LimitSpan{Name: l.Name, Used: l.Used, Length: l.Window, Resets: l.Resets, Model: l.Pool}
	})
	if a.Email != "" {
		out.Name = a.Email
	}
	if len(a.Limits) > 0 {
		out.Source, out.Read = a.Limits[0].Source, a.Limits[0].Asked
	}
	return out
}

func (r *root) limitsOfTerminal(ctx context.Context) ([]terminal.Limit, error) {
	all := r.allLimits(ctx)
	several := func(engine string) bool {
		return slices.IndexFunc(all, func(a engines.Account) bool { return a.Engine == engine && !a.Usual }) >= 0
	}
	var out []terminal.Limit
	for _, a := range all {
		name := a.Title
		if several(a.Engine) {
			name += " " + a.Name
		}
		for _, l := range a.Limits {
			out = append(out, terminal.Limit{Engine: name, Name: l.Name, Used: l.Used, Resets: l.Resets, Asked: l.Asked})
		}
	}
	return out, nil
}

func (r *root) signInOfTerminal(ctx context.Context, engine, account string) <-chan terminal.StepLine {
	out := make(chan terminal.StepLine)
	go func() {
		defer close(out)
		defer r.moved.tell()
		out <- terminal.StepLine{Line: "The sign-in opens in your browser."}
		_, failure := r.engines.SignIn(ctx, engine, account)
		r.asked.anew()
		if failure != nil {
			last := terminal.StepLine{Line: failure.Text, Failed: true}
			if failure.Button != nil {
				last.Web = failure.Button.Page
			}
			out <- last
			return
		}
		out <- terminal.StepLine{Line: "You are signed in.", Done: true}
	}()
	return out
}

func (r *root) engineStates(ctx context.Context) ([]terminal.EngineState, error) {
	return convert(r.install.EngineStates(ctx), r.toTerminalState), nil
}

func (r *root) toTerminalState(s install.EngineState) terminal.EngineState {
	out := terminal.EngineState{ID: s.ID, Name: s.Name, Usable: s.Usable, Sentence: s.Sentence,
		Account: s.Account, Version: s.Adapter, SignedOut: s.SignedOut}
	if s.Button != nil {
		out.Button = &terminal.CheckButton{Label: s.Button.Label, Web: s.Button.Web}
	}
	if a := r.accountOf(s.ID); a.TellsNone { // any other reason does not say that it is about limits
		out.NoLimits = a.NoLimits
	}
	if r.off(s.ID) {
		out.Usable, out.Sentence = false, "It is switched off in Settings."
	}
	return out
}

func (r *root) toInstallEngine(e engines.Engine) install.Engine {
	a := r.accountOf(e.Name)
	return install.Engine{
		ID: e.Name, Name: e.Title, Found: e.Found, Adapter: e.Adapter,
		Usable: e.Found && a.SignIn != engines.SignedOut && !r.off(e.Name), SignedIn: a.SignIn == engines.SignedIn,
		Account: a.Email, Plan: a.Plan,
	}
}
