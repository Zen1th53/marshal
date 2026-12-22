package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/nativehistory"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// inferStateFromTitle inspects the pane title for state hints when OSC 7501 is absent.
func inferStateFromTitle(title string) string {
	low := strings.ToLower(title)
	switch {
	case strings.Contains(low, "blocked") || strings.Contains(low, "waiting") || strings.Contains(low, "ask"):
		return "blocked"
	case strings.Contains(low, "done") || strings.Contains(low, "completed") || strings.Contains(low, "success"):
		return "done"
	case strings.Contains(low, "error") || strings.Contains(low, "failed"):
		return "error"
	case strings.Contains(low, "idle"):
		return "idle"
	default:
		return "working"
	}
}

// Launch origin is supplied by the command or dispatch boundary, never inferred
// from the provider or whether a launch changes focus.
type nativeLaunchOrigin = app.NativeLaunchOrigin

const (
	nativeLaunchOperator  = app.NativeLaunchOperator
	nativeLaunchAutomated = app.NativeLaunchAutomated
)

type activeTmuxAgent struct {
	hostOwned       bool
	launchOrigin    nativeLaunchOrigin
	canonicalTaskID string
	executionRunID  string
	id              string // e.g. "codex", "claude", "marshal-chat", "task-01"
	role            string // "worker", "marshal-chat", "task"
	provider        string
	taskID          string
	label           string
	window          string
	windowID        string
	paneID          string
	chatPrompt      chatWait
	chatStartup     chatStartupPhase
	pid             int
	pgid            int
	state           string // "working", "waiting", "done", "failed"
	readOnly        bool
	isJoined        bool
	cancel          context.CancelFunc
	briefingDir     *briefingDir
	doneChan        chan struct{}
	binary          string
	args            []string
	env             []string
	codexHomeID     string
	historyBaseline []string
	chatWatch       *nativeHistoryWatch
	chatConfinement chatConfinement
	sessionID       string
	mcpLaunchID     string
	historyPath     string
	runID           string
	driver          driver.Driver
	handle          *driver.Handle
	supervisor      processgroup.Reference
	cleanupMu       sync.Mutex
	cleaned         bool
	cleaning        bool
}

// Automatic setup uses the same launch pipeline as operator commands, but must
// never select an agent window. Explicit commands use an unmarked context.
type tmuxBackgroundLaunchKey struct{}

func tmuxLaunchInBackground(ctx context.Context) bool {
	background, _ := ctx.Value(tmuxBackgroundLaunchKey{}).(bool)
	return background
}

// Notes InitTmux leaves when tmux integration cannot start.
const (
	tmuxForeignSessionNote = "Marshal is running inside another tmux session, so the chat and worker windows can't open here. Quit (Ctrl+C twice) and run marshal from a terminal that isn't inside tmux."
	tmuxStateRefusedNote   = "Marshal can't use this folder's state directory. Run marshal doctor in a terminal to see why."
)

