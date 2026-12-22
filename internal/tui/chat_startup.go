package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/usage"
)

const chatStartupNotice = "Chat is starting. Keys typed in the chat pane now are discarded."
const chatStartupDropped = "Any keys typed in the chat pane during startup were discarded."

func chatTrustWords(name string) string {
	return name + " asks whether you trust this folder. In terminal chat (F11 from the Board), choose with the keys shown. " + chatStartupDropped
}

type chatStartupPhase uint8

const (
	chatStartupDone chatStartupPhase = iota
	chatStartupHolding
	chatStartupDialog
)

func (w *Workspace) chatStartupStatus() string {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil && a.chatStartup == chatStartupHolding && a.state != "failed" {
		return chatStartupNotice
	}
	return ""
}

// Board and Web messages stay queued while raw pane input is held and while
// the owner is answering a provider's startup dialog.
func (w *Workspace) chatStartupBlocksDelivery(pane string) bool {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	a := w.tmuxActiveWins["marshal-chat"]
	return a != nil && a.paneID == pane && (a.chatStartup != chatStartupDone || a.chatPrompt == chatWaitTrust)
}

// Capture and release are serialized with respawn so an observation from the
// previous process cannot enable input on its replacement.
func (w *Workspace) captureChatStartup(ctx context.Context, agent *activeTmuxAgent, last *string) (string, error) {
	w.chatStartupMu.Lock()
	defer w.chatStartupMu.Unlock()
	w.tmuxMu.Lock()
	pane, provider, phase := agent.paneID, agent.provider, agent.chatStartup
	w.tmuxMu.Unlock()
	frame, err := tmux.CaptureVisiblePaneStyled(ctx, pane)
	if err != nil {
		*last = ""
		if phase == chatStartupDone {
			w.observeChatInput(pane, provider, "")
		}
		return "", err
	}
	if phase == chatStartupDone {
		if frame == *last && frame != "" {
			return frame, nil
		}
		*last = frame
		w.observeChatInput(pane, provider, frame)
		w.requestRepaint()
		return frame, nil
	}

	// Both Boards can show the current dialog while pane input settles.
	w.observeChatInput(pane, provider, frame)
	next := nextChatStartupPhase(phase, provider, frame)
	if next == phase {
		return frame, nil
	}
	// A partial draw cannot open input or release queued messages.
	select {
	case <-ctx.Done():
		return frame, ctx.Err()
	case <-time.After(saySettle):
	}
	second, err := tmux.CaptureVisiblePaneStyled(ctx, pane)
	if err != nil || second != frame {
		return frame, err
	}
	if phase == chatStartupHolding {
		if err := tmux.SetPaneReadOnly(ctx, pane, false); err != nil {
			return frame, err
		}
	}
	w.tmuxMu.Lock()
	agent.chatStartup = next
	w.tmuxMu.Unlock()
	if next == chatStartupDone {
		w.RecordActivity(chatStartupDropped)
	} else {
		w.requestRepaint()
	}
	return frame, nil
}

func nextChatStartupPhase(phase chatStartupPhase, provider, frame string) chatStartupPhase {
	dialect := composerDialectFor(provider)
	surface, composer := chatComposerSurface(dialect, frame)
	wait := chatWaitingFor(surface)
	switch {
	case providerDialogOpen(surface), wait != chatWaitNone && wait != chatWaitTrust:
		return chatStartupDialog
	case wait == chatWaitNone && (composerClear(dialect, frame) ||
		composer && !chatActiveWork(plainPaneLines(frame))):
		return chatStartupDone
	default:
		return phase
	}
}

// startChatAfterWorkModeChoice starts the Marshal chat at launch, once a new
// project's work mode is chosen.
func (w *Workspace) startChatAfterWorkModeChoice(projectRoot string) {
	w.afterWorkModeChoice(func() {
		if launchChatAtStartForTest != nil {
			launchChatAtStartForTest(w, projectRoot)
			return
		}
		ctx := w.workers.context()
		// Before an input loop is running, finish ready startup work as part
		// of initialization. The briefing reads only the stored planning intake.
		if w.uiEvents == nil {
			if ctx.Err() == nil {
				w.launchMarshalChatAtStart(ctx, projectRoot)
			}
			return
		}
		w.startBackground(ctx, func(ctx context.Context) {
			w.launchMarshalChatAtStart(ctx, projectRoot)
		})
	})
}

// launchChatAtStartForTest, when set, replaces the chat's start at launch.
var launchChatAtStartForTest func(w *Workspace, projectRoot string)

