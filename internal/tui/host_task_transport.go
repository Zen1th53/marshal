package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerterminal"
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
			ticker := time.NewTicker(time.Second)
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

// adoptSurvivingWorkers retains the caller-held lock contract used by recovery.
// Release it for IO and reacquire it before returning to the caller.
func (w *Workspace) adoptSurvivingWorkers(projectRoot string) {
	w.tmuxMu.Unlock()
	defer w.tmuxMu.Lock()
	w.recoverSurvivingWorkers(projectRoot)
}

func (w *Workspace) recoverSurvivingWorkers(projectRoot string) {
	if w.tmuxSession == "" {
		return
	}
	panes, err := tmux.ListPanes(context.Background(), w.tmuxSession)
	if err != nil {
		return
	}
	for _, p := range panes {
		record, err := loadAgentRecord(projectRoot, p.PaneID)
		if err != nil || record.Project != tmux.ProjectHash(projectRoot) || record.Session != w.tmuxSession {
			continue
		}
		w.tmuxMu.Lock()
		hosted := w.agentRecordHostedBy(record, p)
		w.tmuxMu.Unlock()
		if !hosted {
			// The recorded pane is gone; its ID now names an unrelated pane.
			_ = os.Remove(agentRecordPath(projectRoot, p.PaneID))
			continue
		}
		w.tmuxMu.Lock()
		_, exists := w.tmuxActiveWins[record.ID]
		w.tmuxMu.Unlock()
		if exists {
			continue
		}
		agent := &activeTmuxAgent{id: record.ID, role: record.Role, taskID: record.TaskID, runID: record.RunID, executionRunID: record.ExecutionRunID, canonicalTaskID: record.CanonicalTaskID, provider: record.Provider, label: record.Label, window: record.Window, windowID: p.WindowID, paneID: p.PaneID, pid: p.PID, state: "working", launchOrigin: record.LaunchOrigin, readOnly: record.LaunchOrigin.ReadOnly(record.Role == "marshal-chat"), supervisor: record.Supervisor, isJoined: p.WindowID == w.tmuxMarshalWinID}
		if ruleOwner := adoptedCodexRule(projectRoot, record.CodexRule); ruleOwner != nil {
			agent.briefingDir = ruleOwner
		}
		if record.Role == "marshal-chat" && record.PanePID > 1 {
			// A PID-matched record identifies the private group tmux gave
			// this chat, even if its pane leader is already gone.
			agent.pgid = record.PanePID
		}
		agentCtx, cancel := context.WithCancel(context.Background())
		agent.cancel = cancel
		agent.doneChan = make(chan struct{})
		if record.Role == "marshal-chat" && record.Outcome == "failed" && p.Dead {
			agent.state = "failed"
			close(agent.doneChan)
			w.tmuxMu.Lock()
			w.tmuxActiveWins[record.ID] = agent
			w.tmuxMu.Unlock()
			_, exitCode, _ := tmux.PaneDeadStatus(agentCtx, p.PaneID)
			w.setChatFailure(marshalPaneFailure(agentCtx, p.PaneID, record.Provider, exitCode))
			continue
		}
		var watch *nativeHistoryWatch
		var saved chatBinding
		var chatRecoveryErr error
		hostOwnedChat := record.Role == "marshal-chat" && w.executionHost != nil && w.executionHost.NativeTransport().OwnsNativeWindow(p.PaneID, p.PID)
		if record.Role == "marshal-chat" {
			if p.InputOff {
				agent.chatStartup = chatStartupHolding
			}
			policy := w.marshalChatPolicy(agentCtx)
			w.noteMarshalWritesFor(agent.provider, policy)
			// A previous host has no current isolation proof. A launch owned by
			// this host retains its proof when only the terminal is replaced.
			if !hostOwnedChat {
				decision := w.enforceMarshalLaunchConfinementFor(agentCtx, surfaceWorkspaceNativeReattach, agent.provider, projectRoot, policy)
				if !decision.Allowed || decision.ToolOnlyFallback || decision.Mechanism == confinementOSBwrap {
					_ = tmux.KillPane(agentCtx, agent.paneID)
					agent.briefingDir.remove()
					cancel()
					w.RecordActivity("Previous chat retired; a confined launch is required.")
					continue
				}
			}
			saved = loadChatBinding(projectRoot)
			if !saved.chatBindingCurrent(agent.provider, policy) {
				_ = tmux.KillPane(agentCtx, agent.paneID)
				agent.briefingDir.remove()
				cancel()
				w.RecordActivity("The previous chat was closed. Its replacement opens with the current work mode.")
				continue
			}
			checked, checkErr := confineMarshalChatFor(agent.provider, projectRoot, slices.Clone(saved.Args), policy)
			if checkErr != nil || !slices.Equal(checked, saved.Args) {
				_ = tmux.KillPane(agentCtx, agent.paneID)
				agent.briefingDir.remove()
				cancel()
				w.RecordActivity("Previous chat retired; current read-only settings are required.")
				continue
			}
			agent.mcpLaunchID = saved.MCPLaunchID
			agent.binary = saved.Binary
			agent.args = saved.Args
			agent.env = saved.Env
			agent.chatConfinement = saved.Confinement
			agent.sessionID = saved.SessionID
			agent.historyPath = saved.HistoryPath
			agent.codexHomeID = saved.CodexHomeID
			agent.historyBaseline = saved.HistoryBaseline
			home, _ := codexHomeIn(projectRoot, os.Getenv("CODEX_HOME"))
			watch = w.chatHistoryWatch(projectRoot, agent.provider, agent.binary, home)
			if canonicalNeutralProvider(agent.provider) == "codex" && agent.codexHomeID != "" {
				if agent.codexHomeID != usage.CodexHomeID(home) {
					watch.dir = ""
				} else {
					agent.env = plannerCodexEnv(agent.env, home)
					if agent.historyPath != "" && !filepath.IsAbs(agent.historyPath) {
						agent.historyPath = filepath.Join(watch.dir, agent.historyPath)
					}
				}
			}
			baseline, err := w.prepareChatHistoryWatch(projectRoot, watch, saved.SessionID, saved.HistoryBaseline)
			if err == nil {
				agent.historyBaseline = baseline
			}
			if err != nil {
				chatRecoveryErr = err
				watch = nil
			}
			agent.chatWatch = watch
		}
		w.tmuxMu.Lock()
		w.tmuxActiveWins[record.ID] = agent
		w.tmuxMu.Unlock()
		if record.Role == "marshal-chat" {
			if chatRecoveryErr == nil && !hostOwnedChat {
				chatRecoveryErr = w.restoreRecoveredChatMCP(agentCtx, projectRoot, agent, saved)
			}
			if chatRecoveryErr == nil {
				chatRecoveryErr = w.saveChatBindingForAgent(projectRoot, agent)
			}
			if chatRecoveryErr != nil {
				// Keep monitoring /exit and capturing a not-yet-known own
				// conversation, but never observe a foreign binding.
				w.tmuxMu.Lock()
				if errors.Is(chatRecoveryErr, errChatMCPBindingMismatch) {
					agent.chatWatch = nil
				}
				agent.state = "mcp-unavailable"
				w.tmuxMu.Unlock()
				w.chatMCPRecoveryFailed(projectRoot, chatRecoveryErr)
			}
		}
		_ = w.bindWorkspaceKeys(context.Background(), agent.paneID, projectRoot)
		w.monitorAgent(agentCtx, agent, projectRoot, nil, watch, nil, nil, nil)
	}
}