// InitTmux initializes tmux session and window awareness for the workspace.
func (w *Workspace) InitTmux(root ...string) {
	projectRoot := w.providerRoot()
	if len(root) > 0 && root[0] != "" {
		projectRoot = root[0]
	}
	bin, err := tmux.FindBinary()
	if err != nil {
		return
	}
	if err := statepath.Validate(projectRoot); err != nil {
		w.RecordActivity(tmuxStateRefusedNote)
		return
	}
	session, win, winID, pane := tmux.SessionName(projectRoot), statepath.Name, "", ""
	if tmux.IsInsideTmux() {
		if sess, name, id, err := tmux.CurrentSessionAndWindow(context.Background()); err == nil && sess != "" {
			if !tmux.SessionBelongs(sess, projectRoot) {
				w.RecordActivity(tmuxForeignSessionNote)
				return
			}
			session = sess
			if name != "" {
				win = name
			}
			winID = id
		}
		pane, _ = tmux.CurrentPaneID(context.Background())
		if pane != "" {
			// The Board pane is this project's own, or none: a pane in
			// another session would show another project's Board.
			if s, err := tmux.PaneSession(context.Background(), pane); err == nil && s != "" && s != session {
				pane = ""
			}
		}
	}
	w.tmuxMu.Lock()
	w.tmuxPath, w.tmuxSession, w.tmuxMarshalWin, w.tmuxMarshalWinID, w.tmuxMarshalPaneID = bin, session, win, winID, pane
	if w.tmuxActiveWins == nil {
		w.tmuxActiveWins = make(map[string]*activeTmuxAgent)
	}
	target := w.marshalTarget()
	w.tmuxMu.Unlock()
	if tmux.IsInsideTmux() {
		if w.uiEvents != nil && w.tmuxControl.Load() == nil {
			if c, err := tmux.StartControl(w.workers.context(), session); err == nil {
				w.tmuxControl.Store(c)
			}
		}
		_ = w.bindWorkspaceKeys(context.Background(), pane, projectRoot)
	}
	if w.executionHost != nil {
		w.observeHostTasks()
	}
	w.recoverSurvivingWorkers(projectRoot)
	sweepCodexRules(projectRoot)
	if tmux.IsInsideTmux() {
		_ = tmux.SelectWindow(context.Background(), target)
	}
	w.startPermissionQueue()
	// The Marshal chat starts only after the launch check finished ready (or
	// ready with warnings): the protocol says the Marshal is started only once
	// the doctor passed. afterLaunchCheck runs this once then, immediately if
	// the check is already ready, and never while the project is blocked.
	// A new project's chat also waits for the work-mode choice, so it starts
	// briefed for the mode the owner picks (afterWorkModeChoice).
	w.afterLaunchCheck(func() { w.startChatAfterWorkModeChoice(projectRoot) })
	if err := w.reconcileStartupDock(context.Background()); err != nil {
		w.noteDockError(err)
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

// ensureMarshalDraftWatch starts the draft watcher for a Marshal chat launch
// unless one is already running. Every launch path (automatic start, model
// switch, crash restart, /marshal chat) must import the Marshal's drafts; a
// chat whose drafts nobody imports stalls the whole flow. Without a runtime
// no draft can be imported, so nothing is started.
func (w *Workspace) ensureMarshalDraftWatch(root, provider, runID string) {
	if w.runtime == nil || !w.nativeChatActive() && !w.isTmuxActive() {
		return
	}
	m := w.marshalSession()
	m.mu.Lock()
	running := false
	if m.draftDone != nil {
		select {
		case <-m.draftDone:
		default:
			running = true
		}
	}
	if m.runID != "" {
		runID = m.runID
	}
	m.mu.Unlock()
	if running {
		return
	}
	if runID == "" {
		runID = loadChatBinding(root).RunID
	}
	if runID == "" {
		runID = fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	}
	w.watchMarshalDraft(m, runID, root, provider, "")
}

func resumeArgsForProvider(provider, sessionID string) []string {
	switch provider {
	case "codex":
		if sessionID != "" {
			return []string{"resume", sessionID}
		}
		return nil
	case "claude":
		if sessionID != "" {
			return []string{"--resume", sessionID}
		}
		return nil
	case "opencode":
		if sessionID != "" {
			return []string{"session", "resume", sessionID}
		}
		return nil
	case "antigravity", "agy":
		if sessionID != "" {
			return []string{"--conversation", sessionID}
		}
		return []string{"resume"}
	default:
		if sessionID != "" {
			return []string{"resume", sessionID}
		}
		return []string{"resume"}
	}
}

// isTmuxActive reports whether tmux is available and MARSHAL is connected to it.
func (w *Workspace) isTmuxActive() bool {
	if !tmux.IsInsideTmux() && os.Getenv("MARSHAL_TEST_FORCE_TMUX") != "1" {
		return false
	}
	w.tmuxMu.Lock()
	path := w.tmuxPath
	w.tmuxMu.Unlock()
	if path == "" {
		w.InitTmux("")
		w.tmuxMu.Lock()
		path = w.tmuxPath
		w.tmuxMu.Unlock()
	}
	return path != "" && (tmux.IsInsideTmux() || os.Getenv("MARSHAL_TEST_FORCE_TMUX") == "1")
}

func providerFKey(provider string) string {
	switch provider {
	case "codex":
		return "F7"
	case "claude":
		return "F8"
	case "opencode":
		return "F9"
	case "antigravity", "agy":
		return "F12"
	default:
		return ""
	}
}

// hostRelayCommand is the command a hosting pane runs to show the terminal
// behind socket.
func hostRelayCommand(ctx context.Context, socket string) ([]string, error) {
	relay, err := app.TrustedTerminalRelayBinary()
	if err != nil {
		return nil, err
	}
	argv := []string{relay, "STDIO,raw,echo=0", "UNIX-CONNECT:" + socket}
	if view, ok := ctx.Value(taskRelayViewKey{}).(taskRelayView); ok {
		// A governed task can host more than one process; retain all relay output.
		path := filepath.Join(view.root, statepath.DirName, "evidence", view.id+"-relay-latest.txt")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if _, err := writeRuntimeEvidence(view.root, view.id+"-relay", "", runtimeEvidenceMeta{
				LaunchID: view.id,
				Event:    "relay-bootstrap",
				Source:   "tmux-relay",
			}); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
		argv = taskRelayCommand(relay, socket, view.root, view.id)
	}
	return argv, nil
}

// hostNativeTmuxWindow applies input policy before publishing the terminal.
func (w *Workspace) hostNativeTmuxWindow(ctx context.Context, name, root, socket string, origin nativeLaunchOrigin, paneID ...*string) error {
	argv, err := hostRelayCommand(ctx, socket)
	if err != nil {
		return err
	}
	var target string
	err = tmux.NewOperatorWindow(ctx, w.tmuxSession, name, root, argv, &target)
	if err != nil {
		return err
	}
	if err := tmux.SetWindowOption(ctx, target, "remain-on-exit", "on"); err != nil {
		_ = tmux.KillPane(context.Background(), target)
		return err
	}
	if err := tmux.SetPaneReadOnly(ctx, target, origin.ReadOnly(false)); err != nil {
		_ = tmux.KillPane(context.Background(), target)
		return err
	}
	if len(paneID) > 0 {
		*paneID[0] = target
	}
	return nil
}

// runNativeAgentInTmux launches or switches to a native agent in its dedicated tmux window.
func (w *Workspace) runNativeAgentInTmux(
	ctx context.Context,
	origin nativeLaunchOrigin,
	provider, label, root, binary string,
	args []string,
	briefingEnv []string,
	dir *briefingDir,
	watch *nativeHistoryWatch,
	peers []*nativeHistoryWatch,
	chStream *stream,
	view *inboxView,
	briefingNotes []string,
	isMarshalChat ...bool,
) (string, error) {
	isChat := len(isMarshalChat) > 0 && isMarshalChat[0]
	readOnly := origin.ReadOnly(isChat)

	agentID := provider
	role := "worker"
	winName := tmux.WindowName(provider, root)
	agentLabel := label

	if isChat {
		agentID = "marshal-chat"
		role = "marshal-chat"
		winName = tmux.ChatWindowName(root)
		agentLabel = "Marshal Chat (" + label + ")"
	}

	w.tmuxMu.Lock()
	if w.tmuxActiveWins == nil {
		w.tmuxActiveWins = make(map[string]*activeTmuxAgent)
	}
	existingAgent, exists := w.tmuxActiveWins[agentID]
	existingAgent = copyAgentLocked(existingAgent)
	w.tmuxMu.Unlock()

	winExists := false
	if existingAgent != nil {
		panes, err := tmux.ListPanes(ctx, w.tmuxSession)
		if err != nil {
			return "", err
		}
		for _, p := range panes {
			if p.PaneID == existingAgent.paneID {
				winExists = true
				break
			}
		}
	}
	var operatorArgs []string
	if original, ok := ctx.Value(nativeRequestedArgsKey{}).([]string); ok {
		operatorArgs = original
	}
	if exists && winExists {
		requestedArgs := args
		if original, ok := ctx.Value(nativeRequestedArgsKey{}).([]string); ok {
			requestedArgs = original
		}
		if !isChat && len(requestedArgs) > 0 {
			return "", fmt.Errorf("Nothing was run: %s already has an active native session; arguments %q cannot be applied to it. Exit that session or stop it with Ctrl+X, then retry the command.", agentLabel, requestedArgs)
		}
		if isChat && canonicalNeutralProvider(existingAgent.provider) != canonicalNeutralProvider(provider) {
			runningProvider := existingAgent.provider
			if runningProvider == "" {
				runningProvider = "an unknown provider"
			}
			return "", fmt.Errorf("Marshal chat is still running %s. To switch to %s, run /marshal model %s. The existing chat has been left running.", runningProvider, provider, canonicalNeutralProvider(provider))
		}
		if isChat && existingAgent.state == "mcp-unavailable" {
			return "", errors.New("Marshal chat MCP is unavailable. " + chatMCPRepairInstructions)
		}
		if existingAgent != nil && existingAgent.state == "unavailable" && !shouldSkipAuthPreflight(operatorArgs, args) {
			if err := w.preflightProviderAuth(ctx, provider, binary, briefingEnv); err != nil {
				return "", err
			}
			w.tmuxMu.Lock()
			if current := w.tmuxActiveWins[agentID]; current != nil && current.state == "unavailable" {
				current.state = "working"
			}
			w.tmuxMu.Unlock()
		}
		// Only an operator command switches to a surviving window.
		if !tmuxLaunchInBackground(ctx) {
			if existingAgent != nil && existingAgent.isJoined {
				_ = tmux.SelectPane(ctx, existingAgent.paneID)
			} else {
				_ = tmux.SelectWindow(ctx, existingAgent.paneID)
			}
		}
		if !isChat {
			w.tmuxMu.Lock()
			w.nativeProvider = provider
			w.tmuxMu.Unlock()
		}
		w.updateTmuxStatusLine(ctx)
		return fmt.Sprintf("Switched to active %s session (tmux window %s). The session continues running. Press F11 to return to MARSHAL.", agentLabel, winName), nil
	}
	var home string
	if isChat && canonicalNeutralProvider(provider) == "codex" {
		home = codexHomeFromEnv(root, briefingEnv)
		if home == "" {
			var err error
			home, err = w.plannerCodexHome(ctx, provider, root)
			if err != nil {
				return "", marshalNotStarted(provider, err)
			}
			briefingEnv = plannerCodexEnv(briefingEnv, home)
		}
	}
	if !shouldSkipAuthPreflight(operatorArgs, args) {
		if err := w.preflightProviderAuth(ctx, provider, binary, briefingEnv); err != nil {
			dir.remove()
			return "", err
		}
	}

	running := false
	if !shouldSkipAuthPreflight(operatorArgs, args) {
		dir = w.denyRootToCodex(provider, root, args, briefingEnv, dir)
		defer func() {
			if !running {
				dir.removeCodexRule()
			}
		}()
	}

	// Resume only the conversation bound to this project.
	var binding chatBinding
	var policy marshalChatPolicy
	if isChat {
		saved := loadChatBinding(root)
		policy = w.marshalChatPolicy(ctx)
		sessionID, historyPath := saved.plannerSessionFor(provider, root, home, policy)
		if sessionID != "" {
			// A resumed conversation already carries its history. No launch
			// appends an opening cue; one left by an earlier version's argv
			// is dropped rather than sent as a fresh turn.
			args = append(marshalResumeArgs(provider, sessionID), dropMarshalCue(provider, args)...)
		}
		binding = chatBinding{Provider: provider, Binary: binary, Args: args, Env: briefingEnv, SessionID: sessionID, HistoryPath: historyPath, RunID: saved.RunID, Confinement: chatLaunchConfinement(policy, provider, args)}
		if watch != nil {
			var err error
			binding.HistoryBaseline, err = w.prepareChatHistoryWatch(root, watch, sessionID)
			if err != nil {
				return "", err
			}
		}
		if err := saveChatBinding(root, binding); err != nil {
			return "", err
		}
	}
	// The driver owns native worker execution; tmux hosts its terminal relay.
	var workerHandle *driver.Handle
	var sessionReference processgroup.Reference
	var hostedPane string
	if w.executionHost != nil {
		request := app.NativeWindowRequest{Root: root, Session: w.tmuxSession, ID: agentID, Name: winName, Provider: provider, Binary: binary, Args: args, Env: briefingEnv, Origin: origin}
		if isChat {
			command, err := confineMarshalCommandFor(ctx, provider, root, policy, marshalChatCommand(binary, args))
			if err != nil {
				return "", marshalNotStarted(provider, err)
			}
			request.Command = command
		}
		hosted, err := w.executionHost.NativeTransport().LaunchNativeWindow(ctx, request)
		if err != nil {
			return "", err
		}
		hostedPane, workerHandle, sessionReference = hosted.Pane, hosted.Handle, hosted.Supervisor
	} else if isChat {
		command := marshalChatCommand(binary, args)
		var err error
		command, err = confineMarshalCommandFor(ctx, provider, root, policy, command)
		if err != nil {
			return "", marshalNotStarted(provider, err)
		}
		hostedPane, err = tmux.NewChatWindow(ctx, w.tmuxSession, winName, root, briefingEnv, command)
		if err != nil {
			return "", err
		}
	} else {
		host := func(ctx context.Context, socket string) error {
			return w.hostNativeTmuxWindow(ctx, winName, root, socket, origin, &hostedPane)
		}
		if err := resetAgentOutcome(root, agentID); err != nil {
			return "", err
		}
		var err error
		sessionCtx := workerterminal.WithLifecycle(workerterminal.WithCompletion(workerterminal.WithHost(context.Background(), host), agentCompletion(root, agentID)), func(ref processgroup.Reference) error { sessionReference = ref; return nil })
		workerHandle, err = driver.LaunchSession(workerterminal.WithSize(sessionCtx, tmuxPaneSize(&hostedPane)), provider, binary, root, args, briefingEnv)
		if err != nil {
			return "", fmt.Errorf("launch %s in tmux: %w", agentLabel, err)
		}
	}

	// Hosting guarantees must hold before publishing a managed terminal.
	failHost := func(err error) (string, error) {
		if workerHandle != nil {
			_ = (driver.Native{}).Cancel(workerHandle)
		}
		_ = tmux.KillPane(context.Background(), hostedPane)
		return "", err
	}
	if err := tmux.SetWindowOption(ctx, hostedPane, "remain-on-exit", "on"); err != nil {
		return failHost(err)
	}
	if !isChat {
		if err := tmux.SetPaneReadOnly(ctx, hostedPane, readOnly); err != nil {
			return failHost(err)
		}
	}

	// Discover immutable pane ID and PID
	panes, _ := tmux.ListPanes(ctx, w.tmuxSession)
	paneID := hostedPane
	pid := 0
	pgid := 0
	windowID := ""
	for _, p := range panes {
		if p.PaneID == hostedPane {
			paneID = p.PaneID
			windowID = p.WindowID
			pid = p.PID
			if pid > 0 {
				pidVal, pgidVal, err := tmux.PanePIDAndPGID(ctx, paneID)
				if err == nil {
					pid, pgid = pidVal, pgidVal
				} else {
					pgid = pid
				}
			}
			break
		}
	}

	w.bindWorkspaceKeysBestEffort(ctx, paneID, root)

	// Bind provider's F-key and F11 in tmux (for workers only, not chat)
	if !isChat {
		fkey := providerFKey(provider)
		if fkey != "" {
			_ = tmux.BindWindowKey(ctx, paneID, statepath.Name+"-keys-"+tmux.ProjectHash(root), fkey, "select-window", "-t", paneID)
		}
	}

	// Install the return key and its selection hooks before exposing the window.
	if !tmuxLaunchInBackground(ctx) {
		if err := tmux.SelectWindow(ctx, paneID); err != nil {
			return failHost(err)
		}
	}

	agentCtx, cancel := context.WithCancel(context.Background())
	agent := &activeTmuxAgent{
		id:           agentID,
		role:         role,
		provider:     provider,
		label:        agentLabel,
		window:       winName,
		windowID:     windowID,
		paneID:       paneID,
		pid:          pid,
		pgid:         pgid,
		state:        "working",
		readOnly:     readOnly,
		launchOrigin: origin,
		cancel:       cancel,
		briefingDir:  dir,
		doneChan:     make(chan struct{}),
		binary:       binary,
		args:         args,
		env:          briefingEnv,
		handle:       workerHandle,
		supervisor:   sessionReference,
		driver:       driver.Native{},
	}

	if err := saveAgentRecord(root, w.tmuxSession, agent); err != nil {
		if workerHandle != nil {
			_ = agent.driver.Cancel(workerHandle)
		}
		return "", err
	}
	if isChat {
		agent.chatStartup = chatStartupHolding
		agent.sessionID = binding.SessionID
		agent.historyPath = binding.HistoryPath
		agent.historyBaseline = binding.HistoryBaseline
		agent.chatConfinement = binding.Confinement
		agent.chatWatch = watch
		_ = w.saveChatBindingForAgent(root, agent)
	}
	w.tmuxMu.Lock()
	w.tmuxActiveWins[agentID] = agent
	w.tmuxMu.Unlock()
	running = true
	if isChat {
		w.clearChatFailure()
		w.activateProposalMCP(agent)
	}
	w.tmuxMu.Lock()
	if !isChat {
		w.nativeProvider = provider
	}
	w.tmuxMu.Unlock()
	w.updateTmuxStatusLine(ctx)

	w.monitorAgent(agentCtx, agent, root, dir, watch, peers, chStream, view)

	msg := fmt.Sprintf("Opened native %s in tmux window %s (view-only mode). Press F11 to return to MARSHAL. Use /takeover to enable typing.", agentLabel, winName)
	if !readOnly {
		msg = fmt.Sprintf("Opened native %s in tmux window %s. Press F11 to return to MARSHAL.", agentLabel, winName)
	}
	return msg, nil
}

func (w *Workspace) monitorAgent(
	agentCtx context.Context,
	agent *activeTmuxAgent,
	root string,
	dir *briefingDir,
	watch *nativeHistoryWatch,
	peers []*nativeHistoryWatch,
	chStream *stream,
	view *inboxView,
) {
	if !w.workers.start(agentCtx, &w.tmuxMonitors, func(agentCtx context.Context) {
		defer close(agent.doneChan)
		if agent.role == "marshal-chat" {
			// A chat that ended for good leaves the dock.
			defer w.kickDock()
		}
		agentCtx = w.tmuxControl.Load().Context(agentCtx)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		authReported := false
		var crashes chatCrashLoop
		launchedAt := time.Now()
		// A worker's OSC 7501 reports reach MARSHAL only through the pane's
		// raw output (capture-pane drops them), so the pane is tapped for as
		// long as it is monitored. The Marshal chat reports to no lane.
		if agent.role != "marshal-chat" {
			w.tmuxMu.Lock()
			pane := agent.paneID
			w.tmuxMu.Unlock()
			if pane != "" {
				defer w.tapPane(agentCtx, pane)()
			}
		}
		// The title heuristic is read every few ticks: it runs a tmux
		// command, and a monitor runs per agent window.
		laneTicks := 0
		trustMoves := 0
		var titleHeld, lastPublished time.Time
		var previous liveStatus
		var lastVisible, lastFrame string
		var proposals boardChanges
		var proposalAt time.Time
		var lastPane string
		var chatBusy bool
		for {
			select {
			case <-agentCtx.Done():
				return
			case <-ticker.C:
				w.tmuxMu.Lock()
				snapshot := copyAgentLocked(agent)
				w.tmuxMu.Unlock()
				if snapshot.role == "marshal-chat" {
					watch = snapshot.chatWatch
					if lastPane != snapshot.paneID {
						lastPane = snapshot.paneID
						lastFrame, lastVisible = "", ""
						titleHeld = time.Time{}
					}
				}
				// Poll syncs
				if snapshot.role == "marshal-chat" {
					// The chat's title is Marshal's whether or not the dock
					// ever runs for it: the provider's OSC or APC strings
					// (Claude Code's kitty graphics query) never name it.
					if time.Since(titleHeld) >= chatTitleEvery {
						titleHeld = time.Now()
						_ = w.holdMarshalChatTitle(agentCtx, snapshot, w.monitorDockStrip())
					}
					// An unsent paste of ours (or of the Board before a
					// restart) is submitted even when nothing is queued.
					_, pasted := ownPasteFor(snapshot.paneID)
					if snapshot.paneID != "" && (pasted || lastFrame == "") && w.leftoverRunning.CompareAndSwap(false, true) {
						go func(pane string) {
							defer w.leftoverRunning.Store(false)
							w.submitOwnLeftover(agentCtx, pane, false)
						}(snapshot.paneID)
					}
					var modified time.Time
					if info, err := os.Lstat(filepath.Join(root, statepath.DirName, "proposals")); err == nil {
						modified = info.ModTime()
					}
					if proposals.changed(agentCtx, w.store) || modified != proposalAt {
						proposalAt = modified
						w.observeMarshalProposalFiles(root)
					}
					// Steps the Marshal's MCP child logged for the tools it
					// serves itself reach the Board's steps pane here.
					if w.stepsLog().refresh() {
						w.guard.activity.Store(true)
						w.requestRepaint()
					}
					// A published draft must never wait for a relaunch: if no
					// watcher is importing it, start one (a no-op while running).
					if marshalDraftReady(root) {
						w.ensureMarshalDraftWatch(root, snapshot.provider, snapshot.runID)
					}
				}
				if watch != nil && capturesLive(snapshot.provider) {
					if ran, _ := watch.syncLive(agentCtx, snapshot.historyPath); ran && snapshot.role == "marshal-chat" {
						w.requestRepaint()
					}
				}
				for _, pw := range peers {
					_, _ = pw.syncLive(agentCtx, "")
				}
				if chStream != nil && view != nil {
					_ = refreshInboxView(root, view, chStream)
				}
				if view != nil {
					status := liveStatus{Delivered: view.Count()}
					laneTicks++
					if st, ok := w.paneStatusOf(snapshot.paneID); ok && snapshot.paneID != "" {
						// The worker's own report wins over the title.
						status.State, status.LastAction = st.State, st.laneLast()
					} else if snapshot.paneID != "" && snapshot.role != "marshal-chat" && laneTicks%5 == 1 {
						// The Marshal chat's title is Marshal's own strip
						// (holdChatPaneTitle), not the provider's state.
						if status.State == "" {
							if title, err := tmux.GetPaneTitle(agentCtx, snapshot.paneID); err == nil && title != "" {
								status.LastAction = title
								status.State = inferStateFromTitle(title)
							}
						}
					}
					if status != previous || time.Since(lastPublished) >= 30*time.Second {
						previous, lastPublished = status, time.Now()
						status.LastSync = lastPublished.UTC()
						_ = writeLiveStatus(root, snapshot.provider, status)
					}
				}

				// Check whether pane is dead
				dead, exitCode, err := tmux.PaneDeadStatus(agentCtx, snapshot.paneID)
				// A clean exit of a pane that still exists is the operator
				// leaving the Marshal chat (e.g. /exit); a crash restarts it.
				closedByOperator := err == nil && dead && exitCode == 0
				if err != nil {
					// Resolve absence by immutable identity, including renamed windows.
					panes, listErr := tmux.ListPanes(agentCtx, w.tmuxSession)
					missing := listErr == nil
					for _, p := range panes {
						if p.PaneID == snapshot.paneID {
							missing = false
							break
						}
					}
					if missing && snapshot.role != "marshal-chat" {
						if err := w.retainAndCloseAgent(agentCtx, agent, root, "closed externally"); err != nil {
							w.RecordActivity(err.Error())
							continue
						}
						if dir != nil {
							dir.remove()
						}
						w.updateTmuxStatusLine(context.Background())
						return
					}
					if missing {
						dead = true
					}
				}

				if snapshot.handle != nil {
					select {
					case <-snapshot.handle.Done():
						dead = true
						record, _, _ := snapshot.handle.Outcome()
						exitCode = record.ExitCode
					default:
						dead = false
					}
				}
				if snapshot.handle == nil && snapshot.role != "marshal-chat" {
					if data, readErr := os.ReadFile(agentOutcomePath(root, snapshot.id)); readErr == nil && json.Unmarshal(data, &exitCode) == nil {
						dead = true
					} else if snapshot.supervisor.PID > 0 {
						// A relay exit cannot certify worker success. If the pinned
						// supervisor vanished without a result, retain an unknown failure.
						alive, identityErr := processgroup.RunningReference(snapshot.supervisor)
						// Completion publishes the outcome before closing the relay.
						// A reaped supervisor alone does not mean publication failed.
						dead = dead && identityErr == nil && !alive
						exitCode = -1
					}
				}
				if dead {
					if snapshot.role == "marshal-chat" {
						lastFrame, lastVisible, lastPane = "", "", ""
						chatBusy = false
						w.tmuxMu.Lock()
						agent.state = "restarting"
						startup := agent.chatStartup
						agent.chatStartup = chatStartupDone
						w.tmuxMu.Unlock()
						if startup != chatStartupDone {
							w.RecordActivity(chatStartupDropped)
						}
						w.requestRepaint()
						_ = w.holdMarshalChatTitle(agentCtx, snapshot, w.dockStripNow())
					}
					// Final sync
					if watch != nil {
						_ = watch.sync()
					}
					for _, pw := range peers {
						_ = pw.sync()
					}
					if isAuthLoginSubcommand(snapshot.args) && exitCode == 0 {
						w.providerSignInCompleted(snapshot.provider)
					}

					authExit := authReported
					if !authExit && !closedByOperator && exitCode != 0 && time.Since(launchedAt) <= cliAuthExitWindow && !shouldSkipAuthPreflight(nil, snapshot.args) {
						// The CLI's own failure to start or sign in: a non-zero
						// exit soon after launch, with its own error output.
						if snapshot.handle != nil {
							_, authExit = cliLaunchAuthFailure(agentCtx, snapshot.provider, snapshot.binary, snapshot.env, snapshot.handle)
						}
						if !authExit && snapshot.paneID != "" {
							if paneText, capErr := tmux.CapturePane(agentCtx, snapshot.paneID); capErr == nil && confirmedChatAuthFailure(agentCtx, snapshot.provider, snapshot.binary, snapshot.env, paneText) {
								authExit = true
							}
						}
					}

					if snapshot.role == "marshal-chat" {
						if agentCtx.Err() != nil {
							return
						}
						// Drain the old group before retirement or recovery can
						// discard its identity. This includes a reaped leader.
						if err := w.stopTmuxChatGroup(agentCtx, snapshot); err != nil {
							if agentCtx.Err() != nil {
								return
							}
							w.logTUIError("stop exited Marshal chat group", err)
							continue
						}
						w.tmuxMu.Lock()
						if agent.pid == snapshot.pid && agent.pgid == snapshot.pgid {
							agent.pgid = 0
						}
						w.tmuxMu.Unlock()
						w.returnFromExitedAgent(agentCtx, snapshot)
						if closedByOperator {
							if err := w.retainAndCloseAgent(agentCtx, agent, root, "closed by operator"); err != nil {
								w.RecordActivity(err.Error())
								continue
							}
							w.RecordActivity(marshalChatClosedMessage(root, w.manualPlanningVisible()))
							// The Board must not go on as if a chat existed: one
							// line says it ended and how to start it again, until
							// a chat starts (clearChatFailure).
							w.setChatEnded()
							w.updateTmuxStatusLine(context.Background())
							return
						}
						if snapshot.state == "mcp-unavailable" {
							if err := w.retainAndCloseAgent(agentCtx, agent, root, "failed"); err != nil {
								w.RecordActivity(err.Error())
								continue
							}
							w.chatMCPRecoveryFailed(root, errors.New("the unrecovered chat exited"))
							return
						}
						reason := marshalPaneFailure(agentCtx, snapshot.paneID, snapshot.provider, exitCode)
						if authExit {
							if err := w.retainAndCloseAgent(agentCtx, agent, root, "failed"); err != nil {
								w.RecordActivity(err.Error())
								continue
							}
							if dir != nil {
								dir.remove()
							}
							w.markProviderAuthUnavailable(snapshot.provider, providerNotSignedInMessage(snapshot.provider))
							w.setChatFailure(reason)
							w.updateTmuxStatusLine(context.Background())
							return
						}
						delay, retry := crashes.exited(time.Since(launchedAt))
						if retry {
							select {
							case <-time.After(delay):
							case <-agentCtx.Done():
								return
							}
							err := w.restartMarshalChat(agentCtx, agent, root)
							if err == nil {
								launchedAt = time.Now()
								w.updateTmuxStatusLine(context.Background())
								continue
							}
							if agentCtx.Err() != nil {
								return
							}
							reason += ". Restart failed: " + err.Error()
						}
						w.tmuxMu.Lock()
						agent.state = "failed"
						w.tmuxMu.Unlock()
						w.revokeProposalMCP(agent)
						w.tmuxMu.Lock()
						failedAgent, session := copyAgentLocked(agent), w.tmuxSession
						w.tmuxMu.Unlock()
						if err := saveAgentRecord(root, session, failedAgent); err != nil {
							w.RecordActivity(err.Error())
						}
						w.setChatFailure(reason)
						_ = w.holdMarshalChatTitle(agentCtx, snapshot, w.dockStripNow())
						w.updateTmuxStatusLine(context.Background())
						return
					}

					w.returnFromExitedAgent(agentCtx, snapshot)

					state := "done"
					if exitCode != 0 {
						state = "failed"
					}
					if snapshot.runID != "" {
						alertMsg := snapshot.label + " worker " + state + "."
						if authExit {
							alertMsg = providerNotSignedInMessage(snapshot.provider)
						}
						if err := w.deliverEgressAlert(app.EgressAlert{RunID: snapshot.runID, ParentRunID: snapshot.runID, TaskID: snapshot.taskID, Worker: snapshot.provider, Kind: "worker " + state, State: state, Message: alertMsg}); err != nil {
							w.RecordActivity(err.Error())
						}
					}
					if err := w.retainAndCloseAgent(context.Background(), agent, root, state); err != nil {
						w.RecordActivity(err.Error())
						continue
					}
					if dir != nil {
						dir.remove()
					}
					if authExit {
						w.markProviderAuthUnavailable(snapshot.provider, providerNotSignedInMessage(snapshot.provider))
					} else {
						w.RecordActivity(fmt.Sprintf("%s session ended (exit %d). Output saved to evidence.", snapshot.label, exitCode))
					}
					w.updateTmuxStatusLine(context.Background())
					return
				}

				// The provider's first screen may be its folder-trust
				// prompt: its highlight must not sit on the choice that
				// exits (default edition). It is looked for in the frame
				// this tick captures anyway, so the look adds no tmux
				// command to a monitor that runs per agent window.
				trustDue := snapshot.role != "marshal-chat" && trustMoves == 0 && time.Since(launchedAt) < trustWindow && snapshot.paneID != ""
				if snapshot.paneID != "" && (snapshot.role == "marshal-chat" || !shouldSkipAuthPreflight(nil, snapshot.args)) {
					capture := tmux.CaptureVisiblePane
					if snapshot.role == "marshal-chat" {
						// The same one capture, styled: it also tells the Board
						// whether the chat has a dialog or a clear input box.
						capture = func(ctx context.Context, _ string) (string, error) {
							return w.captureChatStartup(ctx, agent, &lastFrame)
						}
					}
					if visible, capErr := capture(agentCtx, snapshot.paneID); capErr == nil {
						if visible == lastVisible && !trustDue {
							continue
						}
						lastVisible = visible
						if snapshot.role == "marshal-chat" {
							busy := chatBusyNearPrompt(visible)
							if busy || chatBusy {
								w.guard.activity.Store(true)
							}
							chatBusy = busy
							visible = StripANSI(visible)
						}
						if trustDue && moveTrustHighlightIn(agentCtx, snapshot.paneID, visible) {
							trustMoves++
						}
						if statusConfirmedAuthFailure(agentCtx, snapshot.provider, snapshot.binary, snapshot.env, visible) {
							if !authReported {
								authReported = true
								w.tmuxMu.Lock()
								if agent.state != "unavailable" {
									agent.state = "unavailable"
								}
								w.tmuxMu.Unlock()
								w.markProviderAuthUnavailable(snapshot.provider, providerNotSignedInMessage(snapshot.provider))
							}
						} else if authReported {
							authReported = false
							w.tmuxMu.Lock()
							if agent.state == "unavailable" {
								agent.state = "working"
							}
							w.tmuxMu.Unlock()
							w.clearProviderAuthUnavailable(snapshot.provider)
						}
					}
				} else if trustDue && moveTrustHighlight(agentCtx, snapshot.paneID) {
					// A window whose screen is not captured above (a
					// provider's own login or help) is captured for the look.
					trustMoves++
				}

			}
		}
	}) {
		close(agent.doneChan)
	}
}

func marshalPaneFailure(ctx context.Context, pane, provider string, exitCode int) string {
	paneText, _ := tmux.CapturePaneJoined(ctx, pane)
	return chatExitReason(provider, StripANSI(paneText), exitCode)
}

// chatExitReason says why a chat ended, from the last line its CLI wrote.
func chatExitReason(provider, paneText string, exitCode int) string {
	reason := fmt.Sprintf("Marshal chat failed (exit %d)", exitCode)
	if line := chattransport.LastDiagnosticLine(paneText); line != "" {
		if refusal := app.EngineBoundaryRefusal(provider, line, ""); refusal != "" {
			return "The Marshal chat could not start: " + refusal
		}
		reason += ": " + line
	}
	return reason
}

// Evaluate focus in tmux itself so navigation cannot race a query followed by
// an unconditional select. A failed/missing target never steals focus.
func (w *Workspace) returnFromExitedAgent(ctx context.Context, agent *activeTmuxAgent) {
	if agent.role != "marshal-chat" && agent.launchOrigin != nativeLaunchOperator {
		return
	}
	w.tmuxMu.Lock()
	session, control := w.tmuxSession, w.tmuxMarshalWinID
	if control == "" {
		control = w.tmuxMarshalWin
	}
	w.tmuxMu.Unlock()
	if session == "" || control == "" || agent.windowID == "" || agent.windowID == control {
		return
	}
	_, _ = tmux.RunCommand(ctx, "if-shell", "-t", tmux.SessionWindow(session, agent.windowID), "-F", "#{window_active}", fmt.Sprintf("select-window -t %q", tmux.SessionWindow(session, control)))
}

// RecordActivity records activity into workspace state and triggers a redraw if interactive.
//
// It is the background channel: on the Board the message becomes one
// Activity line (the whole text a click away) and never opens the ANSWER
// overlay or replaces the footer, which answer only what the operator did.
func (w *Workspace) RecordActivity(msg string) {
	msg = stripMarkdownEmphasis(hideMarshalProtocol(providerDiagnostic(msg, nil)))
	// Consecutive reroutes of the same provider pair within a minute collapse
	// into one line ("… I moved 2 tasks to …"); the newest entry is replaced
	// in place (board_quota.go).
	if collapsed, prev, ok := w.collapseReroute(msg); ok {
		w.mu.Lock()
		if w.state.LastOutput != "" && strings.HasSuffix(w.state.LastOutput, prev) {
			w.state.LastOutput = strings.TrimSuffix(w.state.LastOutput, prev) + collapsed
		}
		w.mu.Unlock()
		w.requestRepaint()
		return
	}
	msg = ownerWords(msg)
	w.addNote(msg, false)
	w.mu.Lock()
	if w.state.LastOutput != "" {
		w.state.LastOutput += "\n" + msg
	} else {
		w.state.LastOutput = msg
	}
	w.state.LastOutput = activityTail(w.state.LastOutput)
	w.mu.Unlock()
	w.requestRepaint()
}

// updateTmuxStatusLine updates the tmux status bar with the states of all active agents.
func (w *Workspace) updateTmuxStatusLine(ctx context.Context) {
	// Serialize before taking the snapshot: an older projection must not
	// finish after a newer one. Status reads never initialize another chat.
	w.tmuxStatusDirty.Store(true)
	if !w.tmuxStatusBusy.CompareAndSwap(false, true) {
		return
	}

	for {
		w.tmuxStatusDirty.Store(false)
		w.tmuxMu.Lock()
		if w.tmuxPath == "" || w.tmuxSession == "" {
			w.tmuxMu.Unlock()
			w.tmuxStatusBusy.Store(false)
			return
		}
		var parts []string
		for _, agent := range w.tmuxActiveWins {
			if agent.role == "marshal-chat" {
				continue
			}
			parts = append(parts, fmt.Sprintf("%s: %s", agent.label, agent.state))
		}
		for _, state := range w.tmuxAlerts {
			parts = append(parts, state)
		}
		sort.Strings(parts)
		target := w.marshalTarget()
		w.tmuxMu.Unlock()

		statusText := ""
		if len(parts) > 0 {
			statusText = fmt.Sprintf(" [%s] ", strings.Join(parts, " | "))
		}
		_ = tmux.SetWindowStatus(ctx, target, RedactContent(statusText, nil))
		if ctx.Err() != nil {
			w.tmuxStatusBusy.Store(false)
			return
		}
		if !w.tmuxStatusDirty.Load() {
			w.tmuxStatusBusy.Store(false)
			if !w.tmuxStatusDirty.Load() || !w.tmuxStatusBusy.CompareAndSwap(false, true) {
				return
			}
		}
	}
}

// reportActiveTmuxSessions prints still-running agent sessions when MARSHAL exits.
func (w *Workspace) reportActiveTmuxSessions() {
	if !w.isTmuxActive() {
		return
	}
	w.tmuxMu.Lock()
	var agents []*activeTmuxAgent
	for _, a := range w.tmuxActiveWins {
		agents = append(agents, copyAgentLocked(a))
	}
	session := w.tmuxSession
	w.tmuxMu.Unlock()
	if len(agents) == 0 {
		return
	}
	fmt.Fprintln(w.out, "\nActive native agent sessions still running in tmux:")
	for _, agent := range agents {
		fmt.Fprintf(w.out, "  • %s (window: %s)\n", agent.label, agent.window)
	}
	fmt.Fprintf(w.out, "Re-attach to this layout anytime with: tmux attach-session -t %s\n", session)
	fmt.Fprintln(w.out, "Ending an agent session remains an explicit action.")
}

// endOwnedSession ends the tmux session MARSHAL created for this project
// when the workspace quits. The Marshal chat and every worker view are closed,
// and the Board's own pane is set to close with this process, so the session
// ends with it and the operator's terminal returns to the shell instead of
// showing the next window of a session nobody drives any more. A session
// MARSHAL did not create is never touched. Detaching never reaches here: the
// workspace goes on running. The caller has stopped every worker and monitor,
// so no pane closed here is mistaken for a worker that died.
func (w *Workspace) endOwnedSession() {
	if !w.isTmuxActive() {
		return
	}
	w.tmuxMu.Lock()
	session, board := w.tmuxSession, w.tmuxMarshalPaneID
	w.tmuxMu.Unlock()
	if session == "" || !isPaneID(board) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), dockWait)
	defer cancel()
	if !tmux.SessionOwned(ctx, session) {
		return
	}
	panes, err := tmux.ListPanes(ctx, "="+session+":")
	if err != nil || !slices.ContainsFunc(panes, func(p tmux.PaneInfo) bool { return p.PaneID == board }) {
		return
	}
	// A pane option outranks a remain-on-exit the operator's tmux
	// configuration sets for the window or globally.
	if err := tmux.SetPaneOption(ctx, board, "remain-on-exit", "off"); err != nil {
		w.RecordActivity("MARSHAL session left open: " + err.Error())
		return
	}
	for _, p := range panes {
		if p.PaneID != board {
			_ = tmux.KillPane(ctx, p.PaneID)
		}
	}
	w.tmuxMu.Lock()
	clear(w.tmuxActiveWins)
	w.tmuxMu.Unlock()
}