// launchMarshalChatAtStart is the chat's start at launch.
func (w *Workspace) launchMarshalChatAtStart(ctx context.Context, projectRoot string) {
	if w.runtime == nil {
		w.ensureMarshalChatAuto(projectRoot)
	}
	if w.runtime != nil && tmux.IsInsideTmux() {
		if _, err := w.marshalChat(context.WithValue(ctx, tmuxBackgroundLaunchKey{}, true)); err != nil && ctx.Err() == nil && !isProviderAuthError(err) {
			if busyResuming(err) {
				// The run is already being continued (the chat's own resume
				// or the automatic one got there first): this second
				// attempt has nothing to do and is not news for the owner.
				w.logTUIError("Marshal chat start during a resume", err)
			} else {
				w.RecordActivity("Marshal chat: " + err.Error())
				w.reportMarshalStartFailure(err)
			}
		}
	}
	// The chat's start continues an interrupted run it recovers; when it did
	// not get that far, or there is no tmux chat, the launch does.
	w.continueStoredRunAtStart(ctx)
}

// ensureMarshalChatAuto opens the Marshal chat pane automatically if not already active (F3).
func (w *Workspace) ensureMarshalChatAuto(projectRoot string) {
	w.chatBinding.launchMu.Lock()
	defer w.chatBinding.launchMu.Unlock()
	if w.nativeChatActive() {
		return
	}
	if w.tmuxSession == "" {
		return
	}
	w.tmuxMu.Lock()
	_, ok := w.tmuxActiveWins["marshal-chat"]
	w.tmuxMu.Unlock()
	if ok {
		return
	}
	chatWin := tmux.ChatWindowName(projectRoot)
	ctx := w.workers.context()
	exists, _ := tmux.WindowExists(ctx, w.tmuxSession, chatWin)
	if exists {
		w.recoverSurvivingWorkers(projectRoot)
		w.tmuxMu.Lock()
		_, ok := w.tmuxActiveWins["marshal-chat"]
		w.tmuxMu.Unlock()
		if ok {
			return
		}
	}
	if err := w.startMarshalChat(ctx, projectRoot); err != nil && ctx.Err() == nil && !isProviderAuthError(err) {
		w.RecordActivity(err.Error())
		w.reportMarshalStartFailure(err)
	}
}

