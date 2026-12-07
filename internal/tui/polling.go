package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// observePolling attaches presentation to the app-owned pollers. The polling
// service itself is started and stopped by the application composition root.
func (w *Workspace) observePolling(ctx context.Context) {
	service := w.polling
	if service == nil {
		return
	}
	cursor := service.Cursor()
	sub, err := service.Subscribe(ctx, cursor)
	if err != nil {
		return
	}
	defer sub.Close()
	w.applyPollingObservation(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-sub.Events():
			if !ok {
				return
			}
			if event.Kind == control.ObservationPublished && event.Observation != nil {
				w.applyObservation(ctx, *event.Observation)
				continue
			}
			if event.Kind == control.ResyncRequired {
				w.applyPollingObservation(ctx)
			}
		}
	}
}

func (w *Workspace) applyPollingObservation(ctx context.Context) {
	if w.polling == nil {
		return
	}
	observation, ok := w.polling.Latest()
	if ok {
		w.applyObservation(ctx, observation)
	}
}

func (w *Workspace) applyObservation(ctx context.Context, observation control.Observation) {
	if observation.Quotas != nil {
		w.storeUsage(observation.Quotas)
		if w.dock.docked.Load() {
			w.kickDock()
		}
	}
	if observation.Host != nil {
		if watcher := w.hostWatch.Load(); watcher != nil {
			watcher.noteThermalRepair(observation.Host.ThermalNotice)
			if !observation.Host.Sample.At.IsZero() {
				watcher.observe(ctx, observation.Host.Sample, observation.Host.State, observation.Host.Actions)
			}
		}
	}
}