// StopAllWorkers terminates all worker agent windows and process groups while keeping MARSHAL intact.
// Decision 9: One key stops all workers but never the Marshal (and never the Marshal planning chat).
func (w *Workspace) StopAllWorkers(ctx context.Context) string {
	w.cancelGovernedDispatches()
	w.governedDispatchWG.Wait()
	if !w.isTmuxActive() {
		return "No active tmux session."
	}
	w.tmuxMu.Lock()
	if len(w.tmuxActiveWins) == 0 {
		w.tmuxMu.Unlock()
		return "No active worker sessions to stop."
	}

	var targets []*activeTmuxAgent
	for _, agent := range w.tmuxActiveWins {
		if agent.role != "marshal-chat" {
			targets = append(targets, agent)
		}
	}
	w.tmuxMu.Unlock()

	var stopped []string
	root := w.workDir
	if w.runtime != nil && w.runtime.ProjectRoot() != "" {
		root = w.runtime.ProjectRoot()
	}

	var failures []string
	for _, agent := range targets {
		if err := w.stopAgent(agent); err != nil {
			failures = append(failures, agent.label+": "+err.Error())
			continue
		}
		if err := w.retainAndCloseAgent(ctx, agent, root, "stopped by operator"); err != nil {
			failures = append(failures, err.Error())
			continue
		}
		if agent.cancel != nil {
			agent.cancel()
		}
		if agent.doneChan != nil {
			select {
			case <-agent.doneChan:
			case <-ctx.Done():
				return "Worker stop cancelled while waiting for monitor: " + ctx.Err().Error()
			}
		}
		if agent.briefingDir != nil {
			agent.briefingDir.remove()
		}
		stopped = append(stopped, agent.label)
	}
	if len(failures) > 0 {
		return "Worker stop/evidence failures; terminals retained: " + strings.Join(failures, "; ")
	}

	// Update status line
	w.updateTmuxStatusLine(ctx)

	if len(stopped) == 0 {
		return "No active worker sessions to stop. MARSHAL remains active."
	}
	return fmt.Sprintf("Stopped all worker sessions (%s). MARSHAL remains active.", strings.Join(stopped, ", "))
}