func (w *Workspace) startMarshalChat(ctx context.Context, projectRoot string) (err error) {
	w.marshalStartWhy.Store(nil)
	provider, note := w.chooseMarshalProvider(ctx)
	if provider == "" {
		return errors.New(note)
	}
	defer func() { err = w.markMarshalStartFailure(provider, err) }()
	binaryName := provider
	if provider == "antigravity" {
		binaryName = "agy"
	}
	binary, err := exec.LookPath(binaryName)
	if err != nil {
		binary = binaryName
	}

	winName := tmux.ChatWindowName(projectRoot)
	brief, err := w.currentMarshalRoleBriefing(ctx, provider)
	if err != nil {
		return marshalNotStarted(provider, errors.New("protocol unavailable"))
	}
	home, err := w.plannerCodexHome(ctx, provider, projectRoot)
	if err != nil {
		return marshalNotStarted(provider, err)
	}

	policy := w.marshalChatPolicy(ctx)
	// The binding decides whether this launch resumes a saved conversation,
	// and a resumed conversation takes no opening cue, so it is read first.
	saved := loadChatBinding(projectRoot)
	sessionID, historyPath := saved.plannerSessionFor(provider, projectRoot, home, policy)
	resume := sessionID != ""
	base, err := w.marshalChatEffortArgs(ctx, provider, projectRoot, nil)
	if err != nil {
		return marshalNotStarted(provider, err)
	}
	args, env, dir, err := prepareMarshalLaunchFor(provider, projectRoot, base, w.marshalContinuityBriefing(projectRoot, brief)+chatHandoffBlock(projectRoot, provider, !resume), resume, policy)
	if err == nil {
		env = plannerCodexEnv(append(providerHomeEnv(os.Getenv), env...), home)
		w.noteMarshalWritesFor(provider, policy)
		decision := w.enforceMarshalLaunchConfinementFor(ctx, surfaceTmuxExecution, provider, projectRoot, policy)
		env = append(env, marshalConfinementEnv(decision)...)
	}
	if err == nil {
		args, env, dir, err = w.prepareMarshalChatMCP(ctx, provider, projectRoot, args, env, dir)
		if err != nil {
			err = w.marshalMCPLaunchFailed(ctx, provider, err)
		}
	}
	if err == nil && canonicalNeutralProvider(provider) == "opencode" {
		// OpenCode's model and its subagents are set in its config, which
		// only a private server reads.
		env, err = w.openCodeSessionEnv(ctx, env, false, true)
		args = openCodeOwnServerArgs(ctx, binary, args)
	}
	if err != nil {
		dir.remove()
		return err
	}
	dir = w.denyRootToCodex(provider, projectRoot, args, env, dir)
	launched := false
	defer func() {
		if !launched {
			dir.remove()
		}
	}()

	runID := saved.RunID
	m := w.marshalSession()
	m.mu.Lock()
	if m.runID != "" {
		runID = m.runID
	}
	m.mu.Unlock()
	if resume {
		args = append(marshalResumeArgs(provider, sessionID), args...)
	}
	watch := w.chatHistoryWatch(projectRoot, provider, binary, home)
	baseline, err := w.prepareChatHistoryWatch(projectRoot, watch, sessionID)
	if err != nil {
		return err
	}
	if err := w.preflightProviderAuth(ctx, provider, binary, env); err != nil {
		return err
	}
	// Persist the prelaunch history even if the process crashes before binding.
	confinement := chatLaunchConfinement(policy, provider, args)
	if err := saveChatBinding(projectRoot, chatBinding{Provider: provider, Binary: binary, Args: args, Env: env, SessionID: sessionID, HistoryPath: historyPath, RunID: runID, HistoryBaseline: baseline, Confinement: confinement}); err != nil {
		return err
	}
	cmd, err := confineMarshalCommandFor(ctx, provider, projectRoot, policy, marshalChatCommand(binary, args))
	if err != nil {
		return marshalNotStarted(provider, fmt.Errorf("read-only launch settings failed: %w", err))
	}

	var paneID string
	if w.executionHost != nil {
		hosted, launchErr := w.executionHost.NativeTransport().LaunchNativeWindow(ctx, app.NativeWindowRequest{Root: projectRoot, Session: w.tmuxSession, ID: "marshal-chat", Name: winName, Provider: provider, Env: env, Command: cmd, Origin: nativeLaunchOperator})
		paneID, err = hosted.Pane, launchErr
	} else {
		paneID, err = tmux.NewChatWindow(ctx, w.tmuxSession, winName, projectRoot, env, cmd)
	}
	if err != nil {
		return marshalNotStarted(provider, fmt.Errorf("tmux window not opened: %w", redactedCause{err}))
	}
	launched = true
	// Notices that could not be delivered while the chat was closed are
	// replayed now; each is admitted once by its event ID.
	w.replayMarshalNotices(ctx)
	windowID := ""
	pid := 0
	pgid := 0

	panes, _ := tmux.ListPanes(ctx, w.tmuxSession)
	for _, p := range panes {
		if p.PaneID == paneID {
			windowID = p.WindowID
			pidVal, pgidVal, err := tmux.PanePIDAndPGID(ctx, paneID)
			if err == nil && pidVal > 0 {
				pid = pidVal
				pgid = pgidVal
			} else {
				pid = p.PID
				pgid = p.PID
			}
			break
		}
	}

	agentCtx, cancel := context.WithCancel(context.Background())
	agent := &activeTmuxAgent{
		id:              "marshal-chat",
		role:            "marshal-chat",
		provider:        provider,
		label:           "Marshal Chat",
		window:          winName,
		windowID:        windowID,
		paneID:          paneID,
		chatStartup:     chatStartupHolding,
		pid:             pid,
		pgid:            pgid,
		state:           "working",
		readOnly:        false,
		cancel:          cancel,
		doneChan:        make(chan struct{}),
		binary:          binary,
		args:            args,
		env:             env,
		briefingDir:     dir,
		sessionID:       sessionID,
		historyPath:     historyPath,
		historyBaseline: baseline,
		chatWatch:       watch,
		chatConfinement: confinement,
		runID:           runID,
	}

	w.tmuxMu.Lock()
	w.tmuxActiveWins["marshal-chat"] = agent
	w.tmuxMu.Unlock()
	w.clearChatFailure()
	m.mu.Lock()
	m.switchedFrom = ""
	m.mu.Unlock()
	w.activateProposalMCP(agent)
	_ = w.bindWorkspaceKeys(ctx, agent.paneID, projectRoot)
	_ = w.saveChatBindingForAgent(projectRoot, agent)
	w.monitorAgent(agentCtx, agent, projectRoot, dir, watch, nil, nil, nil)
	w.ensureMarshalDraftWatch(projectRoot, provider, runID)
	// A new chat window joins the Board's dock.
	w.kickDock()
	return nil
}

// marshalChatHiddenEnv removes the tmux client variables from the Marshal's
// process. With them, any shell command the Marshal runs reaches MARSHAL's own
// tmux server and could type into the owner's pane (tmux send-keys). The
// Marshal acts only through its MCP tools and proposals.
//
// It also removes the markers of a Claude Code session MARSHAL itself was
// started from. The Marshal chat is a session of its own, not that session's
// child: with CLAUDE_CODE_CHILD_SESSION inherited, Claude Code turns transcript
// saving off, so the chat's conversation ID is never captured and it can bind
// no owner instruction (the browser Accept is refused). The messaging socket
// and token would also let the Marshal reach the launching session.
var marshalChatHiddenEnv = []string{"-u", "TMUX", "-u", "TMUX_PANE",
	"-u", "CLAUDECODE", "-u", "CLAUDE_CODE_CHILD_SESSION", "-u", "CLAUDE_CODE_SESSION_ID",
	"-u", "CLAUDE_CODE_SESSION_ATTENDED", "-u", "CLAUDE_CODE_CHILD_NOTES_DIR",
	"-u", "CLAUDE_CODE_MESSAGING_SOCKET", "-u", "CLAUDE_CODE_MESSAGING_TOKEN",
	"-u", "CLAUDE_CODE_BRIDGE_SESSION_ID", "-u", "CLAUDE_PID",
	// Claude Code fills an idle input with a dimmed suggested prompt (the
	// next goal, a likely answer) that looks like the owner's own text and
	// does not always send on the first Enter. The Marshal chat never shows it.
	"CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=false"}

