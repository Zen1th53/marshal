package tui

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// AttachExecutionHost selects host composition before workspace work starts.
// The composition root owns Shutdown; Close only detaches this client.
func (w *Workspace) AttachExecutionHost(host *app.ExecutionHost) {
	if host == nil || w.executionHost != nil {
		panic("execution host must be selected once at startup")
	}
	if m := w.marshalLive.Load(); m != nil && m.running.Load() {
		panic("cannot change execution ownership during a run")
	}
	root := w.workDir
	if w.runtime != nil {
		root = w.runtime.ProjectRoot()
	}
	host.SetNoticeSink(func(id, text string) error {
		view, err := openMarshalInbox(root)
		if err != nil {
			return err
		}
		return view.writeNotice(id, text)
	})
	if err := host.StartRecovery(w.sessionID); err != nil {
		panic(err)
	}
	// Conversations that ran when the last host died go on once. The Marshal's
	// own is refused here: the Board opens it with its permissions and tools.
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		sessions := host.Sessions()
		var began []app.HostConversation
		err := sessions.Recover(ctx, func(c app.HostConversation) (app.HostSessionStart, error) {
			how, err := sessions.StartAfterCrash(ctx, c)
			if err != nil && (c.Role == "" || c.Role == app.HostRoleMarshal) {
				return how, errMarshalOpensItself
			}
			if err == nil {
				began = append(began, c)
			}
			return how, err
		})
		if ctx.Err() == nil {
			for _, line := range recoveredConversationLines(began, err) {
				w.RecordActivity(line)
			}
		}
	})
	if source := w.controlSource(); source != nil {
		if authority, ok := source.Authority.(*runtimeControlAuthority); ok && authority.localControl != nil {
			if err := host.BindProposalControl(authority.localControl); err != nil {
				panic(err)
			}
		}
	}
	rules := w.hostPermissionRules()
	rules.SessionDecision = w.hostedPermissionDecision
	if err := host.BindPermissionRules(rules); err != nil {
		panic(err)
	}
	if err := host.BindChatOpener(w.openChatForClient); err != nil {
		panic(err)
	}
	w.executionHost = host
	w.runtime.SetPermissionSink(func(req permission.Request) { _ = host.QueuePermission(req) })
	w.executionClient = host
	w.watchExecutionClient(host)
}

// errMarshalOpensItself refuses the Marshal's own conversation: the Board opens
// it a moment later, so it is no news.
var errMarshalOpensItself = errors.New("the Board opens this conversation")

// recoveredConversationLines says which of the owner's conversations went on
// after a crash, and which did not and why. began are those whose provider was
// to be started; err is what app.HostSessions.Recover returned.
func recoveredConversationLines(began []app.HostConversation, err error) []string {
	var failed []string
	if err != nil {
		all := []error{err}
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			all = joined.Unwrap()
		}
		for _, one := range all {
			if !errors.Is(one, errMarshalOpensItself) {
				failed = append(failed, strings.ReplaceAll(one.Error(), "\n", "; "))
			}
		}
	}
	var on []string
	for _, c := range began {
		if slices.ContainsFunc(failed, func(text string) bool { return strings.HasPrefix(text, "conversation "+c.ID+":") }) {
			continue
		}
		name := providerDisplayName(c.Provider)
		if c.Title != "" {
			name = strconv.Quote(c.Title) + " (" + name + ")"
		}
		on = append(on, name)
	}
	var lines []string
	if len(on) > 0 {
		lines = append(lines, "After the last stop of Marshal these conversations went on: "+strings.Join(on, ", ")+".")
	}
	if len(failed) > 0 {
		lines = append(lines, "After the last stop of Marshal not every conversation goes on by itself: "+strings.Join(failed, "; "))
	}
	return lines
}

// AttachExecutionClient selects a detached host without acquiring its lifecycle.
func (w *Workspace) AttachExecutionClient(client control.Client) {
	if client == nil || w.executionClient != nil {
		panic("execution client must be selected once at startup")
	}
	w.executionClient = client
	w.hostCodexAccount, _ = client.(codexAccountClient)
	w.watchExecutionClient(client)
	w.followHostView(client)
	w.followHostedChat(client)
	w.joinHost(client)
}

