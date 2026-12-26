package choices

import (
	"context"
	"sync"
)

// Asked are the functions that say what can be chosen, and what is off.
type Asked struct {
	Engines    func(ctx context.Context) ([]Named, error)
	Models     func(ctx context.Context, engineID string) ([]Model, error)
	Modes      func(ctx context.Context, engineID string) ([]Mode, error)
	Accounts   func(ctx context.Context) ([]Account, error)
	Commands   func(ctx context.Context) ([]string, error)
	Remembered func(ctx context.Context) ([]string, error)

	Degrees func() bool // whether this computer tells how warm it is in degrees; may be nil

	Known func() []Named // every engine, also those that are not installed; may be nil

	Off   map[string]bool // the engines that are switched off
	Shown map[string]bool // the settings that are on the page only when obeyed, and are obeyed
}

// Offered is what can be chosen now, for every setting of the page.
type Offered struct {
	start, workers Offer
	menus          Menus
	engines        []Named // also those that are off
	enginesNote    string
	accounts       []Account
	accountsNote   string
	commands       []string
	commandsNote   string
	remembered     []string
	degrees        bool

	Off, Shown map[string]bool
}

// on returns the same without the engines that are off.
func (a Asked) on() Asked {
	all := a.Engines
	if all == nil || len(a.Off) == 0 {
		return a
	}
	a.Engines = func(ctx context.Context) ([]Named, error) {
		engines, err := all(ctx)
		var left []Named
		for _, e := range engines {
			if !a.Off[e.ID] {
				left = append(left, e)
			}
		}
		return left, err
	}
	return a
}

// All finds out what can be chosen, when these engines are chosen for a new
// conversation and for workers. It asks all at once and takes as long as the
// slowest answer.
func (a Asked) All(ctx context.Context, startEngine, workerEngine string) Offered {
	o := Offered{Off: a.Off, Shown: a.Shown, degrees: a.Degrees != nil && a.Degrees()}
	on := a.on()
	var wait sync.WaitGroup
	wait.Go(func() {
		o.start = on.Ask(ctx, startEngine)
		if workerEngine == startEngine {
			o.workers = o.start // the models need not be asked for twice
		}
	})
	if a.Shown[Workers] && workerEngine != startEngine {
		wait.Go(func() { o.workers = on.Ask(ctx, workerEngine) })
	}
	wait.Go(func() { o.menus = on.Menus(ctx) })
	if a.Shown[Engines] || a.Shown[Accounts] || a.Shown[WorkersOfEngine] {
		wait.Go(func() { o.engines, o.enginesNote = a.listed(ctx) })
	}
	if a.Shown[Accounts] {
		wait.Go(func() { o.accounts, o.accountsNote = a.accounts(ctx) })
	}
	if a.Shown[TestCommand] && a.Commands != nil {
		wait.Go(func() {
			var err error
			if o.commands, err = a.Commands(ctx); err != nil {
				o.commandsNote = "The test commands of this project could not be listed just now."
			}
		})
	}
	if a.Shown[Memory] && a.Remembered != nil {
		wait.Go(func() { o.remembered, _ = a.Remembered(ctx) }) // only an explanation
	}
	wait.Wait()
	return o
}

func (a Asked) listed(ctx context.Context) ([]Named, string) {
	const unlisted = "The engines could not be listed just now."
	if a.Engines == nil {
		return nil, unlisted
	}
	engines, err := a.Engines(ctx)
	if err != nil {
		return nil, unlisted
	}
	return engines, ""
}