// wrapServiceDriversForTmux wraps the drivers in MarshalService to integrate dispatched task workers with tmux.
func (w *Workspace) wrapServiceDriversForTmux(service *app.MarshalService) {
	if w.executionHost != nil && service != nil {
		w.wrapHostTaskDrivers(service)
		return
	}
	if service == nil {
		return
	}
	for name, d := range service.Drivers {
		if _, ok := d.(*tmuxTaskDriver); !ok {
			service.Drivers[name] = &tmuxTaskDriver{inner: d, w: w, name: name}
		}
	}
	for name, d := range service.GovernedDrivers {
		if _, ok := d.(*tmuxTaskDriver); !ok {
			service.GovernedDrivers[name] = &tmuxTaskDriver{inner: d, w: w, name: name}
		}
	}
}

type tmuxTaskDriver struct {
	inner    driver.Driver
	w        *Workspace
	name     string
	monitors sync.Map // driver handles to notification completion channels
}

func (t *tmuxTaskDriver) Mode() marshal.WorkerMode {
	return t.inner.Mode()
}

func (t *tmuxTaskDriver) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	if req.Task.ImportedResult == nil && canonicalAuthProvider(req.Task.Worker) != "" {
		var binary string
		if nativeDrv, ok := t.inner.(driver.Native); ok {
			binary = nativeDrv.Binary
		}
		if err := t.w.preflightProviderAuth(ctx, req.Task.Worker, binary, workerenv.PinWorkerEnv(ctx, req.Task.Worker, nil)); err != nil {
			return nil, err
		}
	}
	root := t.w.workDir
	agentID := taskAgentID(req)
	if err := resetAgentOutcome(root, agentID); err != nil {
		return nil, err
	}
	agent := &activeTmuxAgent{id: agentID, role: "task", launchOrigin: nativeLaunchAutomated, taskID: req.Task.PlanTaskID, provider: req.Task.Worker, runID: req.RunID, label: "Task " + req.Task.PlanTaskID + " (" + req.Task.Worker + ")", state: "working", readOnly: true, driver: t.inner, doneChan: make(chan struct{})}
	host := func(ctx context.Context, socket string) error {
		name := tmux.TaskWindowName(strings.TrimPrefix(agentID, "task-"), root)
		if t.inner.Mode() == marshal.Governed {
			ctx = withTaskRelayView(ctx, root, agentID)
		}
		// A governed task runs its processes one after another, each on a
		// terminal of its own; they all show in the task's one window. Only
		// the first opens it: a later one replaces the view in that pane, so
		// a task never leaves a window per process behind.
		t.w.tmuxMu.Lock()
		pane := agent.paneID
		t.w.tmuxMu.Unlock()
		if pane != "" {
			argv, err := hostRelayCommand(ctx, socket)
			if err != nil {
				return err
			}
			if err := tmux.RespawnPaneIn(ctx, pane, req.Worktree, argv); err == nil {
				if err := tmux.SetPaneReadOnly(ctx, pane, true); err != nil {
					return err
				}
				t.w.bindWorkspaceKeysBestEffort(ctx, pane, root)
				return nil
			}
			// The window was closed by hand: open it again below.
		}
		var hosted string
		if err := t.w.hostNativeTmuxWindow(ctx, name, req.Worktree, socket, nativeLaunchAutomated, &hosted); err != nil {
			return err
		}
		t.w.tmuxMu.Lock()
		agent.paneID = hosted
		t.w.tmuxMu.Unlock()
		agent.window = name
		panes, err := tmux.ListPanes(ctx, t.w.tmuxSession)
		if err != nil {
			return err
		}
		for _, p := range panes {
			if p.PaneID == agent.paneID {
				agent.paneID = p.PaneID
				agent.windowID = p.WindowID
				agent.pid = p.PID
				break
			}
		}
		// Only the terminal host creates an active pane record. Imported
		// results run checks without ever invoking this host.
		t.w.tmuxMu.Lock()
		t.w.tmuxActiveWins[agentID] = agent
		t.w.tmuxMu.Unlock()
		if err := tmux.SetWindowOption(ctx, agent.paneID, "remain-on-exit", "on"); err != nil {
			return err
		}
		if err := tmux.SetPaneReadOnly(ctx, agent.paneID, true); err != nil {
			return err
		}
		t.w.bindWorkspaceKeysBestEffort(ctx, agent.paneID, root)
		return nil
	}
	observer := func(ref processgroup.Reference) error {
		t.w.tmuxMu.Lock()
		agent.supervisor = ref
		snapshot, session := copyAgentLocked(agent), t.w.tmuxSession
		t.w.tmuxMu.Unlock()
		return saveAgentRecord(root, session, snapshot)
	}
	launchCtx := workerterminal.WithLifecycle(workerterminal.WithHost(ctx, host), observer)
	launchCtx = workerterminal.WithCompletion(launchCtx, agentCompletion(root, agentID))
	launchCtx = workerterminal.WithIdentity(launchCtx, func(id workerterminal.Identity) error {
		t.w.tmuxMu.Lock()
		agent.executionRunID = id.ExecutionRunID
		agent.canonicalTaskID = id.CanonicalTaskID
		snapshot, session := copyAgentLocked(agent), t.w.tmuxSession
		t.w.tmuxMu.Unlock()
		return saveAgentRecord(root, session, snapshot)
	})
	driverToLaunch := configureWorkerDriverExtreme(t.inner, root, agent)
	h, err := driverToLaunch.Launch(launchCtx, req)
	if err != nil {
		t.w.tmuxMu.Lock()
		delete(t.w.tmuxActiveWins, agentID)
		pane := agent.paneID
		t.w.tmuxMu.Unlock()
		if pane != "" {
			_ = tmux.KillPane(context.Background(), pane)
		}
		return nil, err
	}
	t.w.tmuxMu.Lock()
	agent.handle = h
	t.w.tmuxMu.Unlock()
	t.w.updateTmuxStatusLine(ctx)
	t.monitors.Store(h, agent.doneChan)
	if !t.w.workers.start(ctx, &t.w.tmuxMonitors, func(ctx context.Context) { defer close(agent.doneChan); t.w.monitorTaskAuthAndState(ctx, agent, h) }) {
		close(agent.doneChan)
	}
	return h, nil
}

