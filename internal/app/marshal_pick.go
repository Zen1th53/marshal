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
	// Blocker is the setup step that is missing, or the choice that is the
	// owner's. It never names a provider as
	// chosen, so a caller cannot start one that is not installed.
	Blocker string
}

// SetupNeeded reports that there is no Marshal until the owner has done what
// Blocker says.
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
	return PickReadyMarshal(ctx, root, nil)
}

// PickReadyMarshal is PickMarshal with the caller's readiness check for the
// automatic choice; see pickInstalled.
func PickReadyMarshal(ctx context.Context, root string, canPlan func(provider string) bool) MarshalPick {
	if p := project.SavedPlanner(root); slices.Contains(PlannerProviders(), p) {
		return MarshalPick{Provider: p, Saved: true}
	}
	return pickInstalled(ctx, canPlan)
}

// PickInstalledMarshal is the automatic choice alone: the first installed CLI
// in MarshalPickOrder. It is deterministic for a given host: it never depends
// on usage history and never runs a provider (probing Claude opens a billed
// session).
func PickInstalledMarshal(ctx context.Context) MarshalPick {
	return pickInstalled(ctx, nil)
}

// pickInstalled takes the only installed CLI, so that its start can say what it
// is missing, or the only one of several that canPlan accepts. When canPlan
// accepts none or several of them, the owner chooses. Without canPlan the first
// installed one is the answer. canPlan is not asked when there is nothing to
// choose between.
func pickInstalled(ctx context.Context, canPlan func(provider string) bool) MarshalPick {
	installed := func(name string) bool {
		if ctx.Err() != nil {
			return false
		}
		_, err := project.FindBinary(name)
		return err == nil
	}
	var found []string
	for _, p := range MarshalPickOrder() {
		if installed(p) {
			found = append(found, p)
		}
	}
	if len(found) > 0 {
		if canPlan != nil && len(found) > 1 {
			ready := slices.DeleteFunc(slices.Clone(found), func(p string) bool { return !canPlan(p) })
			if len(ready) == 1 {
				return MarshalPick{Provider: ready[0]}
			}
			if len(ready) == 0 {
				ready = found
			}
			return MarshalPick{Blocker: marshal.ChoosePlannerBlocker(ready)}
		}
		return MarshalPick{Provider: found[0]}
	}
	if installed("opencode") {
		return MarshalPick{Blocker: marshal.OpenCodeOnlyBlocker}
	}
	return MarshalPick{Blocker: marshal.NoProviderBlocker}
}
