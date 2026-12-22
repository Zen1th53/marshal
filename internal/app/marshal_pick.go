package app

import (
	"context"
	"slices"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/project"
)

// MarshalPick is the provider that runs the Marshal, or why there is none.
// Exactly one of Provider and Blocker is set.
type MarshalPick struct {
	Provider string
	// Saved reports that the project already names Provider; otherwise it is
	// the automatic choice and nothing has been written.
	Saved bool
	// Blocker is the setup step that is missing. It never names a provider as
	// chosen, so a caller cannot start one that is not installed.
	Blocker string
}

// SetupNeeded reports that no installed CLI can be the Marshal.
func (p MarshalPick) SetupNeeded() bool { return p.Provider == "" }

// MarshalPickOrder is the order the automatic choice tries the providers that
// can be the Marshal: claude, codex, then the rest of PlannerProviders.
func MarshalPickOrder() []string {
	providers := PlannerProviders()
	order := make([]string, 0, len(providers))
	for _, p := range append([]string{"claude", "codex"}, providers...) {
		if slices.Contains(providers, p) && !slices.Contains(order, p) {
			order = append(order, p)
		}
	}
	return order
}

// PickMarshal is the one answer to "who is the Marshal of this project" for
// every surface: the provider the project has saved, even while its CLI is
// missing, otherwise the automatic choice. It writes nothing.
func PickMarshal(ctx context.Context, root string) MarshalPick {
	if p := project.SavedPlanner(root); slices.Contains(PlannerProviders(), p) {
		return MarshalPick{Provider: p, Saved: true}
	}
	return PickInstalledMarshal(ctx)
}

// PickInstalledMarshal is the automatic choice alone: the first installed CLI
// in MarshalPickOrder. It is deterministic for a given host: it never depends
// on usage history and never runs a provider (probing Claude opens a billed
// session).
func PickInstalledMarshal(ctx context.Context) MarshalPick {
	installed := func(name string) bool {
		if ctx.Err() != nil {
			return false
		}
		_, err := project.FindBinary(name)
		return err == nil
	}
	for _, p := range MarshalPickOrder() {
		if installed(p) {
			return MarshalPick{Provider: p}
		}
	}
	if installed("opencode") {
		return MarshalPick{Blocker: marshal.OpenCodeOnlyBlocker}
	}
	return MarshalPick{Blocker: marshal.NoProviderBlocker}
}