func (t *tmuxTaskDriver) Wait(ctx context.Context, h *driver.Handle) (marshal.HandIn, error) {
	handin, err := t.inner.Wait(ctx, h)
	t.joinMonitor(h)

	taskID := h.Request().Task.PlanTaskID
	worker := h.Request().Task.Worker
	agentID := taskAgentID(h.Request())
	root := t.w.workDir
	if t.w.runtime != nil && t.w.runtime.ProjectRoot() != "" {
		root = t.w.runtime.ProjectRoot()
	}

	if app.IsManualAttemptStopped(context.Cause(ctx)) && (err == nil || errors.Is(err, context.Canceled)) {
		t.w.tmuxMu.Lock()
		agent := t.w.tmuxActiveWins[agentID]
		t.w.tmuxMu.Unlock()
		if agent != nil {
			err = errors.Join(err, t.w.retainAndCloseAgent(context.Background(), agent, root, "stopped"))
			t.w.updateTmuxStatusLine(context.Background())
		}
		return handin, err
	}

	hasFailure, failedChecks := failedCheckExits(handin, err)
	// authFailed only reports this task's exit; providerFailed (the CLI's own
	// sign-in error, or codex confirmed by `codex login status`) alone marks
	// the provider. Not the worker's reply, its hand-in records or its pane.
	var launchBinary string
	if nativeDrv, ok := t.inner.(driver.Native); ok {
		launchBinary = nativeDrv.Binary
	}
	authFailed, providerFailed := cliLaunchAuthFailure(ctx, worker, launchBinary, workerenv.PinWorkerEnv(ctx, worker, nil), h)

	t.w.tmuxMu.Lock()
	agent, ok := t.w.tmuxActiveWins[agentID]
	approvalID, waiting := "", false
	if ok && agent != nil {
		approvalID, waiting = taskHandleApprovalWait(agent, h, err)
	}
	t.w.tmuxMu.Unlock()

	if providerFailed {
		t.w.markProviderAuthUnavailable(worker, providerNotSignedInMessage(worker))
	} else if !authFailed && err == nil && !hasFailure && handin.ResultCommit != "" {
		// A launch that ended with a hand-in is the provider answering.
		t.w.providerAnswered(worker)
	}

	if ok && agent != nil {
		// An orchestration handle may end while its canonical task waits for
		// approval. Its provider turn/pane is retained for that exact continuation.
		if !waiting {
			if closeErr := t.w.retainAndCloseAgent(context.Background(), agent, root, "completed"); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
		t.w.updateTmuxStatusLine(context.Background())
		authMessage := ""
		if authFailed {
			authMessage = providerNotSignedInMessage(worker)
		}
		state, message := taskExitAnnouncement(taskID, app.TaskAttempt(h.Request().Task), approvalID, waiting, err, hasFailure, authMessage, failedChecks)
		if alertErr := t.w.deliverEgressAlert(app.EgressAlert{RunID: h.Request().RunID, ParentRunID: h.Request().RunID, TaskID: taskID, Worker: worker, Kind: "task " + state, State: state, Message: message}); alertErr != nil {
			err = errors.Join(err, alertErr)
		}
	}

	return handin, err
}

// failedCheckExits separates a worker failure from a check that did not
// pass. The records after the worker's own are one per approved check; a
// non-zero check exit on a hand-in that has a result commit is reported by
// name and exit code, not as a failed worker.
func failedCheckExits(handin marshal.HandIn, err error) (failed bool, checks []string) {
	failed = err != nil
	checksFrom := len(handin.RuntimeObserved) - len(handin.CheckResults)
	if checksFrom < 0 {
		checksFrom = len(handin.RuntimeObserved)
	}
	for i, record := range handin.RuntimeObserved {
		if record.ExitCode == 0 {
			continue
		}
		if i >= checksFrom && err == nil && handin.ResultCommit != "" && record.Command == handin.CheckResults[i-checksFrom].Command {
			text := fmt.Sprintf("%s (exit %d)", oneLine(RedactContent(record.Command, nil)), record.ExitCode)
			if record.CheckCouldNotRun() {
				text = "check could not run: " + text
			} else {
				text = "check did not pass: " + text
			}
			checks = append(checks, text)
			continue
		}
		failed = true
	}
	if failed {
		checks = nil
	}
	return failed, checks
}

func (t *tmuxTaskDriver) Cancel(h *driver.Handle) error {
	err := t.inner.Cancel(h)
	t.joinMonitor(h)
	return err
}

func (t *tmuxTaskDriver) joinMonitor(h *driver.Handle) {
	if done, ok := t.monitors.Load(h); ok {
		<-done.(chan struct{})
		t.monitors.Delete(h)
	}
}

func taskAgentID(req driver.Request) string {
	return taskEvidenceIdentifier(req.RunID, req.Task.PlanTaskID)
}