func (w *Workspace) activeWorkerAgentLocked() *activeTmuxAgent {
	if w.nativeProvider != "" {
		if a, ok := w.tmuxActiveWins[w.nativeProvider]; ok && a.role != "marshal-chat" {
			return a
		}
	}
	for _, a := range w.tmuxActiveWins {
		if a.role != "marshal-chat" {
			return a
		}
	}
	return nil
}

// handleViewCommand implements the /view command family.
func (w *Workspace) handleViewCommand(ctx context.Context, args []string) (string, error) {
	// The Board and the classic screen are this terminal's own views and
	// need no tmux; nor does the native chat.
	if len(args) >= 1 && strings.EqualFold(args[0], "chat") {
		return w.handleViewChat(ctx, args[1:])
	}
	if len(args) == 1 {
		switch view := strings.ToLower(args[0]); view {
		case "console", "board", "classic":
			return w.selectTerminalView(ctx, view)
		}
	}
	if !w.isTmuxActive() {
		return "View commands require MARSHAL to run inside tmux.", nil
	}
	if len(args) == 0 {
		return "Usage: /view [board | classic | console | chat [native|tmux] | focus | side-by-side | worker | show <agent> | hide | follow | readonly | takeover]", nil
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "focus", "marshal":
		// Break any joined panes back out into their windows so only Marshal is visible
		joined := w.joinedWorkers()
		w.tmuxMu.Lock()
		mWin := w.marshalTarget()
		mPane := w.tmuxMarshalPaneID
		w.tmuxMu.Unlock()
		if err := w.breakJoinedPanes(ctx, joined); err != nil {
			return "", err
		}

		_ = tmux.SelectWindow(ctx, mWin)
		if mPane != "" {
			_ = tmux.SelectPane(ctx, mPane)
		}
		return "View: showing only MARSHAL (focus).", nil

	case "side-by-side", "split":
		w.tmuxMu.Lock()
		active := copyAgentLocked(w.activeWorkerAgentLocked())
		w.tmuxMu.Unlock()
		if active == nil {
			return "No active worker session to show side-by-side.", nil
		}
		target := w.marshalTarget()
		if err := tmux.JoinPane(ctx, active.paneID, target, true); err != nil {
			return "", fmt.Errorf("show side-by-side: %w", err)
		}
		w.tmuxMu.Lock()
		if current := w.tmuxActiveWins[active.id]; current != nil {
			current.isJoined = true
		}
		w.tmuxMu.Unlock()
		return fmt.Sprintf("View: showing MARSHAL and %s side-by-side.", active.label), nil

	case "worker", "active":
		w.tmuxMu.Lock()
		active := copyAgentLocked(w.activeWorkerAgentLocked())
		w.tmuxMu.Unlock()
		if active == nil {
			return "No active worker session.", nil
		}
		if active.isJoined {
			if err := tmux.SelectPane(ctx, active.paneID); err != nil {
				return "", err
			}
		} else {
			if err := tmux.SelectWindow(ctx, active.paneID); err != nil {
				return "", err
			}
		}
		return fmt.Sprintf("View: showing active worker %s. Press F11 to return to MARSHAL.", active.label), nil

	case "show":
		if len(args) < 2 {
			return "Usage: /view show <agent>  (e.g. codex, claude, opencode, agy, chat, marshal)", nil
		}
		targetAgent := strings.ToLower(args[1])
		switch targetAgent {
		case "marshal":
			_ = tmux.SelectWindow(ctx, w.marshalTarget())
			return "View: showing MARSHAL.", nil
		case "chat":
			w.tmuxMu.Lock()
			chatAgent, exists := w.tmuxActiveWins["marshal-chat"]
			chatAgent = copyAgentLocked(chatAgent)
			w.tmuxMu.Unlock()
			if exists && w.dockedChat() == chatAgent.paneID {
				_ = tmux.SelectPane(ctx, chatAgent.paneID)
				return "View: Marshal Chat focused beside the Board. Press F11 to return to the Board.", nil
			}
			if exists {
				_ = tmux.SelectWindow(ctx, chatAgent.paneID)
				return "View: showing Marshal Chat. Press F11 to return to MARSHAL.", nil
			}
			return "No active Marshal Chat session.", nil
		case "codex", "claude", "opencode", "agy", "antigravity":
			norm := targetAgent
			if norm == "agy" {
				norm = "antigravity"
			}
			w.tmuxMu.Lock()
			agent, exists := w.tmuxActiveWins[norm]
			if exists {
				w.nativeProvider = agent.provider
			}
			agent = copyAgentLocked(agent)
			w.tmuxMu.Unlock()
			if exists {
				if agent.isJoined {
					_ = tmux.SelectPane(ctx, agent.paneID)
				} else {
					_ = tmux.SelectWindow(ctx, agent.paneID)
				}
				return fmt.Sprintf("View: showing %s. Press F11 to return to MARSHAL.", agent.label), nil
			}
			cmd := "/" + targetAgent
			resp, err := w.cmd.Handle(ctx, cmd)
			if err != nil {
				return "", err
			}
			return resp, nil
		default:
			return fmt.Sprintf("Unknown agent %q. Available: codex, claude, opencode, agy, chat, marshal", targetAgent), nil
		}

	case "hide", "others":
		joined := w.joinedWorkers()
		w.tmuxMu.Lock()
		mWin := w.marshalTarget()
		w.tmuxMu.Unlock()
		if err := w.breakJoinedPanes(ctx, joined); err != nil {
			return "", err
		}
		_ = tmux.SelectWindow(ctx, mWin)
		return "View: hidden other panes, MARSHAL focused.", nil

	case "follow", "follow-active":
		w.tmuxMu.Lock()
		w.tmuxFollowActive = !w.tmuxFollowActive
		state := w.tmuxFollowActive
		w.tmuxMu.Unlock()
		return fmt.Sprintf("View: follow-active is now %v.", state), nil

	case "readonly", "view-only":
		w.tmuxMu.Lock()
		active := copyAgentLocked(w.activeWorkerAgentLocked())
		w.tmuxMu.Unlock()
		if active == nil {
			return "No active worker session.", nil
		}
		if err := tmux.SetPaneReadOnly(ctx, active.paneID, true); err != nil {
			return "", err
		}
		w.tmuxMu.Lock()
		if current := w.tmuxActiveWins[active.id]; current != nil {
			current.readOnly = true
		}
		w.tmuxMu.Unlock()
		return fmt.Sprintf("View: %s pane set to view-only.", active.label), nil

	case "takeover":
		return w.handleTakeoverCommand(ctx)

	default:
		return "Usage: /view [board | classic | console | chat [native|tmux] | focus | side-by-side | worker | show <agent> | hide | follow | readonly | takeover]", nil
	}
}

