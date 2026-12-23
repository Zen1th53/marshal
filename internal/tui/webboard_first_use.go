package tui

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/board/setup"
)

var errFirstUseBusy = errors.New("Readiness is still being checked. Try again shortly.")

// refreshHostSetup repeats the host's program check when the regular look at
// PATH disagrees with it, so an engine added or removed between two explicit
// checks shows. Without an earlier check there is nothing to correct.
func refreshHostSetup(installed map[string]bool) {
	host := setup.Current()
	for name, found := range installed {
		if got, known := host.Installed(name); known && got != found {
			setup.Publish(setup.Check())
			return
		}
	}
}

// recheckFirstUse runs off the input loop for an explicit Check again.
// Replace only the installation facts. A full Marshal probe may run CLIs,
// read credentials or refresh quotas and is deliberately not requested.
func (w *Workspace) recheckFirstUse(ctx context.Context) error {
	s := &w.v2m
	s.mu.Lock()
	if s.running || s.at.IsZero() {
		s.mu.Unlock()
		return errFirstUseBusy
	}
	s.running = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	snapshot := setup.Check()
	installed := make(map[string]bool, len(v2ProviderOrder))
	for _, name := range v2ProviderOrder {
		found, known := snapshot.Installed(name)
		if !known {
			return errors.New("The program check was inconclusive. Check PATH and try again.")
		}
		installed[name] = found
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	settled := w.launchSettled()
	s.mu.Lock()
	s.probe.Installed = installed
	s.rechecked = time.Now()
	setup.Publish(snapshot)
	choose := settled && s.beginPlannerChoice()
	s.mu.Unlock()
	if choose {
		w.startPlannerChoice()
	}
	w.requestRepaint()
	return nil
}

// programsRechecked is when Check again last looked at PATH here.
func (w *Workspace) programsRechecked() time.Time {
	w.v2m.mu.Lock()
	defer w.v2m.mu.Unlock()
	return w.v2m.rechecked
}

// followHostRecheck looks at PATH once more after a Check again in the host,
// which the Web asks for: this window keeps a result of its own.
func (w *Workspace) followHostRecheck(at time.Time) {
	s := &w.v2m
	s.mu.Lock()
	due := !at.IsZero() && at.After(s.hostRechecked) && !s.running && !s.at.IsZero()
	if due {
		s.hostRechecked = at
		due = at.After(s.at) && at.After(s.rechecked)
	}
	s.mu.Unlock()
	if due {
		w.startBackground(w.workers.context(), func(ctx context.Context) { _ = w.recheckFirstUse(ctx) })
	}
}