func (w *Workspace) watchExecutionClient(client control.Client) {
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		detached := w.executionHost == nil
		if detached {
			defer func() {
				if watcher := w.hostWatch.Load(); watcher != nil {
					watcher.guard.stop()
					watcher.wg.Wait()
				}
			}()
		}
		cursor := control.Cursor{}
		completed := ""
		var announcedGoal model.GoalContract
		for ctx.Err() == nil {
			sub, err := client.Subscribe(ctx, cursor)
			w.attached.reached(err == nil)
			if err != nil {
				w.hostBoardDisconnected()
				select {
				case <-ctx.Done():
					return
				case <-time.After(250 * time.Millisecond):
					continue
				}
			}
			reconcileHost := true
			for event := range sub.Events() {
				cursor = event.Cursor
				if event.Kind == control.ObservationPublished {
					if detached && event.Observation != nil && event.Observation.Host != nil && w.hostWatch.Load() != nil {
						w.applyObservation(ctx, *event.Observation, reconcileHost)
						if !event.Observation.Host.Sample.At.IsZero() {
							reconcileHost = false
						}
					}
					continue
				}
				if event.TargetID == "goal" || event.Kind == control.ResyncRequired {
					if snapshot, err := client.Snapshot(ctx, control.ActiveGoal{SessionID: w.sessionID}); err == nil {
						w.mu.Lock()
						w.state.Goal = snapshot.ActiveGoal
						w.mu.Unlock()
						if snapshot.ActiveGoal.Confirmation.Settled() {
							w.offerDeferredArchitecture()
							if goal := snapshot.ActiveGoal; !detached && event.TargetID == "goal" && (goal.ID != announcedGoal.ID || goal.Revision != announcedGoal.Revision) {
								announcedGoal = goal
								w.autoGoalConfirmed(ctx, goal)
							}
						}
						w.requestRepaint()
					}
				}
				if w.store != nil && (event.TargetID == app.SettingProposalActivity || event.Kind == control.ResyncRequired) {
					if changes, err := w.store.MarshalSettingsChanges(ctx, w.projectID); err == nil {
						for i := len(changes) - 1; i >= 0; i-- {
							c := changes[i]
							if c.Actor == "Marshal" && (event.Kind == control.ResyncRequired || c.Revision == event.Revision) {
								w.noteProposedSetting(c)
							}
						}
					}
				}
				if event.TargetID == "gates" || event.Kind == control.ResyncRequired {
					w.refreshGatesSoon()
				}
				if w.executionHost != nil {
					for _, req := range w.executionHost.PendingPermissions() {
						_ = w.queuePermissionChecked(req)
					}
				}
				m := w.marshalSession()
				m.mu.Lock()
				id, provider := m.runID, m.provider
				m.mu.Unlock()

				snapshot, err := client.Snapshot(ctx, control.MarshalExecution{ID: id})
				if err != nil {
					continue
				}
				state := snapshot.MarshalExecution
				id = state.RunID
				if provider == "" {
					provider = state.Provider
					if !providerspec.CanBeMarshal(provider) {
						provider = ""
					}
				}
				m.mu.Lock()
				m.runID = id
				if m.provider == "" {
					m.provider = provider
				}
				m.mu.Unlock()
				m.hostRunning.Store(state.Running)
				panel := hostMarshalPanel(state, provider)
				if detached {
					w.showHostRun(ctx, panel)
				} else {
					w.marshalPublish(m, id, panel)
				}
				if w.executionHost != nil {
					w.presentHostContinuations(ctx, state)
				}
				if !state.Running && completed != state.RequestID {
					completed = state.RequestID
					m.mu.Lock()
					drain := m.onIdle
					queued := m.nextProvider != "" || len(m.nextTaskMoves) > 0 || len(m.nextStop) > 0
					m.mu.Unlock()
					if queued && drain != nil {
						drain()
					}
					if w.executionHost != nil {
						w.ensureMarshalDraftWatch(w.workDir, provider, id)
					}
				}

			}
			sub.Close()
			w.hostBoardDisconnected()
		}
	})
}

// marshalHostAmendDecision uses the host's current preview even after reattachment.
func (w *Workspace) marshalHostAmendDecision(ctx context.Context, approve bool) (string, error) {
	m := w.marshalSession()
	m.mu.Lock()
	id := m.runID
	m.mu.Unlock()
	snapshot, err := w.executionClient.Snapshot(ctx, control.MarshalExecution{ID: id})
	if err != nil {
		return "", err
	}
	state := snapshot.MarshalExecution
	if state.Running {
		return "", model.ErrConflict
	}
	pending := state.PendingAmendment
	if pending == nil {
		return "", errors.New("no major amendment awaits a decision")
	}
	revision := pending.Revision
	if !approve {
		revision = pending.CurrentRevision
	}
	request, err := model.NewID("amend-decision-")
	if err != nil {
		return "", err
	}
	_, err = w.executionClient.Submit(ctx, control.Command{RequestID: request, IdempotencyKey: request, ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: state.RunID, ExpectedRevision: revision, Operation: control.MarshalAmendDecide{Digest: pending.Digest, Approve: approve}})
	if err != nil {
		return "", err
	}
	if approve {
		return "Amendment accepted for application by the host; review and approve the revised plan before execution.", nil
	}
	return "Amendment denial submitted to the host.", nil
}

// hostMarshalPanel keeps polling and event observations consistent, including
// durable amendment reviews that have not changed the stored run yet.
func hostMarshalPanel(state control.MarshalExecutionState, provider string) *MarshalPanel {
	if provider == "" {
		provider = state.Provider
		if !providerspec.CanBeMarshal(provider) {
			provider = ""
		}
	}
	note := "running"
	if !state.Running {
		var cause error
		if state.Error != "" {
			cause = errors.New(state.Error)
		}
		note, _ = marshalExecuteOutcome(state.Run, cause, state.StopCause != "", state.StopCause)
		if cause != nil && pauseCause(state.Run.Pause) == pauseFinalCheck {
			note = resumeFailedPrefix + app.RedactApprovalText(state.Error)
		}
		if stop := state.DeliveryStop; stop != nil {
			delivery := &app.DeliveryStopError{Reason: stop.Reason, Next: stop.Next}
			if stop.RetryClose {
				note = knownCloseStopNote(delivery)
			} else {
				note = knownStopNote(delivery)
			}
		}
	}
	preview := state.Run
	if pending := state.PendingAmendment; pending != nil {
		preview.Tasks = pending.Tasks
		preview.State = marshal.Drafting
		note = "major amendment proposed · /marshal amend approve or deny"
	}
	panel := newMarshalPanel(state.RunID, provider, preview, note)
	panel.Stopped = state.Error != ""
	return panel
}
