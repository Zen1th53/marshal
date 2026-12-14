package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// observePolling attaches presentation to the app-owned pollers. The polling
// service itself is started and stopped by the application composition root.
func (w *Workspace) observePolling(ctx context.Context) {
	service := w.polling
	if service == nil {
		return
	}
	for ctx.Err() == nil {
		sub, err := service.Subscribe(ctx, service.Cursor())
		if err != nil {
			return
		}
		w.consumePolling(ctx, service, sub)
		sub.Close()
	}
}

func (w *Workspace) consumePolling(ctx context.Context, service *app.PollingService, sub control.Subscription) {
	if observation, ok := service.Latest(); ok {
		w.applyObservation(ctx, observation, true)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-sub.Events():
			if !ok || event.Kind == control.ResyncRequired {
				return
			}
			if event.Kind == control.ObservationPublished && event.Observation != nil {
				w.applyObservation(ctx, *event.Observation, false)
			}
		}
	}
}

func (w *Workspace) applyObservation(ctx context.Context, observation control.Observation, reconcile bool) {
	if observation.Quotas != nil {
		if w.storeUsage(observation.Quotas) && w.dock.docked.Load() {
			w.kickDock()
		}
	}
	if observation.Host != nil {
		if watcher := w.hostWatch.Load(); watcher != nil {
			watcher.noteThermalRepair(observation.Host.ThermalNotice)
			if !observation.Host.Sample.At.IsZero() {
				watcher.observe(ctx, observation.Host.Sample, observation.Host.State, observation.Host.Actions, reconcile)
			}
		}
	}
}