// handleTakeoverCommand enables input in the active worker pane.
func (w *Workspace) handleTakeoverCommand(ctx context.Context, args ...string) (string, error) {
	if !w.isTmuxActive() {
		return "Takeover requires MARSHAL to run inside tmux.", nil
	}
	// Reject missing identities before issuing even a read-only tmux query.
	w.tmuxMu.Lock()
	hasTarget := false
	for _, a := range w.tmuxActiveWins {
		if a.role != "marshal-chat" && a.launchOrigin != nativeLaunchOperator && strings.TrimSpace(a.paneID) != "" && (len(args) == 0 || a.id == args[0]) {
			hasTarget = true
			break
		}
	}
	w.tmuxMu.Unlock()
	if !hasTarget {
		return "", errors.New("select a worker pane or use /takeover <agent>; worker must have a pane target")
	}
	selected, _ := tmux.RunCommand(ctx, "display-message", "-p", "-t", tmux.ExactSession(w.tmuxSession)+":", "#{pane_id}")
	w.tmuxMu.Lock()
	var active *activeTmuxAgent
	var candidates []*activeTmuxAgent
	for _, a := range w.tmuxActiveWins {
		if a.role == "marshal-chat" || a.launchOrigin == nativeLaunchOperator {
			continue
		}
		if len(args) > 0 {
			if a.id == args[0] {
				active = copyAgentLocked(a)
			}
		} else if a.paneID == strings.TrimSpace(string(selected)) {
			active = copyAgentLocked(a)
		}
		if a.readOnly {
			candidates = append(candidates, a)
		}
	}
	if len(args) == 0 && active == nil && len(candidates) == 1 {
		active = copyAgentLocked(candidates[0])
	}
	w.tmuxMu.Unlock()
	if active == nil {
		return "", errors.New("select a worker pane or use /takeover <agent>")
	}
	if strings.TrimSpace(active.paneID) == "" {
		return "", errors.New("worker has no pane target")
	}
	// Copy mode consumes input even when pane_input_off is clear.
	if _, err := tmux.RunCommand(ctx, "if-shell", "-F", "-t", active.paneID, "#{pane_in_mode}", "send-keys -X -t "+active.paneID+" cancel"); err != nil {
		return "", err
	}
	if err := tmux.SetPaneReadOnly(ctx, active.paneID, false); err != nil {
		return "", err
	}
	var err error
	if active.isJoined {
		err = tmux.SelectPane(ctx, active.paneID)
	} else {
		err = tmux.SelectWindow(ctx, active.paneID)
	}
	if err != nil {
		return "", err
	}
	// Selection hooks are not an input-readiness barrier: select-pane skips
	// its hook when this pane is already active. Restore each attached
	// client's table explicitly, and wait for those commands to complete.
	clients, err := tmux.RunCommand(ctx, w.tmuxControl.Load().ClientsFilter([]string{"list-clients", "-t", tmux.ExactSession(w.tmuxSession), "-F", "#{client_name}"})...)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(string(clients)) != "" {
		table, err := tmux.RunCommand(ctx, "display-message", "-p", "-t", active.paneID, "#{@marshal_key_table}")
		if err != nil {
			return "", err
		}
		for _, client := range strings.Split(strings.TrimSpace(string(clients)), "\n") {
			if _, err := tmux.RunCommand(ctx, "switch-client", "-c", client, "-T", strings.TrimSpace(string(table))); err != nil {
				return "", err
			}
		}
	}
	w.tmuxMu.Lock()
	if current := w.tmuxActiveWins[active.id]; current != nil {
		current.readOnly = false
	}
	w.tmuxMu.Unlock()
	return fmt.Sprintf("Takeover: input enabled for %s. You can now type directly into the session. Press F11 to return to MARSHAL.", active.label), nil
}