// marshalChatCommand is the argv that starts the Marshal chat CLI without
// the tmux client variables.
func marshalChatCommand(binary string, args []string) []string {
	cmd := append([]string{"env"}, marshalChatHiddenEnv...)
	cmd = append(cmd, binary)
	return append(cmd, args...)
}

func (w *Workspace) restartMarshalChat(ctx context.Context, agent *activeTmuxAgent, root string) error {
	err := w.respawnMarshalChat(ctx, agent, root, true)
	if err != nil && ctx.Err() == nil {
		w.reportMarshalStartFailure(err)
	}
	return err
}

// Recovery uses an in-place respawn: falling back to another window could
// obscure a failed restore or resume the conversation in two provider panes.
func (w *Workspace) respawnMarshalChat(ctx context.Context, agent *activeTmuxAgent, root string, allowNewWindow bool) error {
	w.tmuxMu.Lock()
	original := agent
	agent = copyAgentLocked(agent)
	w.tmuxMu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	provider := agent.provider
	if canonicalNeutralProvider(provider) == "opencode" {
		return marshalNotStarted(provider, errors.New(providerspec.OpenCodeWorkerOnly))
	}
	if provider == "" {
		var note string
		provider, note = w.chooseMarshalProvider(ctx)
		if provider == "" {
			return errors.New(note)
		}
	}

	home, err := w.plannerCodexHome(ctx, provider, root)
	if err != nil {
		return marshalNotStarted(provider, err)
	}

	policy := w.marshalChatPolicy(ctx)
	// Use this pane's exact conversation, not an earlier launch's ID.
	binding := chatBinding{Provider: provider, SessionID: agent.sessionID, HistoryPath: agent.historyPath, Args: agent.args, Env: agent.env, CodexHomeID: agent.codexHomeID, Confinement: agent.chatConfinement}
	sessionID, historyPath := binding.plannerSessionFor(provider, root, home, policy)

	bin := agent.binary
	if bin == "" {
		binaryName := provider
		if provider == "antigravity" {
			binaryName = "agy"
		}
		if resolved, err := exec.LookPath(binaryName); err == nil {
			bin = resolved
		} else {
			bin = binaryName
		}
		agent.binary = bin
	}

	brief, err := w.currentMarshalRoleBriefing(ctx, provider)
	if err != nil {
		return marshalNotStarted(provider, errors.New("protocol unavailable"))
	}
	var base []string
	if sessionID != "" {
		base = marshalResumeArgs(provider, sessionID)
	}
	base, err = w.marshalChatEffortArgs(ctx, provider, root, base)
	if err != nil {
		return marshalNotStarted(provider, err)
	}
	resumeArgs, env, dir, err := prepareMarshalLaunchFor(provider, root, base, w.marshalContinuityBriefing(root, brief)+chatHandoffBlock(root, provider, sessionID == ""), sessionID != "", policy)
	if err == nil {
		env = plannerCodexEnv(append(providerHomeEnv(os.Getenv), env...), home)
		w.noteMarshalWritesFor(provider, policy)
		decision := w.enforceMarshalLaunchConfinementFor(ctx, surfaceTmuxExecution, provider, root, policy)
		env = append(env, marshalConfinementEnv(decision)...)
	}
	if err == nil {
		resumeArgs, env, dir, err = w.prepareMarshalChatMCP(ctx, provider, root, resumeArgs, env, dir)
		if err != nil {
			err = w.marshalMCPLaunchFailed(ctx, provider, err)
		}
	}
	if err == nil && canonicalNeutralProvider(provider) == "opencode" {
		env, err = w.openCodeSessionEnv(ctx, env, false, true)
		resumeArgs = openCodeOwnServerArgs(ctx, bin, resumeArgs)
	}
	if err != nil {
		dir.remove()
		return err
	}
	dir = w.denyRootToCodex(provider, root, resumeArgs, env, dir)
	launched := false
	defer func() {
		if !launched {
			dir.remove()
		}
	}()
	if err := w.preflightProviderAuth(ctx, provider, bin, env); err != nil {
		dir.remove()
		if !allowNewWindow {
			return err
		}
		_ = w.retainAndCloseAgent(ctx, original, root, "failed")
		if original.cancel != nil {
			original.cancel()
		}
		w.updateTmuxStatusLine(context.Background())
		return err
	}
	cmd := marshalChatCommand(bin, resumeArgs)
	cmd, err = confineMarshalCommandFor(ctx, provider, root, policy, cmd)
	if err != nil {
		return marshalNotStarted(provider, fmt.Errorf("read-only launch settings failed: %w", err))
	}
	if sessionID == "" {
		// A fresh process must bind its own transcript, even after an old
		// watch had pinned the transcript of the process being replaced.
		agent.chatWatch = w.chatHistoryWatch(root, provider, bin, home)
		agent.historyBaseline, err = w.prepareChatHistoryWatch(root, agent.chatWatch, "")
		if err != nil {
			w.RecordActivity("Marshal chat history: " + err.Error())
			agent.chatWatch = nil
		}
	}
	// The restarted chat keeps its role: its lease retires so the launch
	// minted above takes over its open requests and submissions.
	w.retireProposalMCPForResume(original)
	w.chatRestarted()
	w.chatStartupMu.Lock()
	defer w.chatStartupMu.Unlock()
	w.chatTypeMu.Lock()
	w.tmuxMu.Lock()
	original.chatStartup = chatStartupHolding
	original.chatPrompt = chatWaitNone
	w.tmuxMu.Unlock()
	w.chatTypeMu.Unlock()
	w.requestRepaint()
	replacementPane := ""
	if w.executionHost != nil {
		err = w.executionHost.NativeTransport().RespawnNativeWindow(ctx, w.tmuxSession, agent.paneID, root, env, cmd)
		if err != nil && allowNewWindow {
			hosted, launchErr := w.executionHost.NativeTransport().LaunchNativeWindow(ctx, app.NativeWindowRequest{Root: root, Session: w.tmuxSession, ID: "marshal-chat", Name: agent.window, Provider: provider, Env: env, Command: cmd, Origin: nativeLaunchOperator})
			replacementPane, err = hosted.Pane, launchErr
		}
	} else {
		err = tmux.RespawnChatPaneIn(ctx, agent.paneID, root, env, cmd)
		if err != nil && allowNewWindow {
			replacementPane, err = tmux.NewChatWindow(ctx, w.tmuxSession, agent.window, root, env, cmd)
		}
	}
	if err != nil {
		dir.remove()
		return marshalNotStarted(provider, fmt.Errorf("tmux window not opened: %w", redactedCause{err}))
	}
	launched = true
	agent.briefingDir.remove()
	agent.briefingDir = dir
	agent.args = resumeArgs
	agent.env = env
	agent.pid, agent.pgid = 0, 0
	if replacementPane != "" {
		agent.paneID = replacementPane
	}

	if w.dockedChat() == agent.paneID {
		// Docked, the pane's window is the Board's: keep the option on the
		// chat pane alone, so the Board window keeps its own.
		_ = tmux.SetPaneOption(ctx, agent.paneID, "remain-on-exit", "on")
	} else {
		_ = tmux.SetWindowOption(ctx, agent.paneID, "remain-on-exit", "on")
	}
	panes, _ := tmux.ListPanes(ctx, w.tmuxSession)
	for _, p := range panes {
		if p.PaneID == agent.paneID {
			agent.windowID = p.WindowID
			pidVal, pgidVal, err := tmux.PanePIDAndPGID(ctx, p.PaneID)
			if err == nil && pidVal > 0 {
				agent.pid = pidVal
				agent.pgid = pgidVal
			} else {
				agent.pid = p.PID
				agent.pgid = p.PID
			}
			break
		}
	}

	agent.state = "working"
	agent.readOnly = false
	w.tmuxMu.Lock()
	original.binary, original.briefingDir, original.args, original.env = agent.binary, agent.briefingDir, agent.args, agent.env
	original.sessionID, original.historyPath = sessionID, historyPath
	original.historyBaseline, original.chatWatch = agent.historyBaseline, agent.chatWatch
	original.codexHomeID = usage.CodexHomeID(home)
	original.chatConfinement = chatLaunchConfinement(policy, provider, resumeArgs)
	original.paneID, original.windowID, original.pid, original.pgid = agent.paneID, agent.windowID, agent.pid, agent.pgid
	original.state, original.readOnly = agent.state, agent.readOnly
	w.tmuxMu.Unlock()
	w.clearChatFailure()
	w.activateProposalMCP(original)
	_ = w.bindWorkspaceKeys(ctx, agent.paneID, root)
	w.tmuxMu.Lock()
	savedAgent := copyAgentLocked(original)
	w.tmuxMu.Unlock()
	if err := w.saveChatBindingForAgent(root, savedAgent); err != nil {
		w.revokeProposalMCP(original)
		return fmt.Errorf("Marshal chat binding not saved: %w", err)
	}
	w.ensureMarshalDraftWatch(root, provider, agent.runID)
	// A chat respawned in place stays docked; one recreated in a new window
	// is joined again, and the dock's keys are bound to it again (the
	// ordinary agent table was just bound over them).
	w.invalidateDockKeys(agent.paneID)
	w.kickDock()
	return nil
}

