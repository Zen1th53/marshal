package install

import (
	"context"
	"strings"

	"github.com/Zen1th53/marshal/internal/install/inventory"
	"github.com/Zen1th53/marshal/internal/install/setup"
	"github.com/Zen1th53/marshal/internal/install/standing"
)

// EngineState is how one engine stands on this computer.
type EngineState struct {
	ID        string // for LookAtEngine; not for the screen
	Name      string
	Found     bool
	Usable    bool
	SignedOut bool    // signing in is what it needs
	Sentence  string  // how it stands, in one plain sentence
	Account   string  // who is signed in and with which plan, or ""
	Adapter   string  // the version of what connects it with Marshal, or ""
	Button    *Button // opens a page of its maker; nil when no page helps
}

// InventoryLine is one thing on this computer that Marshal uses.
type InventoryLine struct {
	Name, Value string
	From        string // where the value was read, or ""; it reads well alone and after "from"
	Problem     string // one sentence when it is not as Marshal needs it, or ""
	Button      *Button
}

// EngineStates returns every engine, also when another one can be used already.
// It starts nothing and is good for every opening of a page.
func (h *Head) EngineStates(ctx context.Context) []EngineState {
	if h.engines == nil {
		return nil
	}
	var all []EngineState
	for _, e := range h.engines(ctx) {
		all = append(all, state(e, false))
	}
	return all
}

// LookAtEngine looks at one engine anew, for a click. It returns false when there
// is no engine with this ID.
func (h *Head) LookAtEngine(ctx context.Context, id string) (EngineState, bool) {
	if h.engines == nil {
		return EngineState{}, false
	}
	failed, why := false, ""
	if h.engine != nil {
		e, err := h.engine(ctx, id)
		if err == nil {
			return state(e, false), true
		}
		failed, why = true, strings.TrimSpace(err.Error())
	}
	for _, e := range h.engines(ctx) {
		if e.ID == id {
			if e.Why == "" {
				e.Why = why
			}
			return state(e, failed), true
		}
	}
	return EngineState{}, false
}

func state(e Engine, failed bool) EngineState {
	said := standing.Engine{Found: e.Found, Usable: e.Usable, SignedIn: e.SignedIn, Account: e.Account, Plan: e.Plan, Why: e.Why, Failed: failed}
	s := EngineState{ID: e.ID, Name: e.Name, Found: e.Found, Usable: e.Usable, Account: e.Account, Adapter: e.Adapter}
	s.Sentence, s.SignedOut = standing.Say(said)
	if e.Account != "" && e.Plan != "" {
		s.Account += ", " + e.Plan
	}
	if !e.Found || s.SignedOut {
		if label, web := setup.Page(e.Name, e.Found); web != "" {
			s.Button = &Button{Label: label, Web: web}
		}
	}
	return s
}

// Inventory lists the system, the package manager and the programs that Marshal
// uses, with their versions. It can take a second, since Git and Node.js are
// asked for theirs. No engine is started.
func (h *Head) Inventory(ctx context.Context) []InventoryLine {
	return h.inventory(ctx, inventory.This(), setup.Git().Ready)
}

func (h *Head) inventory(ctx context.Context, c inventory.Computer, git bool) []InventoryLine {
	var engines []inventory.Engine
	if h.engines != nil {
		for _, e := range h.engines(ctx) {
			engines = append(engines, inventory.Engine{Name: e.Name, Found: e.Found, Adapter: e.Adapter})
		}
	}
	var out []InventoryLine
	for _, i := range c.List(ctx, git, engines) {
		line := InventoryLine{Name: i.Name, Value: i.Value, From: i.From, Problem: i.Problem}
		if i.Web != "" {
			line.Button = &Button{Label: i.Label, Web: i.Web}
		}
		out = append(out, line)
	}
	return out
}
