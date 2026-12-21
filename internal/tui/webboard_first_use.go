package tui

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/board/setup"
)

var errFirstUseBusy = errors.New("Readiness is still being checked. Try again shortly.")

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
	s.mu.Lock()
	s.probe.Installed = installed
	setup.Publish(snapshot)
	s.mu.Unlock()
	w.requestRepaint()
	return nil
}