// watchMarshalDraft imports every draft the Marshal publishes while its chat
// is alive. It is started for each Marshal chat launch. A rejected draft is
// reported with its exact reason and the watcher keeps running, so the
// Marshal's corrected draft is imported without any owner step. It ends when
// the chat is gone, when it is replaced, or after a draft was imported (plan
// approval then owns the run).
func (w *Workspace) watchMarshalDraft(m *marshalSession, runID, root, provider, note string) {
	m.mu.Lock()
	previousCancel, previousDone := m.draftCancel, m.draftDone
	m.mu.Unlock()
	if previousCancel != nil {
		previousCancel()
	}
	if previousDone != nil {
		<-previousDone
	}
	ctx, cancel := context.WithCancel(w.workers.context())
	done := make(chan struct{})
	m.mu.Lock()
	m.draftCancel, m.draftDone = cancel, done
	m.mu.Unlock()
	if !w.startBackground(ctx, func(ctx context.Context) {
		defer cancel()
		defer close(done)
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// A Manual publication waits for an explicit tasks import.
				if !marshalDraftReady(root) {
					w.tmuxMu.Lock()
					_, chatAlive := w.tmuxActiveWins["marshal-chat"]
					w.tmuxMu.Unlock()
					_, nativeAlive := w.nativeChatDecisionTarget()
					if !chatAlive && !nativeAlive {
						return
					}
					continue
				}
				if manual, err := w.manualMode(ctx); err != nil || manual {
					continue
				}
				if w.draftMustWait(ctx, m, runID, provider, root) {
					continue
				}
				data, exists, err := consumeMarshalDraft(root)
				if err != nil || !exists {
					w.tmuxMu.Lock()
					_, chatAlive := w.tmuxActiveWins["marshal-chat"]
					w.tmuxMu.Unlock()
					_, nativeAlive := w.nativeChatDecisionTarget()
					if !chatAlive && !nativeAlive {
						return
					}
					continue
				}
				if w.importWatchedMarshalDraft(ctx, m, runID, provider, data) {
					return
				}
			}
		}
	}) {
		cancel()
		close(done)
	}
}