// runtimeEvidenceMeta identifies the runtime context of one retained evidence
// write under state storage.
type runtimeEvidenceMeta struct {
	RunID    string `json:"run_id,omitempty"`
	LaunchID string `json:"launch_id,omitempty"`
	Event    string `json:"event,omitempty"`
	Source   string `json:"source,omitempty"`
	Actor    string `json:"actor,omitempty"`
}

// runtimeEvidenceReceipt is the redacted metadata written beside timestamped
// and latest evidence files under the state/evidence root.
type runtimeEvidenceReceipt struct {
	Identifier  string `json:"identifier"`
	RunID       string `json:"run_id,omitempty"`
	LaunchID    string `json:"launch_id,omitempty"`
	Event       string `json:"event,omitempty"`
	Source      string `json:"source,omitempty"`
	Actor       string `json:"actor,omitempty"`
	Digest      string `json:"digest"`
	Timestamp   string `json:"timestamp"`
	Timestamped string `json:"timestamped_file"`
	Latest      string `json:"latest_file"`
	Bytes       int    `json:"bytes"`
}

func validEvidenceIdentifier(identifier string) bool {
	if identifier == "" || strings.ContainsAny(identifier, "/\\") || strings.Contains(identifier, "..") {
		return false
	}
	return !strings.ContainsFunc(identifier, unicode.IsControl)
}

