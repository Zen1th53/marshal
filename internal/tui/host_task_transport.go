package tui

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

func (w *Workspace) wrapHostTaskDrivers(service *app.MarshalService) {
	transport := w.executionHost.NativeTransport()
	root := w.workDir
	options := app.NativeTaskOptions{
		Root: root, Session: w.tmuxSession, Service: service,
		Relay: func(ctx context.Context, socket, root, id string, governed bool) ([]string, error) {
			if governed {
				ctx = withTaskRelayView(ctx, root, id)
			}
			return hostRelayCommand(ctx, socket)
		},
		Preflight: func(ctx context.Context, provider, binary string) error {
			if isAuthPreflightChecked(ctx, provider) {
				return nil
			}
			authPreflightMu.RLock()
			fn := customAuthPreflight
			authPreflightMu.RUnlock()
			if fn == nil {
				fn = defaultAuthPreflight
			}
			return fn(ctx, provider, binary, nil)
		},
		Configure: func(d driver.Driver, identity func() app.NativeAgentRecord) driver.Driver {
			return configureHostedWorkerDriver(d, root, identity)
		},
		Retain: func(root, id, evidence string, record app.NativeAgentRecord) error {
			_, err := writeRuntimeEvidence(root, id, evidence, runtimeEvidenceMeta{RunID: record.RunID, LaunchID: record.Pane, Event: "agent-retain:" + record.Outcome, Source: "tmux-identity", Actor: record.Provider})
			return err
		},
		AuthFailure: detectProviderAuthFailure,
	}
	for name, d := range service.Drivers {
		if _, ok := d.(*app.NativeTaskDriver); !ok {
			service.Drivers[name] = transport.TaskDriver(d, options)
		}
	}
	for name, d := range service.GovernedDrivers {
		if _, ok := d.(*app.NativeTaskDriver); !ok {
			service.GovernedDrivers[name] = transport.TaskDriver(d, options)
		}
	}
	w.observeHostTasks()
}

// A terminal keeps presentation copies; the app owns handles and supervisors.
func (w *Workspace) syncHostTasks() {
	if w.executionHost == nil {
		return
	}
	views := w.executionHost.NativeTransport().Tasks()
	w.tmuxMu.Lock()
	var bindPanes []string
	changed := false
	previous := w.hostTaskIDs
	w.hostTaskIDs = make(map[string]bool, len(views))
	for _, view := range views {
		r := view.Record
		if r.Pane == "" {
			continue
		}
		a := w.tmuxActiveWins[r.ID]
		if a == nil {
			a = &activeTmuxAgent{readOnly: true}
			w.tmuxActiveWins[r.ID] = a
		}
		if a.paneID != r.Pane && r.Pane != "" {
			bindPanes = append(bindPanes, r.Pane)
			a.isJoined = false
		}
		changed = changed || a.state != r.Outcome || a.paneID != r.Pane
		a.hostOwned = true
		a.id, a.role, a.launchOrigin = r.ID, r.Role, r.LaunchOrigin
		a.taskID, a.provider, a.runID, a.label, a.state = r.TaskID, r.Provider, r.RunID, r.Label, r.Outcome
		a.paneID, a.window, a.pid = r.Pane, r.Window, r.PanePID
		if !a.isJoined {
			a.windowID = view.WindowID
		}
		a.supervisor, a.executionRunID, a.canonicalTaskID = r.Supervisor, r.ExecutionRunID, r.CanonicalTaskID
		a.driver, a.handle = view.Driver, view.Handle
		w.hostTaskIDs[r.ID] = true
	}
	for id := range previous {
		if !w.hostTaskIDs[id] {
			delete(w.tmuxActiveWins, id)
			changed = true
		}
	}
	w.tmuxMu.Unlock()
	for _, pane := range bindPanes {
		w.bindWorkspaceKeysBestEffort(w.workers.context(), pane, w.workDir)
	}
	if changed {
		w.updateTmuxStatusLine(w.workers.context())
		w.requestRepaint()
	}
}
func (w *Workspace) observeHostTasks() {
	w.hostTaskObserver.Do(func() {
		w.syncHostTasks()
		w.startBackground(w.workers.context(), func(ctx context.Context) {
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					w.syncHostTasks()
				}
			}
		})
	})
}