// importWatchedMarshalDraft imports one consumed draft. It reports true when
// the draft became the canonical Process 04 plan. A rejection is published
// with its reason and leaves the watcher running for the next draft.
func (w *Workspace) importWatchedMarshalDraft(ctx context.Context, m *marshalSession, runID, provider string, data []byte) bool {
	if manual, err := w.manualMode(ctx); err != nil || manual {
		return false
	}
	m.mu.Lock()
	service := m.service
	m.mu.Unlock()
	if service == nil {
		var err error
		if service, _, _, err = w.marshalService(ctx, runID); err != nil {
			// The runtime could not open the Marshal service: not a draft
			// error, so the Marshal is not told to fix its draft.
			w.marshalDraftRejected(m, runID, provider, "draft import unavailable", err)
			return false
		}
		m.mu.Lock()
		if m.service == nil {
			m.service = service
		}
		if m.runID == "" {
			m.runID = runID
		}
		m.mu.Unlock()
	}
	// Rejections are reported on the watched run: the panel and chat follow
	// that run, and a superseding run ID exists only once the draft is in.
	watchedRunID := runID
	_, snapErr := service.Snapshot(ctx, runID)
	draft, err := service.DraftFromProposal(data, provider)
	superseding := draftSupersedesRun(snapErr)
	if superseding && err == nil {
		target, targetErr := service.PlanDraftTarget(ctx, runID, w.draftGoalID(ctx), draft)
		if targetErr != nil {
			w.marshalDraftRejected(m, watchedRunID, provider, "draft import unavailable", targetErr)
			return false
		}
		superseding = target == app.DraftNewRun
	}
	if superseding {
		runID = fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	}
	packDir, packErr := service.TakePlanPack(runID)
	if err != nil {
		w.marshalDraftRejected(m, watchedRunID, provider, "draft validation failed", err)
		return false
	}
	if packErr != nil {
		w.marshalDraftRejected(m, watchedRunID, provider, "plan pack transfer failed", packErr)
		return false
	}
	ids := make([]string, 0, len(draft.Tasks))
	for _, task := range draft.Tasks {
		ids = append(ids, task.PlanTaskID)
	}
	pack, err := app.ReadPlanPack(packDir, ids)
	if err != nil {
		w.marshalDraftRejected(m, watchedRunID, provider, "plan pack validation failed", err)
		return false
	}
	draft.Pack = &pack
	run, err := w.persistDraft(ctx, m, watchedRunID, func() (marshal.Run, error) {
		return w.persistNativePlanningDraft(ctx, provider, service, runID, draft, marshal.Budget{})
	})
	if err != nil {
		w.marshalDraftRejected(m, watchedRunID, provider, "canonical Process 04 evidence unavailable", err)
		return false
	}
	if superseding {
		w.cancelSupersededTaskLanes(ctx, run.PlanID)
	}
	m.mu.Lock()
	m.runID, m.service, m.provider, m.amended, m.pending = runID, service, provider, false, nil
	m.approvals = nil
	m.mu.Unlock()
	w.clearDraftRejected()
	// The chat binding names the run a restarted workspace recovers. A
	// superseding run left it on the replaced run, which then took the panel
	// and the approval questions after every restart.
	w.tmuxMu.Lock()
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil {
		a.runID = runID
		snapshot := copyAgentLocked(a)
		w.tmuxMu.Unlock()
		if err := w.saveChatBindingForAgent(service.Repository, snapshot); err != nil {
			w.RecordActivity("Marshal chat binding not updated: " + err.Error())
		}
	} else {
		w.tmuxMu.Unlock()
		if saved := loadChatBinding(service.Repository); saved.SessionID != "" {
			saved.RunID = runID
			if err := saveChatBinding(service.Repository, saved); err != nil {
				w.RecordActivity("Marshal chat binding not updated: " + err.Error())
			}
		}
	}
	w.afterDraftImported(ctx, m, service, watchedRunID, runID)
	w.RecordActivity(w.publishImportedPlan(ctx, m, service, runID, provider, run))
	return true
}