// writeRuntimeEvidence is the single runtime writer for retained evidence under
// the project's state/evidence root. It redacts evidence content and metadata,
// records run/launch/event and an opaque SHA-256 digest, writes timestamped and
// latest files for reader compatibility, and never creates a Git commit.
func writeRuntimeEvidence(root, identifier, evidence string, meta runtimeEvidenceMeta) (runtimeEvidenceReceipt, error) {
	if strings.TrimSpace(root) == "" {
		return runtimeEvidenceReceipt{}, fmt.Errorf("missing evidence root")
	}
	if !validEvidenceIdentifier(identifier) {
		return runtimeEvidenceReceipt{}, fmt.Errorf("invalid evidence identity")
	}
	dir := filepath.Join(root, statepath.DirName, "evidence")
	if err := statepath.CheckPath(root, dir); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("evidence directory refused: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("create evidence directory: %w", err)
	}
	fs, err := os.OpenRoot(dir)
	if err != nil {
		return runtimeEvidenceReceipt{}, err
	}
	defer fs.Close()
	redacted := redactRetainedEvidence(evidence)
	sum := sha256.Sum256([]byte(redacted))
	digest := "sha256:" + hex.EncodeToString(sum[:])

	now := time.Now().UTC()
	timestamp := now.Format("20060102-150405.000000000")
	timestampedName := fmt.Sprintf("%s-%s.txt", identifier, timestamp)
	latestName := latestEvidenceName(identifier)
	path := filepath.Join(dir, timestampedName)
	latest := filepath.Join(dir, latestName)
	if err := statepath.CheckPath(root, path); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("evidence file refused: %w", err)
	}
	if err := statepath.CheckPath(root, latest); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("latest evidence file refused: %w", err)
	}
	if err := fs.WriteFile(timestampedName, []byte(redacted), 0o600); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("write evidence file: %w", err)
	}
	if err := fs.WriteFile(latestName, []byte(redacted), 0o600); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("write latest evidence file: %w", err)
	}

	receipt := runtimeEvidenceReceipt{
		Identifier:  identifier,
		RunID:       RedactContent(strings.TrimSpace(meta.RunID), nil),
		LaunchID:    RedactContent(strings.TrimSpace(meta.LaunchID), nil),
		Event:       RedactContent(strings.TrimSpace(meta.Event), nil),
		Source:      RedactContent(strings.TrimSpace(meta.Source), nil),
		Actor:       RedactContent(strings.TrimSpace(meta.Actor), nil),
		Digest:      digest,
		Timestamp:   now.Format(time.RFC3339Nano),
		Timestamped: timestampedName,
		Latest:      latestName,
		Bytes:       len(redacted),
	}
	metaJSON, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("encode evidence metadata: %w", err)
	}
	metaPath := filepath.Join(dir, fmt.Sprintf("%s-%s.meta.json", identifier, timestamp))
	latestMetaPath := filepath.Join(dir, fmt.Sprintf("%s-latest.meta.json", identifier))
	if err := statepath.CheckPath(root, metaPath); err != nil {
		return runtimeEvidenceReceipt{}, err
	}
	if err := statepath.CheckPath(root, latestMetaPath); err != nil {
		return runtimeEvidenceReceipt{}, err
	}
	if err := fs.WriteFile(filepath.Base(metaPath), metaJSON, 0o600); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("write evidence metadata: %w", err)
	}
	if err := fs.WriteFile(filepath.Base(latestMetaPath), metaJSON, 0o600); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("write latest evidence metadata: %w", err)
	}
	return receipt, nil
}

func saveAgentEvidence(root, identifier, evidence string) error {
	_, err := writeRuntimeEvidence(root, identifier, evidence, runtimeEvidenceMeta{
		Event:  "agent-evidence",
		Source: "runtime",
	})
	return err
}

