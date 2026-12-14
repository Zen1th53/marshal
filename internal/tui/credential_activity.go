package tui

import (
	"context"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

const credentialActivityKind = "credential"

type credentialActivitySnapshot struct {
	runtime *app.Runtime
	events  []vm.Event
}

func automaticCredentialActivity(provider string, at time.Time) vm.Event {
	return vm.Event{
		At: at, Last: at, Count: 1, Kind: credentialActivityKind, Tone: vm.ToneMuted,
		Text: provider + " credential used automatically · stop it: say 'stop using the " + provider + " credential'",
	}
}

// followCredentialActivity reads committed grants even when no run is selected.
func (w *Workspace) followCredentialActivity(ctx context.Context) {
	var changes boardChanges
	ticker := time.NewTicker(boardFollowEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if rt := w.beatRuntime.Load(); rt != nil && changes.changed(ctx, rt.Store()) {
			w.refreshCredentialActivity(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *Workspace) refreshCredentialActivity(ctx context.Context) {
	rt := w.beatRuntime.Load()
	if rt == nil {
		return
	}
	grants, err := rt.Store().RecentCredentialActivity(ctx, rt.ProjectID())
	if err != nil {
		return
	}
	next := credentialActivitySnapshot{runtime: rt}
	for _, grant := range grants {
		next.events = append(next.events, automaticCredentialActivity(grant.Provider, grant.At))
	}
	if prev := w.credentialActivity.Load(); prev != nil && prev.runtime == rt && slices.Equal(prev.events, next.events) {
		return
	}
	w.credentialActivity.Store(&next)
	w.requestRepaint()
}