func loadChatBinding(root string) chatBinding {
	var binding chatBinding
	if statepath.CheckPath(root, statepath.Path(root, "tmux-chat.json")) != nil {
		return binding
	}
	data, err := os.ReadFile(filepath.Join(root, statepath.DirName, "tmux-chat.json"))
	if err == nil {
		if json.Unmarshal(data, &binding) != nil {
			return chatBinding{}
		}
		if binding.Namespace != statepath.DirName && (statepath.PublicEngine || binding.Namespace != "") {
			return chatBinding{}
		}
		if binding.Project != "" && binding.Project != tmux.ProjectHash(root) {
			return chatBinding{}
		}
	}
	// Keep the run and other providers' conversations, never the old pane.
	delete(binding.Sessions, "opencode")
	if canonicalNeutralProvider(binding.Provider) == "opencode" {
		return chatBinding{RunID: binding.RunID, Sessions: binding.Sessions}
	}
	return binding
}

func (w *Workspace) saveChatBindingForAgent(root string, a *activeTmuxAgent) error {
	if err := saveChatBinding(root, chatBinding{MCPLaunchID: a.mcpLaunchID, Project: tmux.ProjectHash(root), TmuxSession: w.tmuxSession, PaneID: a.paneID, Provider: a.provider, Binary: a.binary, Args: a.args, Env: a.env, CodexHomeID: a.codexHomeID, SessionID: a.sessionID, HistoryPath: a.historyPath, RunID: a.runID, HistoryBaseline: a.historyBaseline, Confinement: a.chatConfinement}); err != nil {
		return err
	}
	return saveAgentRecord(root, w.tmuxSession, a)
}

func (w *Workspace) captureChatConversation(root, id, path string, watch *nativeHistoryWatch) error {
	if id == "" {
		return nil
	}
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	a := w.tmuxActiveWins["marshal-chat"]
	if a == nil || watch != nil && a.chatWatch != watch {
		return nil
	}
	// A restart must not adopt another native session in this project.
	if a.sessionID != "" && a.sessionID != id {
		return nil
	}
	if a.sessionID == id && (path == "" || a.historyPath == path) {
		return nil
	}
	snapshot := copyAgentLocked(a)
	snapshot.sessionID = id
	if path != "" {
		snapshot.historyPath = path
	}
	if err := w.saveChatBindingForAgent(root, snapshot); err != nil {
		return err
	}
	a.sessionID, a.historyPath = snapshot.sessionID, snapshot.historyPath
	return nil
}