// recordOutsideRunEvidence persists redacted out-of-run evidence under state
// storage through the single runtime evidence writer, never via a Git commit.
func (w *Workspace) recordOutsideRunEvidence(root, identifier, evidence string, meta runtimeEvidenceMeta) (runtimeEvidenceReceipt, error) {
	if root == "" {
		root = w.providerRoot()
	}
	if meta.RunID == "" {
		meta.RunID = w.activeMarshalRunID()
	}
	if meta.LaunchID == "" {
		meta.LaunchID = w.currentAskLaunchID(marshalProposal{})
	}
	if meta.Event == "" {
		meta.Event = "outside-run-evidence"
	}
	if meta.Source == "" {
		meta.Source = "runtime"
	}
	return writeRuntimeEvidence(root, identifier, evidence, meta)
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

// chatBinding pins restart to the conversation observed for this project.
type chatBinding struct {
	// Launch identity detects a broker from a previous TUI; scope pins the
	// binding to the exact project, tmux session and provider pane.
	MCPLaunchID     string          `json:"mcp_launch_id,omitempty"`
	Project         string          `json:"project,omitempty"`
	TmuxSession     string          `json:"tmux_session,omitempty"`
	PaneID          string          `json:"pane_id,omitempty"`
	Namespace       string          `json:"state_namespace,omitempty"`
	HistoryBaseline []string        `json:"history_baseline"`
	Provider        string          `json:"provider"`
	Binary          string          `json:"binary"`
	Args            []string        `json:"args"`
	Env             []string        `json:"env"`
	CodexHomeID     string          `json:"codex_home_id,omitempty"`
	SessionID       string          `json:"session_id"`
	HistoryPath     string          `json:"history_path,omitempty"`
	RunID           string          `json:"run_id"`
	Confinement     chatConfinement `json:"confinement,omitempty"`
	// Sessions keeps the last conversation of every provider the Marshal
	// ran on, by provider: switching the Marshal back to a provider resumes
	// its own conversation instead of starting a blank one.
	Sessions map[string]chatProviderSession `json:"sessions,omitempty"`
}

// chatProviderSession is one provider's Marshal conversation.
type chatProviderSession struct {
	SessionID      string          `json:"session_id"`
	HistoryPath    string          `json:"history_path,omitempty"`
	Confinement    chatConfinement `json:"confinement,omitempty"`
	ManualProtocol string          `json:"manual_protocol,omitempty"`
	CodexHomeID    string          `json:"codex_home_id,omitempty"`
}

type chatConfinement string

const (
	chatFree     chatConfinement = "provider"
	chatConfined chatConfinement = "marshal"
)

func chatLaunchConfinement(policy marshalChatPolicy, provider string, args []string) chatConfinement {
	if policy.ManualFree && !marshalChatArgsConfined(provider, args) {
		return chatFree
	}
	return chatConfined
}

func (b chatBinding) hasProviderPermissions(provider string) bool {
	return canonicalNeutralProvider(b.Provider) == canonicalNeutralProvider(provider) &&
		b.Confinement == chatFree && !marshalChatArgsConfined(provider, b.Args)
}

func (b chatBinding) chatBindingCurrent(provider string, policy marshalChatPolicy) bool {
	if !policy.ManualFree {
		return !editionExtreme || b.Confinement != chatFree
	}
	return b.hasProviderPermissions(provider) &&
		(canonicalNeutralProvider(provider) != "codex" || manualCodexProtocol(b.Args) != "")
}

// plannerSessionFor keeps a Codex resume attached to its original home.
func (b chatBinding) plannerSessionFor(provider, root, home string, policy marshalChatPolicy) (id, history string) {
	id, history = b.sessionFor(provider, policy)
	if id == "" || canonicalNeutralProvider(provider) != "codex" {
		return id, history
	}
	prior := b.CodexHomeID
	if canonicalNeutralProvider(b.Provider) != "codex" {
		prior = b.Sessions["codex"].CodexHomeID
	} else if prior == "" {
		prior = usage.CodexHomeID(codexHomeFromEnv(root, b.Env))
	}
	if prior != "" && prior != usage.CodexHomeID(home) {
		return "", ""
	}
	if history == "" {
		return id, ""
	}
	if home == "" {
		return "", ""
	}
	dir := filepath.Join(home, "sessions")
	if !filepath.IsAbs(history) {
		if prior == "" {
			return "", ""
		}
		history = filepath.Join(dir, history)
	}
	if relativeChatHistory(dir, history) == "" {
		return "", ""
	}
	if prior != "" {
		if _, err := os.Stat(history); err != nil {
			return "", ""
		}
	}
	return id, history
}

func relativeChatHistory(dir, history string) string {
	rel, err := filepath.Rel(dir, history)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return rel
}

// sessionFor is the conversation a Marshal chat on provider resumes: the
// binding's own when it is that provider's, else the one provider last had,
// while its history is still on disk (a conversation the provider no longer
// keeps would fail to resume, so the chat starts fresh with a handoff).
func (b chatBinding) sessionFor(provider string, policy marshalChatPolicy) (id, history string) {
	want := canonicalNeutralProvider(provider)
	// Codex can resume without emitting updated developer instructions.
	// A launch with an older Manual protocol needs a fresh conversation.
	checkBriefing := want == "codex" && policy.ManualFree
	if canonicalNeutralProvider(b.Provider) == want {
		if !b.chatBindingCurrent(provider, policy) {
			return "", ""
		}
		return b.SessionID, b.HistoryPath
	}
	prev, ok := b.Sessions[want]
	if !ok || prev.SessionID == "" || editionExtreme && policy.ManualFree != (prev.Confinement == chatFree) {
		return "", ""
	}
	if checkBriefing {
		protocol, err := constitution.ManualPlanningProtocol()
		if err != nil || prev.ManualProtocol != fmt.Sprintf("%x", sha256.Sum256([]byte(protocol))) {
			return "", ""
		}
	}
	if prev.HistoryPath != "" {
		if want != "codex" || filepath.IsAbs(prev.HistoryPath) {
			if _, err := os.Stat(prev.HistoryPath); err != nil {
				return "", ""
			}
		}
	} else if want != "opencode" {
		// OpenCode keeps sessions in its own store and --session opens
		// one by ID; the other CLIs are resumed only from a known file.
		return "", ""
	}
	return prev.SessionID, prev.HistoryPath
}

func manualCodexProtocol(args []string) string {
	protocol, err := constitution.ManualPlanningProtocol()
	if err != nil || !slices.ContainsFunc(args, func(arg string) bool {
		return strings.HasPrefix(arg, "developer_instructions=") && strings.Contains(arg, protocol)
	}) {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(protocol)))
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
func saveChatBinding(root string, binding chatBinding) error {
	binding.Namespace = statepath.DirName
	if canonicalNeutralProvider(binding.Provider) == "codex" {
		home := codexHomeFromEnv(root, binding.Env)
		if home != "" {
			binding.CodexHomeID = usage.CodexHomeID(home)
			if filepath.IsAbs(binding.HistoryPath) {
				binding.HistoryPath = relativeChatHistory(filepath.Join(home, "sessions"), binding.HistoryPath)
			}
		}
	}
	binding.Env = slices.DeleteFunc(slices.Clone(binding.Env), func(entry string) bool {
		return strings.HasPrefix(entry, "CODEX_HOME=")
	})
	if err := statepath.CheckPath(root, statepath.Path(root, "tmux-chat.json")); err != nil {
		return err
	}
	// Every provider's last conversation is kept across saves: a binding
	// built for the current provider carries only its own.
	sessions := map[string]chatProviderSession{}
	for k, v := range loadChatBinding(root).Sessions {
		sessions[k] = v
	}
	for k, v := range binding.Sessions {
		sessions[k] = v
	}
	if p := canonicalNeutralProvider(binding.Provider); p != "" && binding.SessionID != "" {
		saved := chatProviderSession{SessionID: binding.SessionID, HistoryPath: binding.HistoryPath, Confinement: binding.Confinement, CodexHomeID: binding.CodexHomeID}
		if p == "codex" && binding.Confinement == chatFree {
			saved.ManualProtocol = manualCodexProtocol(binding.Args)
		}
		sessions[p] = saved
	}
	binding.Sessions = nil
	if len(sessions) > 0 {
		binding.Sessions = sessions
	}
	data, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	dir := statepath.Path(root)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".tmux-chat-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, "tmux-chat.json")); err != nil {
		return err
	}
	return nil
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

func (w *Workspace) chatHistoryWatch(root, provider, binary, home string) *nativeHistoryWatch {
	var watch *nativeHistoryWatch
	switch provider {
	case "opencode":
		watch = newOpenCodeHistoryWatch(binary, root)
	case "antigravity", "agy":
		watch, _ = newAntigravityHistoryWatch(root)
	default:
		history, _ := nativehistory.HistoryDir(nativehistory.Provider(provider), root)
		if provider == "codex" && home != "" {
			history = filepath.Join(home, "sessions")
		}
		watch = newNativeHistoryWatch(history, root)
		watch.claude = provider == "claude"
		if !workerlaunch.OSConfinement && provider == "codex" {
			watch.codexAdditionalCWD = statepath.Path(watch.root, "marshal")
		}
	}
	if watch == nil {
		watch = newNativeHistoryWatch("", root)
	}
	return watch
}

func taskAgentID(req driver.Request) string {
	return taskEvidenceIdentifier(req.RunID, req.Task.PlanTaskID)
}

func taskEvidenceIdentifier(runID, taskID string) string {
	if runID != "" {
		return "task-" + runID + "-" + taskID
	}
	return "task-" + taskID
}

// joinedWorkers lists the panes joined into the Board window that /view
// focus and /view hide break out. The docked Marshal chat is not one of
// them: only exit and /view classic undock it.
func (w *Workspace) joinedWorkers() []*activeTmuxAgent {
	docked := w.dockedChat()
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	var joined []*activeTmuxAgent
	for _, a := range w.tmuxActiveWins {
		if a.isJoined && (docked == "" || a.paneID != docked) {
			joined = append(joined, copyAgentLocked(a))
		}
	}
	return joined
}

func (w *Workspace) breakJoinedPanes(ctx context.Context, joined []*activeTmuxAgent) error {
	for _, a := range joined {
		if err := tmux.BreakPane(ctx, a.paneID, a.window); err != nil {
			return err
		}
		w.tmuxMu.Lock()
		if current := w.tmuxActiveWins[a.id]; current != nil && current.paneID == a.paneID {
			current.isJoined = false
		}
		w.tmuxMu.Unlock()
	}
	return nil
}

func tmuxPaneSize(pane *string) workerterminal.Size {
	// The host publishes the immutable pane before Attach starts polling.
	return func(ctx context.Context) (uint16, uint16, error) {
		out, err := tmux.RunCommand(ctx, "display-message", "-p", "-t", *pane, "#{pane_height} #{pane_width}")
		if err != nil {
			return 0, 0, err
		}
		var rows, cols uint16
		_, err = fmt.Sscanf(strings.TrimSpace(string(out)), "%d %d", &rows, &cols)
		return rows, cols, err
	}
}

// marshalDraftRejected retains consumed producer bytes and reports a finite
// stage with a runtime-written reason. Draft contents stay private: a
// validation refusal is described only by app.DraftRejectionReason (a field
// path and a fixed rule). The Marshal is woken with the reason and the Board
// shows the refusal until a draft is imported.
func (w *Workspace) marshalDraftRejected(m *marshalSession, runID, provider, stage string, cause ...error) {
	switch stage {
	case "draft validation failed", "plan pack transfer failed", "plan pack validation failed", "canonical Process 04 evidence unavailable", "draft import unavailable":
	default:
		return
	}
	m.mu.Lock()
	current := m.runID == runID
	m.mu.Unlock()
	if !current {
		return
	}
	note := "Marshal " + stage + "; consumed draft retained. Review it and any transferred plan pack before preparing a fresh handoff."

	// The exact runtime reason is what lets the Marshal correct and
	// republish the draft. Draft validation errors can quote untrusted draft
	// content, so that stage repeats only the safe reason the runtime built
	// (a field path and a fixed rule); the other stages are runtime-side.
	// Only the validation reason, built from field positions and fixed
	// rules, goes into the chat notice; a runtime-side reason can name pack
	// files or task ids, so the notice points at the inbox note for it.
	reason, told := "", ""
	for _, err := range cause {
		if err == nil {
			continue
		}
		if stage == "draft validation failed" {
			reason = app.DraftRejectionReason(err)
			told = reason
		} else {
			reason = RedactContent(err.Error(), nil)
		}
		break
	}
	if reason != "" {
		note += " Reason: " + reason
	}
	note += " The draft watcher remains active: publish a corrected draft to import it."
	markReason := told
	if line, _ := planningContextLine(reason); line != "" {
		markReason = reason
	}
	w.markDraftRejected(runID, stage, markReason, time.Now())
	activity, status := note, note
	if stage == "canonical Process 04 evidence unavailable" {
		activity = draftRefusalActivity(reason)
		status = "Plan refused. See Activity for the reason."
		if draftContextReread(reason) {
			// An expected re-read (after the owner's Accept, say) is no
			// refusal: the Board says what happens, not an alarm.
			status = activity
		}
	}
	w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, status))
	w.RecordActivity(activity)
	if view, err := openMarshalInbox(w.workDir); err == nil {
		if view.write(fmt.Sprintf("## runtime · %s · draft rejected\n\n%s\nRun: %s\n", time.Now().UTC().Format(time.RFC3339), note, runID)) == nil {
			_ = view.trim()
		}
	}
	w.tellMarshalDraftRejected(draftRejectNotice(told))
}

// draftSupersedesRun reports whether a published draft must become a fresh
// run instead of the watched one. The import caller can keep a run that
// is paused for an amendment.
func draftSupersedesRun(snapshotErr error) bool {
	return snapshotErr == nil
}

// marshalDraftReady reports a validated, published draft waiting for import.
func marshalDraftReady(root string) bool {
	path := filepath.Join(root, marshalDraftRelativePath)
	if _, err := os.Stat(path + ".ready"); err != nil {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// cancelSupersededTaskLanes cancels unfinished task lanes left by an earlier
// plan once a new plan replaced it. Their file-scope leases would otherwise
// refuse the new plan's lanes ("task lane scope conflicts").
func (w *Workspace) cancelSupersededTaskLanes(ctx context.Context, planID string) {
	if w.runtime == nil || w.runtime.Execution() == nil || w.runtime.Execution().Engine() == nil || planID == "" {
		return
	}
	runs, err := w.runtime.Execution().ListRuns(ctx)
	if err != nil {
		return
	}
	parents := make(map[string]string, len(runs))
	for _, run := range runs {
		parents[run.RunID] = run.PlanID
	}
	for _, lane := range runs {
		if lane.ParentRunID == "" || lane.State.IsTerminal() || lane.State == execution.RunDonePendingVerification {
			continue
		}
		if plan := parents[lane.ParentRunID]; plan == "" || plan == planID {
			continue
		}
		if _, err := w.runtime.Execution().Engine().ControlRun(ctx, lane.RunID, "cancel", lane.Version); err == nil {
			w.RecordActivity("Cancelled task lane " + lane.RunID + " of a superseded plan")
		}
	}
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