// Establish the existing history before launch so another conversation in the
// same directory cannot become this chat's durable resume identity.
func (w *Workspace) prepareChatHistoryWatch(root string, watch *nativeHistoryWatch, savedID string, recovered ...[]string) ([]string, error) {
	baseline := make(map[string]bool)
	if len(recovered) > 0 {
		for _, id := range recovered[0] {
			baseline[id] = true
		}
	}
	previous := watch.consume
	if previous == nil {
		previous = func(importer.SessionTranscript) error { return nil }
	}
	// Own-chat observation is independent of grants. Baseline filenames only;
	// do not decode old conversations to discover the newly launched chat.
	historyAuthorized := watch.authorized
	watch.authorized = nil
	if watch.openCodeRun == nil {
		extension := ".jsonl"
		if watch.antigravity {
			extension = ".db"
		}
		existing := map[string]bool{}
		recovering := len(recovered) > 0 && recovered[0] != nil
		err := filepath.WalkDir(watch.dir, func(path string, entry os.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if !entry.IsDir() && strings.HasSuffix(path, extension) {
				id := strings.TrimSuffix(entry.Name(), extension)
				old := baseline[id] || baseline["file:"+path]
				for previous := range baseline {
					if strings.HasPrefix(entry.Name(), "rollout-") && strings.HasSuffix(entry.Name(), "-"+previous+extension) {
						old = true
					}
				}
				if !recovering || old {
					existing[path] = true
					baseline[id] = true
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		watch.seen = map[string]string{}
		boundPath := ""
		saved := loadChatBinding(root)
		if saved.SessionID == savedID && savedID != "" {
			boundPath = saved.HistoryPath
			if saved.CodexHomeID != "" && boundPath != "" && !filepath.IsAbs(boundPath) {
				boundPath = filepath.Join(watch.dir, boundPath)
			}
		}
		var candidatePath string
		watch.chatFile = func(path string) bool {
			w.tmuxMu.Lock()
			a := w.tmuxActiveWins["marshal-chat"]
			id := savedID
			pathForSession := boundPath
			if a != nil && a.chatWatch == watch && a.sessionID != "" {
				id = a.sessionID
				if a.historyPath != "" {
					pathForSession = a.historyPath
				}
			}
			w.tmuxMu.Unlock()
			if pathForSession != "" {
				if path != pathForSession {
					return false
				}
				candidatePath = path
				return true
			}
			if id != "" && filepath.Base(path) != id+extension && !(strings.HasPrefix(filepath.Base(path), "rollout-") && strings.HasSuffix(path, "-"+id+extension)) {
				return false
			}
			if id == "" && existing[path] {
				return false
			}
			candidatePath = path
			return true
		}
		watch.observeSession = func(tr importer.SessionTranscript) error {
			w.chat.mu.Lock()
			nativeCodex := w.chat.watch == watch && w.chat.provider == "codex" &&
				w.chat.tr != nil && w.chat.tr.SessionID() == tr.SessionID && tr.SessionID != ""
			pathChanged := nativeCodex && w.chat.historyPath != candidatePath
			if nativeCodex {
				w.chat.historyPath = candidatePath
			}
			w.chat.mu.Unlock()
			if nativeCodex {
				if pathChanged {
					w.requestRepaint()
				}
				return nil
			}
			if savedID != "" && tr.SessionID != savedID || savedID == "" && baseline[tr.SessionID] {
				return nil
			}
			return w.captureChatConversation(root, tr.SessionID, candidatePath, watch)
		}
	} else if len(recovered) == 0 || recovered[0] == nil {
		watch.observeSession = func(tr importer.SessionTranscript) error { baseline[tr.SessionID] = true; return nil }
		watch.consume = func(tr importer.SessionTranscript) error { baseline[tr.SessionID] = true; return nil }
		if err := watch.sync(); err != nil {
			return nil, err
		}
	}
	observe := func(tr importer.SessionTranscript) error {
		if savedID != "" && tr.SessionID != savedID || savedID == "" && baseline[tr.SessionID] {
			return nil
		}
		return w.captureChatConversation(root, tr.SessionID, "", watch)
	}
	if watch.observeSession == nil || watch.chatFile == nil {
		watch.observeSession = observe
	}
	watch.consume = func(tr importer.SessionTranscript) error {
		if err := observe(tr); err != nil {
			return err
		}
		w.tmuxMu.Lock()
		active := w.tmuxActiveWins["marshal-chat"]
		bound := active != nil && active.chatWatch == watch && active.sessionID != "" && active.sessionID == tr.SessionID
		activeProvider := ""
		if active != nil {
			activeProvider = active.provider
		}
		w.tmuxMu.Unlock()
		if !bound {
			w.chat.mu.Lock()
			nativeProvider := ""
			if w.chat.watch == watch && w.chat.tr != nil && w.chat.tr.SessionID() == tr.SessionID {
				nativeProvider = w.chat.provider
			}
			w.chat.mu.Unlock()
			if nativeProvider != "" {
				w.noteRequirementsConfirmedInChat(tr)
				w.noteMarshalSaid(tr)
				w.rememberChatTail(root, nativeProvider, tr)
			}
		}
		if bound {
			w.observeAuthenticatedMarshalProposals(tr)
			w.noteMarshalSaid(tr)
			w.noteRequirementsConfirmedInChat(tr)
			w.rememberChatTail(root, activeProvider, tr)
		}
		// Earlier or unbound conversations are never imported by this consumer.
		if bound && (historyAuthorized == nil || historyAuthorized(watch.dir)) {
			return previous(tr)
		}
		return nil
	}
	ids := make([]string, 0, len(baseline))
	for id := range baseline {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}

// busyResuming reports whether err refuses an operation only because a
// resume of the run is already running.
func busyResuming(err error) bool {
	var refusal *marshal.RefusalError
	if !errors.Is(err, errMarshalBusy) || !errors.As(err, &refusal) {
		return false
	}
	b := refusal.Receipt.Blocker
	return b != nil && b.Kind == "resume"
}
