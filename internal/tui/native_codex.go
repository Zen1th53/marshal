package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/nativehistory"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// StartWithNativeCodex opens the native session after terminal ownership has
// been established and before the workspace starts reading keys.
func (w *Workspace) StartWithNativeCodex(args []string) {
	w.nativeStartupProvider = "codex"
	copyArgs := append([]string(nil), args...)
	w.nativeOnStart = &copyArgs
}

// nativeArgs parses argv, never shell code. Quoted image paths, configuration
// values and prompts must reach Codex as the operator entered them.
func nativeArgs(s string) ([]string, error) {
	var args []string
	var word strings.Builder
	var quote rune
	escaped, started := false, false
	for _, r := range s {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, started = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, started = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if started {
				args = append(args, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(r)
			started = true
		}
	}
	if escaped || quote != 0 {
		return nil, errors.New("unfinished quote or escape in native CLI arguments")
	}
	if started {
		args = append(args, word.String())
	}
	return args, nil
}

type nativeRequestedArgsKey struct{}

func (w *Workspace) runOneShotHelp(ctx context.Context, provider, binary string, args []string) (string, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, binary, args...)
	root := w.workDir
	if w.runtime != nil {
		root = w.runtime.ProjectRoot()
	}
	cmd.Dir = root
	cmd.Env = os.Environ()
	if provider == "codex" {
		if home := os.Getenv("CODEX_HOME"); home != "" {
			cmd.Env = append(cmd.Env, "CODEX_HOME="+home)
		}
	} else if provider == "claude" {
		if home := os.Getenv("CLAUDE_CONFIG_DIR"); home != "" {
			cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+home)
		}
	}
	cleanup, err := workerlaunch.Prepare(cmd)
	if err != nil {
		return "", err
	}
	defer cleanup()
	out, err := cmd.CombinedOutput()
	outStr := strings.TrimSpace(string(out))
	if outStr == "" && err != nil {
		return "", fmt.Errorf("%s %s failed: %w", provider, strings.Join(args, " "), err)
	}
	return outStr, nil
}

// Native mode intentionally uses the operator's real Codex environment. The
// config-free task harness is a separate workflow with different guarantees.
func (w *Workspace) runNativeCodex(ctx context.Context, args []string) (string, error) {
	return w.runNativeAgent(ctx, "codex", args)
}

func (w *Workspace) runNativeAgent(ctx context.Context, provider string, args []string, marshalBrief ...string) (result string, resultErr error) {
	if len(marshalBrief) > 0 && provider == "opencode" {
		return "", marshalNotStarted(provider, errors.New(providerspec.OpenCodeWorkerOnly))
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	ctx = context.WithValue(ctx, nativeRequestedArgsKey{}, append([]string{}, args...))
	args = app.NormalizeProviderArgs(provider, args)

	label := "Codex"
	switch provider {
	case "claude":
		label = "Claude"
	case "opencode":
		label = "OpenCode"
	case "antigravity":
		label = "Antigravity"
	case "codex":
	default:
		return "", fmt.Errorf("unsupported native provider %q", provider)
	}
	if len(marshalBrief) > 0 && w.nativeChatActive() {
		// One Marshal: the native chat already holds the conversation.
		return "Marshal chat is open in the Board (native). m talks to it.", nil
	}
	if len(marshalBrief) > 0 && w.executionHost != nil {
		if _, err := w.executionHost.NativeTransport().NativeChat(provider); err == nil {
			root := w.providerRoot()
			if !w.manualChatFree(ctx) || loadChatBinding(root).hasProviderPermissions(provider) {
				return w.launchNativeChat(ctx, provider, root, "", nil, nil, nil, nil)
			}
			if err := w.executionHost.NativeTransport().StopNativeChat(); err != nil {
				return "", err
			}
		} else if !errors.Is(err, model.ErrNotFound) {
			return "", err
		}
	}

	binaryName := provider
	if provider == "antigravity" {
		binaryName = antigravityBinary
	}
	binary, err := project.FindBinary(binaryName)
	if err != nil {
		return "", fmt.Errorf("%w; Install %s and make %s available on PATH, then retry", err, label, binaryName)
	}
	dialect := app.ObserveProviderDialect(ctx, provider)
	if err := dialect.Check(app.ProviderArgOperation(provider, args), true); err != nil {
		return "", err
	}
	cleanArgv, refusal, _ := checkNativePassthroughSafety(provider, args)
	if refusal != "" {
		return refusal, nil
	}
	args = cleanArgv
	if (w.terminal == nil || !w.terminal.IsTerminal()) && !tmux.IsInsideTmux() {
		hint := fmt.Sprintf("use /%s exec for batch tasks", provider)
		if provider == "opencode" || provider == "antigravity" {
			hint = fmt.Sprintf("open marshal tui in a terminal, then retry /%s", map[string]string{"opencode": "opencode", "antigravity": "agy"}[provider])
		}
		return "", fmt.Errorf("native %s requires an interactive terminal; %s", label, hint)
	}
	if hasHelpFlag(args) {
		if !providerSubcommandSupportsHelp(provider, args) {
			sub := ""
			if len(args) > 1 {
				sub = " " + args[1]
			}
			return fmt.Sprintf("Antigravity plugin%s does not support --help. Use /agy plugin help for usage.", sub), nil
		}
		if w.isTmuxActive() {
			return w.runOneShotHelp(ctx, provider, binary, args)
		}
	}
	root := w.workDir
	if w.runtime != nil {
		root = w.runtime.ProjectRoot()
	}
	var plannerHome string
	if len(marshalBrief) > 0 {
		plannerHome, err = w.plannerCodexHome(ctx, provider, root)
		if err != nil {
			return "", marshalNotStarted(provider, err)
		}
	}
	var watch *nativeHistoryWatch
	if provider == "opencode" {
		watch = newOpenCodeHistoryWatch(binary, root)
	} else if provider == "antigravity" {
		watch, err = newAntigravityHistoryWatch(root)
		if err != nil {
			return "", err
		}
	} else {
		historyPath, err := nativehistory.HistoryDir(nativehistory.Provider(provider), root)
		if err != nil {
			return "", err
		}
		if plannerHome != "" {
			historyPath = filepath.Join(plannerHome, "sessions")
		}
		watch = newNativeHistoryWatch(historyPath, root)
		watch.claude = provider == "claude"
	}
	if w.runtime != nil {
		w.guardHistoryWatch(watch, provider)
	}
	watch.captureTools = true
	var syncErr error
	watch.indexPath = filepath.Join(root, statepath.DirName, provider, "history-index.json")
	if err := watch.loadIndex(); err != nil {
		syncErr = err
	}
	if provider == "opencode" {
		// Establish a baseline before the child runs. The exit sync then imports
		// only the session created or updated by this launch, rather than every
		// historical OpenCode session already present on the machine.
		if err := watch.primeOpenCode(); err != nil {
			syncErr = joinNativeSyncError(syncErr, err)
		}
	}
	if provider == "antigravity" {
		// Establish the baseline and identify the launched conversation so the
		// direct-TTY path imports this run even if agy has not yet recorded it
		// in summaries. Sessions confirmed for another project remain skipped.
		if err := watch.prepareAntigravityDirectLaunch(args); err != nil {
			syncErr = joinNativeSyncError(syncErr, err)
		}
	}
	imported := 0
	// peerCapture is the memory capture other providers' live sessions use;
	// the Marshal's own chat is not captured (nativeMemoryConsume).
	var peerCapture func(importer.SessionTranscript) error
	// preferredModel is the /model select model a Marshal chat launch would
	// take; it is applied where the chat's arguments are built.
	var preferredModel string
	if source := w.controlSource(); source != nil {
		if authority, ok := source.Authority.(*runtimeControlAuthority); ok {
			if (provider == "codex" && nativeUsesModelPreference(args)) || (provider == "claude" && claudeUsesModelPreference(args)) {
				var selected string
				var err error
				if provider == "claude" {
					selected, err = authority.SelectedClaudeModel(ctx)
				} else {
					selected, err = authority.SelectedCodexModel(ctx)
				}
				switch {
				case err != nil || selected == "":
				case len(marshalBrief) > 0:
					// The Marshal chat's model is decided in one place
					// (marshalChatLaunchArgs): the Marshal's own model
					// comes before this preference.
					preferredModel = selected
				default:
					args = append([]string{"--model", selected}, args...)
				}
			}
			watch.consume, peerCapture = w.sessionMemoryConsume(ctx, authority.runtime, len(marshalBrief) > 0, &imported)
		}
	}
	if watch.consume == nil {
		return "", fmt.Errorf("native %s memory capture requires an attached runtime; open marshal tui in an initialized project (marshal init), then retry", label)
	}

	// The shared channel. Who joins it and who each agent sees in it are the
	// operator's decisions, made before the work starts; an unreadable file
	// means the default, because a missing preference is not a decision.
	channelCfg, channelProblems := loadChannelConfig(root)

	chStream, streamErr := openStream(root)
	if streamErr != nil {
		syncErr = joinNativeSyncError(syncErr, fmt.Errorf("open channel: %w", streamErr))
	}

	// Drop what this session does into the channel as it happens. One entry,
	// whoever ends up reading it: the readers filter when they read, so nothing
	// here depends on who is running.
	captureTranscript := watch.consume
	if chStream != nil && channelCfg.joins(provider) {
		own := captureTranscript
		watch.consume = func(tr importer.SessionTranscript) error {
			if err := own(tr); err != nil {
				return err
			}
			return publishNativeTranscript(chStream, provider, tr)
		}
	}

	// This agent's own view of the channel, and the cursor saying how far it
	// has already looked.
	view, viewErr := openInboxView(root, provider, true)
	if viewErr != nil {
		syncErr = joinNativeSyncError(syncErr, fmt.Errorf("open channel view: %w", viewErr))
	}
	positions, cursorErr := loadCursors(root)
	if cursorErr != nil {
		syncErr = joinNativeSyncError(syncErr, cursorErr)
	}
	// Render whatever flowed past while this agent was closed, before it starts
	// work. This is the difference between joining a conversation and being
	// handed a summary of one.
	drainChannel := func() {
		if chStream == nil || view == nil {
			return
		}
		entries, err := chStream.since(positions[provider])
		if err != nil {
			syncErr = joinNativeSyncError(syncErr, err)
			return
		}
		if len(entries) == 0 {
			return
		}
		if err := refreshInboxView(root, view, chStream); err != nil {
			syncErr = joinNativeSyncError(syncErr, err)
			return
		}
		positions[provider] = entries[len(entries)-1].Seq
		if err := saveCursors(root, positions); err != nil {
			syncErr = joinNativeSyncError(syncErr, err)
		}
	}
	drainChannel()

	// Watch the other agents that capture live, so their work reaches the
	// channel while they run. This also covers an agent running outside
	// MARSHAL, which drops nothing in of its own.
	var peers []*nativeHistoryWatch
	if chStream != nil {
		for _, peer := range knownProviders {
			if peer == provider || !channelCfg.joins(peer) || !capturesLive(peer) {
				continue
			}
			pw, err := newPeerHistoryWatch(peer, root)
			if err != nil {
				syncErr = joinNativeSyncError(syncErr, err)
				continue
			}
			if w.runtime != nil {
				w.guardHistoryWatch(pw, peer)
			}
			pw.captureTools = true
			// A separate index: two MARSHAL sessions watching the same provider
			// must not fight over one file, and this watcher's progress is not
			// that provider's own import progress.
			pw.indexPath = filepath.Join(root, statepath.DirName, provider, "peer-"+peer+"-index.json")
			if err := pw.loadIndex(); err != nil {
				syncErr = joinNativeSyncError(syncErr, err)
			}
			// Baseline the first run against what is already on disk. Without
			// this a fresh index means the first poll drops the project's whole
			// history into the channel — hundreds of messages, all of them
			// already in durable memory and already summarised in the briefing —
			// and every reader's view fills with them. The channel is for work
			// happening now; the backlog it carries is the backlog it collected,
			// not one replayed into it at startup.
			if pw.indexEmpty() {
				real := pw.consume
				pw.consume = func(importer.SessionTranscript) error { return nil }
				if err := pw.sync(); err != nil {
					syncErr = joinNativeSyncError(syncErr, err)
				}
				pw.consume = real
			}
			peerName := peer
			primary := captureTranscript
			if peerCapture != nil {
				primary = peerCapture
			}
			pw.consume = func(tr importer.SessionTranscript) error {
				if err := primary(tr); err != nil {
					return err
				}
				return publishNativeTranscript(chStream, peerName, tr)
			}
			peers = append(peers, pw)
		}
	}

	// Hand this agent what the other providers already did here. A failure to
	// compile or deliver the briefing is reported but never blocks the session:
	// an agent with no briefing is the previous behaviour, not a broken one.
	var briefingNotes []string
	for _, problem := range channelProblems {
		briefingNotes = append(briefingNotes, "live-peers: "+problem)
	}
	// A provider that reads instructions from files gets a directory of
	// MARSHAL's own for this launch, created only when a briefing needs it and
	// removed when the session ends.
	var dir *briefingDir
	defer func() {
		if !w.isTmuxActive() {
			dir.remove()
		}
	}()
	deliver := func(briefing string, channel injectChannel) (string, error) {
		if channel != injectMarshalDir {
			updated, note, err := applyBriefing(provider, root, args, briefing, channel)
			if err == nil {
				args = updated
			}
			return note, err
		}
		if dir == nil {
			created, err := newBriefingDir(root, provider)
			if err != nil {
				return "", err
			}
			dir = created
		}
		return dir.add(briefing)
	}
	channel, fallbackNote := resolveInjectChannel(provider, loadInjectChannel(root))
	if fallbackNote != "" {
		briefingNotes = append(briefingNotes, fallbackNote)
	}
	// Briefings no longer go into the project's AGENTS.md or CLAUDE.md unless
	// the person chose that channel, so a block an earlier version left there
	// is removed rather than going stale in their repository.
	if channel != injectProjectDoc {
		if cleared, err := clearProjectDocBlock(root); err != nil {
			briefingNotes = append(briefingNotes, "Old MARSHAL memory block not removed: "+err.Error())
		} else if cleared > 0 {
			briefingNotes = append(briefingNotes, "Removed MARSHAL's old memory block from the project documents.")
		}
	}
	if channel != injectOff {
		inboxNote := inboxBriefingNote(root, provider)
		if len(marshalBrief) > 0 {
			inboxNote += marshalInboxBriefingNote()
		} else {
			inboxNote += plainSessionBriefingNote(provider)
		}
		briefing, err := w.crossAgentBriefing(ctx, provider)
		switch {
		case err != nil:
			briefingNotes = append(briefingNotes, "Cross-agent briefing unavailable: "+err.Error())
		case strings.TrimSpace(briefing) == "":
			// Nothing to summarize yet, but another agent may still start while
			// this one runs, so the inbox pointer is delivered on its own.
			if _, err := deliver(briefingHeader+inboxNote, channel); err != nil {
				briefingNotes = append(briefingNotes, "Live inbox pointer not delivered: "+err.Error())
			} else {
				briefingNotes = append(briefingNotes,
					"No other provider has recorded work here yet; live updates will arrive in this session's inbox.")
			}
		case channel == injectPrompt && hasOperatorPrompt(args):
			briefingNotes = append(briefingNotes, "Cross-agent briefing skipped: this session already carries its own prompt.")
		default:
			// The agent only benefits from the inbox if the briefing says it
			// exists, so the pointer travels with the snapshot it will go stale
			// against.
			briefing += inboxNote
			if note, err := deliver(briefing, channel); err != nil {
				briefingNotes = append(briefingNotes, "Cross-agent briefing not delivered: "+err.Error())
			} else {
				briefingNotes = append(briefingNotes, note)
			}
		}
	}
	if len(marshalBrief) > 0 {
		args, err = w.marshalChatLaunchArgs(ctx, provider, root, args, preferredModel)
		if err != nil {
			return "", marshalNotStarted(provider, err)
		}
		// The protocol is mandatory and must never become a conversation turn.
		if hiddenChannel(provider) == injectOff || strings.TrimSpace(marshalBrief[0]) == "" {
			return "", marshalNotStarted(provider, fmt.Errorf("%s has no hidden instruction channel", label))
		}
		if err := scrubMarshalInboxes(root); err != nil {
			return "", marshalNotStarted(provider, fmt.Errorf("retained briefing cleanup failed: %w", err))
		}
		resume, _ := loadChatBinding(root).plannerSessionFor(provider, root, plannerHome, w.marshalChatPolicy(ctx))
		continuity := w.marshalContinuityBriefing(root, marshalBrief[0]) + chatHandoffBlock(root, provider, resume == "")
		note, err := deliver(continuity, hiddenChannel(provider))
		if err != nil {
			return "", marshalNotStarted(provider, fmt.Errorf("hidden instruction delivery failed: %w", err))
		}
		briefingNotes = append(briefingNotes, note)
		// No opening turn is appended: the chat opens empty and waits for
		// the person.
		if args, err = w.confineWorkspaceMarshalChat(ctx, provider, root, args); err != nil {
			return "", marshalNotStarted(provider, fmt.Errorf("read-only launch settings failed: %w", err))
		}
		if provider == "codex" && codexConfigOverrides(args, codexPlannerSandboxConfig) {
			watch.codexAdditionalCWD = statepath.Path(watch.root, "marshal")
		}
		// MARSHAL's private state is read through its tools only
		// (marshal_state_guard.go), whatever the execution rights.
		args = denyMarshalStateFiles(provider, args)
		args = marshalStatesHookArgs(provider, root, args)
		args = marshalChatViewArgs(provider, root, args)
		args = marshalChatUpdateArgs(provider, root, args)
	}
	args, briefingEnv, err := dir.launch(args)
	briefingEnv = plannerCodexEnv(briefingEnv, plannerHome)
	if err != nil {
		if len(marshalBrief) > 0 {
			return "", marshalNotStarted(provider, fmt.Errorf("hidden instruction delivery failed: %w", redactedCause{err}))
		}
		return "", fmt.Errorf("Session not started: hidden instruction delivery failed: %s", RedactContent(err.Error(), nil))
	}
	if len(marshalBrief) > 0 {
		// A free Manual chat keeps the owner's own Codex approval and
		// sandbox settings (freeManualChatArgs).
		own := w.manualChatFree(ctx) && !marshalChatArgsConfined(provider, args)
		args, briefingEnv, dir, err = configureMarshalMCPWith(provider, root, args, briefingEnv, dir, "marshal", "", own)
		if err == nil && w.isTmuxActive() {
			args, briefingEnv, dir, err = w.prepareMarshalChatMCP(ctx, provider, root, args, briefingEnv, dir)
		}
		if err != nil {
			if dir != nil {
				dir.remove()
			}
			return "", w.marshalMCPLaunchFailed(ctx, provider, err)
		}
	}
	if len(marshalBrief) == 0 {
		args, briefingEnv, dir, err = configureMarshalMCP(provider, root, args, briefingEnv, dir, "session", w.sessionID)
		if err != nil {
			if dir != nil {
				dir.remove()
			}
			return "", fmt.Errorf("session MCP configuration: %w", err)
		}
	}
	if provider == "opencode" {
		// OpenCode's TUI takes no --model: the model and the subagent
		// refusal go in its per-launch config (openCodeLaunchEnv).
		briefingEnv, err = w.openCodeSessionEnv(ctx, briefingEnv, argsNameModel(args), len(marshalBrief) > 0)
		args = openCodeOwnServerArgs(ctx, binary, args)
		if err != nil {
			if dir != nil {
				dir.remove()
			}
			return "", fmt.Errorf("OpenCode launch configuration: %w", err)
		}
	}

	if len(marshalBrief) > 0 && w.nativeChatWanted() {
		if !w.isTmuxActive() {
			args, briefingEnv, dir, err = w.prepareMarshalChatMCP(ctx, provider, root, args, briefingEnv, dir)
			if err != nil {
				dir.remove()
				dir = nil
				return "", w.marshalMCPLaunchFailed(ctx, provider, err)
			}
		}
		out, err := w.launchNativeChat(ctx, provider, root, binary, args, briefingEnv, dir, watch)
		if err == nil {
			// The native chat owns the briefing directory now.
			dir = nil
			return out, nil
		}
		// The Marshal's chat is drawn by Marshal or not at all: no window and
		// no terminal of the provider's own opens in its place.
		dir.remove()
		return "", err
	}
	if w.isTmuxActive() {
		isChat := len(marshalBrief) > 0
		if !isChat && watch != nil && watch.consume != nil {
			prevConsume := watch.consume
			watch.consume = func(tr importer.SessionTranscript) error {
				if tr.SessionID != "" {
					w.tmuxMu.Lock()
					if a := w.tmuxActiveWins[provider]; a != nil {
						a.sessionID = tr.SessionID
					}
					w.tmuxMu.Unlock()
				}
				return prevConsume(tr)
			}
		}
		// This entry point serves operator commands, startup sessions and conversation selection.
		// Runtime-dispatched workers instead enter app.NativeTaskDriver.
		return w.runNativeAgentInTmux(ctx, nativeLaunchOperator, provider, label, root, binary, args, briefingEnv, dir, watch, peers, chStream, view, briefingNotes, isChat)
	}

	if len(marshalBrief) > 0 {
		args, err = w.prepareUnleasedNativePlanningLaunch(ctx, provider, root, args, dir)
		if err != nil {
			return "", err
		}
		args, briefingEnv, dir, err = attachCodexMarshalRelay(provider, root, args, briefingEnv, dir)
		if err != nil {
			return "", marshalNotStarted(provider, err)
		}
	}
	// Direct TTY takeover runs the same provider-auth preflight as the tmux
	// path. An unsigned-in provider refuses before MARSHAL surrenders the
	// terminal, so the operator sees the "not signed in" message instead of a
	// provider login prompt MARSHAL cannot watch: the child owns the terminal
	// directly, so there is no captured pane output to inspect on exit.
	var operatorArgs []string
	if original, ok := ctx.Value(nativeRequestedArgsKey{}).([]string); ok {
		operatorArgs = original
	}
	if !shouldSkipAuthPreflight(operatorArgs, args) {
		if err := w.preflightProviderAuth(ctx, provider, binary, briefingEnv); err != nil {
			return "", err
		}
		dir = w.denyRootToCodex(provider, root, args, briefingEnv, dir)
	}

	resume := w.SuspendTerminal()
	defer resume()
	// The Marshal model takes a moment to start under its briefing. Show the
	// MARSHAL wordmark while it does, so the person sees MARSHAL taking the
	// helm rather than a pause. It plays only for the Marshal launch, which is
	// the one that carries a briefing.
	if len(marshalBrief) > 0 {
		animate := w.theme.AnimationEnabled && w.terminal != nil && w.terminal.IsTerminal()
		playMarshalSplash(os.Stdout, w.theme, animate)
		// The Marshal is presented as MARSHAL, never as the model behind it, so
		// this line does not name the provider the way a plain native session
		// does.
		fmt.Fprintln(os.Stdout, "MARSHAL · the Marshal is planning with you · conversation and tool calls become candidates for operator memory review · exit to return to MARSHAL")
	} else {
		fmt.Fprintf(os.Stdout, "MARSHAL · native %s · conversation and tool calls become candidates for operator memory review · exit to return to MARSHAL\n", label)
	}
	for _, note := range briefingNotes {
		if note != "" {
			fmt.Fprintf(os.Stdout, "MARSHAL · %s\n", RedactContent(note, nil))
		}
	}
	// Published on every pass so a long session shows capture working rather
	// than only reporting once it is over.
	publishStatus := func() {
		status := liveStatus{Imported: imported, Delivered: view.Count(), LastSync: time.Now().UTC()}
		if syncErr != nil {
			status.Error = syncErr.Error()
		}
		// A status file that cannot be written is not worth failing a session
		// over, and the session's own result already reports capture errors.
		_ = writeLiveStatus(root, provider, status)
	}
	publishStatus()

	launch := model.CommandSpec{Path: binary, Args: args}
	if len(marshalBrief) > 0 {
		launch, err = confineMarshalLaunch(ctx, provider, root, w.marshalChatPolicy(ctx), binary, args)
		if err != nil {
			return "", marshalNotStarted(provider, err)
		}
	}
	cmd := exec.CommandContext(ctx, launch.Path, launch.Args...)
	cmd.WaitDelay = 100 * time.Millisecond
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(workerenv.Host(os.Environ()), briefingEnv...)
	cleanup, err := workerlaunch.Start(cmd)
	if err != nil {
		return "", fmt.Errorf("start native %s: %w", label, err)
	}
	w.nativeProvider = provider
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		cleanup()
		done <- err
	}()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case runErr := <-done:
			if runErr == nil && isAuthLoginSubcommand(operatorArgs) {
				w.providerSignInCompleted(provider)
			}
			if err := watch.sync(); err != nil {
				syncErr = err
			}
			for _, pw := range peers {
				if err := pw.sync(); err != nil {
					syncErr = joinNativeSyncError(syncErr, err)
				}
			}
			drainChannel()
			publishStatus()
			// The command is what the operator types, which for agy is not
			// the provider's long name.
			command := provider
			if provider == "antigravity" {
				command = antigravityBinary
			}
			result := fmt.Sprintf("%s exited. %d message(s) proposed for operator memory review.\n/%s continue resumes; /%s new starts a new session.", label, imported, command, command)
			if delivered := view.Count(); delivered > 0 {
				result += fmt.Sprintf("\n%d channel entr%s from other agents were shown to this session.", delivered, plural(delivered, "y", "ies"))
			}
			for _, note := range briefingNotes {
				if note != "" {
					result += "\n" + note
				}
			}
			if syncErr != nil {
				result += "\nMemory capture incomplete:\n" + syncErr.Error()
			}
			return result, runErr
		case <-ticker.C:
			if len(marshalBrief) > 0 {
				w.observeMarshalProposalFiles(root)
			}
			// OpenCode's public history API is a CLI export backed by the same
			// database the child is using. Export once the child exits; polling it
			// here can delay interactive input and contend with the live session.
			// Antigravity is different: its conversation databases are read
			// read-only and SQLite serves readers under WAL, so polling them costs
			// the running child nothing.
			if capturesLive(provider) {
				if _, err := watch.syncLive(ctx, ""); err != nil {
					syncErr = err
				}
			}
			for _, pw := range peers {
				if _, err := pw.syncLive(ctx, ""); err != nil {
					syncErr = joinNativeSyncError(syncErr, err)
				}
			}
			drainChannel()
			publishStatus()
		}
	}
}

// sessionMemoryConsume is the memory capture of a native launch: own for the
// launched session's history, peer for other providers' live sessions. The
// Marshal's own chat (marshalChat) is not captured (marshalChatMemoryConsume).
func (w *Workspace) sessionMemoryConsume(ctx context.Context, rt *app.Runtime, marshalChat bool, imported *int) (own, peer func(importer.SessionTranscript) error) {
	peer = w.nativeMemoryConsume(ctx, rt, imported)
	if marshalChat {
		return marshalChatMemoryConsume, peer
	}
	return peer, peer
}

// nativeMemoryConsume is a native session's history capture: each transcript
// becomes a session-memory candidate for review, counted into imported.
func (w *Workspace) nativeMemoryConsume(ctx context.Context, rt *app.Runtime, imported *int) func(importer.SessionTranscript) error {
	counted := map[string]int{}
	return func(tr importer.SessionTranscript) error {
		records, dropped, err := rt.ProposeContinuation(context.WithoutCancel(ctx), tr)
		if err != nil {
			return err
		}
		*imported += countProposedMessages(records, func(id string) (model.MemoryLifecycle, bool) {
			existing, err := rt.Store().GetMemoryV2(ctx, rt.ProjectID(), id)
			if err != nil {
				return "", false
			}
			return existing.Lifecycle, true
		}, counted)
		if dropped {
			w.mu.Lock()
			w.state.LastOutput = "Secrets were dropped from captured history."
			w.mu.Unlock()
			w.addNote("Secrets were dropped from captured history.", false)
		}
		return nil
	}
}

// marshalChatMemoryConsume is the Marshal chat's own memory capture: none. The
// Marshal's chat is the conversation it is having now, not earlier work, and
// its review would go to that same Marshal, which leaves it unanswered and puts
// "did not review a memory imported from an earlier chat" in Activity on a
// brand-new project. The transcript still reaches the shared channel and the
// proposal reader, which wrap this consumer.
func marshalChatMemoryConsume(importer.SessionTranscript) error { return nil }

// countProposedMessages counts the captured messages newly proposed for
// review. A session is one episode record whose episode_messages grows as
// turns arrive; counted remembers the last count seen per record.
func countProposedMessages(records []model.MemoryRecordV2, lifecycle func(id string) (model.MemoryLifecycle, bool), counted map[string]int) int {
	added := 0
	for _, rec := range records {
		if lc, ok := lifecycle(rec.ID); ok && lc != model.MemoryCandidate {
			continue
		}
		n := 1
		switch v := rec.ExtMeta["episode_messages"].(type) {
		case int:
			n = v
		case float64:
			n = int(v)
		}
		if n > counted[rec.ID] {
			added += n - counted[rec.ID]
			counted[rec.ID] = n
		}
	}
	return added
}

// joinNativeSyncError keeps a repeated polling failure from filling the result
// pane with the same diagnostic every two seconds. The first occurrence stays
// visible; distinct failures are still reported.
func joinNativeSyncError(existing, next error) error {
	if next == nil {
		return existing
	}
	if existing == nil {
		return next
	}
	if strings.Contains(existing.Error(), next.Error()) {
		return existing
	}
	return errors.Join(existing, next)
}

// hasOperatorPrompt reports whether argv already carries the operator's own
// opening prompt. Appending a briefing after one would hand the CLI a second
// positional, so prompt-channel injection stands down instead.
func hasOperatorPrompt(args []string) bool {
	for _, arg := range args {
		if arg == "--" || arg == "--prompt" || strings.HasPrefix(arg, "--prompt=") ||
			arg == "--prompt-interactive" || arg == "-i" || strings.HasPrefix(arg, "--prompt-interactive=") {
			return true
		}
	}
	return false
}

func nativeUsesModelPreference(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "-m" || arg == "--model" || strings.HasPrefix(arg, "--model=") || arg == "-p" || arg == "--profile" {
			return false
		}
	}
	// These configuration aliases open sessions too, so they inherit the
	// project model preference just like a bare /codex session.
	if len(args) == 2 && (args[0] == "--sandbox" || args[0] == "-c" && args[1] == `web_search="disabled"`) {
		return true
	}
	return len(args) == 0 || oneOf(args[0], "--", "resume", "fork", "--search")
}

// The Marshal plans, so Codex gets high effort unless the owner selected an
// effort through /effort, launch arguments or a named Codex profile. This is
// per launch: ordinary Codex sessions and the owner's config stay as they are.
func marshalChatEffortArgs(provider, root string, args []string, effort string) []string {
	if canonicalNeutralProvider(provider) != "codex" || codexConfigOverrides(args, "model_reasoning_effort") || codexArgsHave(args, "-p", "--profile") {
		return args
	}
	if effort == "" {
		effort = "high"
	}
	return insertBeforeKickoff("codex", root, args, []string{"-c", fmt.Sprintf("model_reasoning_effort=%q", effort)})
}

func (w *Workspace) marshalChatEffortArgs(ctx context.Context, provider, root string, args []string) ([]string, error) {
	return w.marshalChatLaunchArgs(ctx, provider, root, args, "")
}

// marshalChatLaunchArgs pins the planner's model and applies its effort.
func (w *Workspace) marshalChatLaunchArgs(ctx context.Context, provider, root string, args []string, preferred string) ([]string, error) {
	id := canonicalNeutralProvider(provider)
	if id == "opencode" {
		w.recordRoleModelWarning("planner", id, nativeModelArg(args))
	}
	if id == "agy" {
		// A current reading with every agy model family spent covers the
		// model the chat would run too: refuse rather than start a chat
		// that fails at its first turn.
		if qs, ok := w.usageQuotas(); ok {
			for _, q := range qs {
				if q.Provider == "agy" && agyEveryFamilySpent(q, time.Now()) {
					return nil, errors.New(agyEveryFamilySpentRefusal)
				}
			}
		}
	}
	var ownEffort string
	if id == "claude" || id == "codex" || id == "agy" {
		ownModel, effort, err := w.marshalOwnChoice(ctx, provider)
		if err != nil {
			return nil, err
		}
		ownEffort = effort
		explicit := nativeModelArg(args)
		if explicit != "" {
			w.recordRoleModelWarning("planner", id, explicit)
		} else {
			explicit = firstSet(ownModel, preferred, w.preferredMarshalModel(ctx, provider))
			preferred := marshalDefaultModels[id]
			if id == "agy" {
				preferred = agyMarshalModel(ctx)
			}
			model, err := w.runtime.SelectMarshalRoleModel(ctx, "planner", id, explicit, preferred)
			if err != nil {
				w.RecordActivity(err.Error())
				return nil, err
			}
			w.recordRoleModelWarning("planner", id, explicit)
			args = insertBeforeKickoff(provider, root, args, []string{"--model", model})
		}
	}

	if id == "claude" && ownEffort != "" && chatEffortArg(args) == "" {
		// The Marshal's own effort (marshal-effort), unless the launch
		// names one itself.
		args = insertBeforeKickoff(provider, root, args, []string{"--effort", ownEffort})
	}
	if id != "codex" || codexConfigOverrides(args, "model_reasoning_effort") || codexArgsHave(args, "-p", "--profile") {
		return args, nil
	}
	var effort string
	if w.runtime != nil {
		preference, err := w.runtime.CodexModelPreference(ctx)
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			return nil, err
		}
		effort = preference.Effort
	}
	if ownEffort != "" {
		// The Marshal's own effort (marshal-effort) comes before /effort.
		effort = ownEffort
	}
	return marshalChatEffortArgs(provider, root, args, effort), nil
}

type nativeHistoryWatch struct {
	live       nativehistory.LiveScan
	authorized func(string) bool
	chatFile   func(string) bool
	claude     bool
	// openCodeRun is set for OpenCode's SQLite-backed history. Its public CLI
	// supplies JSON exports, so MARSHAL never reads the database or depends on
	// its private schema. The adapter selects visible conversation fields.
	openCodeRun func(args ...string) ([]byte, error)
	// openCodeDB is the store read while a session is open. The CLI export
	// above remains what runs at exit and stays the source of record.
	openCodeDB string
	// antigravity is set for agy's per-conversation SQLite history, which is
	// read directly and read-only: agy has no export command. The adapter
	// takes only fields observed to carry visible conversation and tool
	// evidence, and never reads the model's reasoning.
	antigravity          bool
	antigravitySummaries string
	// captureTools records tool calls and their results alongside conversation,
	// so a later session can see what the agent actually ran and changed rather
	// than only what it said about it.
	captureTools       bool
	dir, root          string
	codexAdditionalCWD string
	indexPath          string
	indexDirty         bool
	indexSaved         bool
	seen               map[string]string
	// resume is where the last sync stopped in each Claude history. It
	// outlives the Capture built for each sync, so a live chat's growing
	// history is read from there rather than decoded from the start every
	// second: that re-decoding of a tens-of-megabytes chat kept a core busy.
	resume         *nativehistory.Resume
	consume        func(importer.SessionTranscript) error
	observeSession func(importer.SessionTranscript) error
}

func newNativeHistoryWatch(dir, root string) *nativeHistoryWatch {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	return &nativeHistoryWatch{dir: dir, root: filepath.Clean(root), seen: make(map[string]string), resume: nativehistory.NewResume()}
}

func (w *nativeHistoryWatch) syncLive(ctx context.Context, bound string) (bool, error) {
	capture, err := w.sharedCapture()
	if err != nil {
		return false, err
	}
	ran, err := capture.SyncLive(ctx, &w.live, bound)
	if ran {
		w.indexSaved, w.indexDirty = capture.IndexState()
	}
	return ran, err
}

func (w *nativeHistoryWatch) sync() error {
	capture, err := w.sharedCapture()
	if err != nil {
		return err
	}
	err = capture.Sync(context.Background())
	w.indexSaved, w.indexDirty = capture.IndexState()
	return err
}

func (w *nativeHistoryWatch) sharedCapture() (*nativehistory.Capture, error) {
	provider := nativehistory.Codex
	if w.claude {
		provider = nativehistory.Claude
	}
	if w.openCodeRun != nil {
		provider = nativehistory.OpenCode
	}
	if w.antigravity {
		provider = nativehistory.Antigravity
	}
	return nativehistory.NewAt(provider, w.dir, w.root,
		nativehistory.WithAuthorize(w.authorized), nativehistory.WithChatFile(w.chatFile),
		nativehistory.WithCodexAdditionalCWD(w.codexAdditionalCWD),
		nativehistory.WithCaptureTools(w.captureTools), nativehistory.WithIndex(w.indexPath),
		nativehistory.WithSeen(w.seen), nativehistory.WithIndexState(w.indexSaved, w.indexDirty), nativehistory.WithResume(w.resume),
		nativehistory.WithConsume(w.consume), nativehistory.WithObserveSession(w.observeSession),
		nativehistory.WithOpenCodeRun(w.openCodeRun), nativehistory.WithOpenCodeDB(w.openCodeDB),
		nativehistory.WithAntigravitySummaries(w.antigravitySummaries))
}

func (w *nativeHistoryWatch) loadIndex() error {
	capture, err := w.sharedCapture()
	if err != nil {
		return err
	}
	if err := capture.LoadIndex(); err != nil {
		return err
	}
	w.seen = capture.SeenIndex()
	w.indexSaved, w.indexDirty = capture.IndexState()
	return nil
}

// newPeerHistoryWatch builds a watcher for another agent's history.
//
// Each provider keeps its history its own way, and the watcher has to be built
// for the one it is reading: Claude and Codex write files under a directory,
// Antigravity keeps a SQLite database per conversation. A provider that cannot
// be read while it runs has no peer watcher at all — its work reaches the
// channel when its own session ends.
func newPeerHistoryWatch(peer, root string) (*nativeHistoryWatch, error) {
	if !capturesLive(peer) {
		return nil, fmt.Errorf("%s is not read while it runs", peer)
	}
	switch peer {
	case "antigravity":
		return newAntigravityHistoryWatch(root)
	case "opencode":
		dbPath, err := openCodeDBPath()
		if err != nil {
			return nil, err
		}
		watch := newNativeHistoryWatch(filepath.Dir(dbPath), root)
		watch.openCodeDB = dbPath
		return watch, nil
	}
	dir, err := providerHistoryDir(peer, root)
	if err != nil {
		return nil, err
	}
	watch := newNativeHistoryWatch(dir, root)
	watch.claude = peer == "claude"
	return watch, nil
}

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

// trustedTerminalRelayBinary resolves the program that shows a session the
// owner opened, independently of the provider's PATH. Project executables must
// never become trusted relay code. Workers do not use it.
func trustedTerminalRelayBinary() (string, error) {
	for _, path := range []string{"/usr/bin/socat", "/bin/socat", "/opt/homebrew/bin/socat", "/usr/local/bin/socat"} {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		info, err := os.Stat(resolved)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0022 == 0 && info.Mode().Perm()&0111 != 0 {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("trusted terminal relay unavailable")
}

// hostRelayCommand is the command a hosting pane runs to show the terminal
// behind socket.
func hostRelayCommand(ctx context.Context, socket string) ([]string, error) {
	relay, err := trustedTerminalRelayBinary()
	if err != nil {
		return nil, err
	}
	argv := []string{relay, "STDIO,raw,echo=0", "UNIX-CONNECT:" + socket}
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
	if isChat {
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

// saveAgentRecord writes the record of a window the owner opened.
func saveAgentRecord(root, session string, a *activeTmuxAgent) error {
	record := agentRecord{Namespace: statepath.DirName, LaunchOrigin: a.launchOrigin, ExecutionRunID: a.executionRunID, CanonicalTaskID: a.canonicalTaskID, RunID: a.runID, Project: tmux.ProjectHash(root), Session: session, ID: a.id, Role: a.role, TaskID: a.taskID, Provider: a.provider, Label: a.label, Window: a.window, Pane: a.paneID, PanePID: a.pid, Supervisor: a.supervisor, Outcome: a.state}
	if a.briefingDir != nil && a.briefingDir.codexRule != "" {
		record.CodexRule = filepath.Base(a.briefingDir.codexRule)
	}
	return app.SaveNativeAgentRecord(root, session, record)
}
func (w *Workspace) stopAgent(a *activeTmuxAgent) error {
	w.tmuxMu.Lock()
	a = copyAgentLocked(a)
	w.tmuxMu.Unlock()
	if a.hostOwned {
		return w.stopWorker(a.id)
	}
	if a.role == "marshal-chat" {
		return fmt.Errorf("Marshal chat cannot be stopped as a worker")
	}
	if a.driver != nil && a.handle != nil {
		return a.driver.Cancel(a.handle)
	}
	return driver.StopRecovered(a.supervisor)
}
func (w *Workspace) retainAndCloseAgent(ctx context.Context, a *activeTmuxAgent, root, outcome string) error {
	if a.hostOwned {
		// Its transport keeps the output and the record of a worker.
		return nil
	}
	w.revokeProposalMCP(a)
	a.cleanupMu.Lock()
	if a.cleaned {
		a.cleanupMu.Unlock()
		return nil
	}
	if a.cleaning {
		a.cleanupMu.Unlock()
		return fmt.Errorf("cleanup for %s is already in flight", a.id)
	}
	a.cleaning = true
	a.cleanupMu.Unlock()
	defer func() { a.cleanupMu.Lock(); defer a.cleanupMu.Unlock(); a.cleaning = false }()
	w.tmuxMu.Lock()
	pane, id := a.paneID, a.id
	runID := a.runID
	if runID == "" {
		runID = a.executionRunID
	}
	launchID := a.mcpLaunchID
	if launchID == "" {
		launchID = a.paneID
	}
	actor := a.provider
	w.tmuxMu.Unlock()
	if strings.TrimSpace(pane) == "" {
		return fmt.Errorf("agent %s has no pane target", id)
	}
	evidence, err := tmux.CapturePaneJoined(ctx, pane)
	missing := false
	if err != nil {
		// A failed capture alone is not proof of death. Only a successful
		// inventory can retire an absent immutable pane without new evidence.
		panes, listErr := tmux.ListPanes(ctx, w.tmuxSession)
		if listErr != nil {
			return fmt.Errorf("capture evidence for %s: %w", id, err)
		}
		missing = true
		for _, p := range panes {
			if p.PaneID == pane {
				missing = false
				break
			}
		}
		if !missing {
			return fmt.Errorf("capture evidence for %s: %w", id, err)
		}
	} else {
		if _, err = writeRuntimeEvidence(root, id, evidence, runtimeEvidenceMeta{
			RunID:    runID,
			LaunchID: launchID,
			Event:    "agent-retain:" + outcome,
			Source:   "tmux-identity",
			Actor:    actor,
		}); err != nil {
			return fmt.Errorf("retain evidence for %s: %w", id, err)
		}
	}
	w.tmuxMu.Lock()
	a.state = outcome
	snapshot, session := copyAgentLocked(a), w.tmuxSession
	w.tmuxMu.Unlock()
	err = saveAgentRecord(root, session, snapshot)
	if err != nil {
		return fmt.Errorf("record stop/completion for %s: %w", id, err)
	}
	// Route ended provider shortcuts through the centre's normal launcher.
	// The same project table is used by the centre, chat and native panes.
	if key := providerFKey(a.provider); key != "" && id == a.provider {
		w.tmuxMu.Lock()
		target := w.marshalTarget()
		w.tmuxMu.Unlock()
		if err = tmux.BindWindowKey(ctx, target, statepath.Name+"-keys-"+tmux.ProjectHash(root), key, "send-keys", "-t", target, key); err != nil {
			return fmt.Errorf("reset provider shortcut for %s: %w", id, err)
		}
	}
	if !missing {
		if err = tmux.KillPane(ctx, pane); err != nil {
			return err
		}
	}
	a.cleanupMu.Lock()
	a.cleaned = true
	a.cleanupMu.Unlock()
	w.tmuxMu.Lock()
	if w.tmuxActiveWins[id] == a {
		delete(w.tmuxActiveWins, id)
	}
	cancel := a.cancel
	w.tmuxMu.Unlock()
	cleanupMarshalMCP(a.briefingDir)
	if missing && cancel != nil {
		cancel()
	}
	if missing {
		w.RecordActivity(fmt.Sprintf("%s pane closed externally; earlier evidence retained.", id))
	}
	return nil
}

// showWorkers puts the running workers, which have no window, where the
// commands and views of this package look for them.
func (w *Workspace) showWorkers(workers []app.NativeTaskView, survivors []agentRecord) (changed bool) {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	if w.tmuxActiveWins == nil {
		w.tmuxActiveWins = make(map[string]*activeTmuxAgent)
	}
	shown := map[string]bool{}
	show := func(r agentRecord) *activeTmuxAgent {
		shown[r.ID] = true
		a := w.tmuxActiveWins[r.ID]
		if a == nil || a.supervisor != r.Supervisor {
			a = &activeTmuxAgent{}
			w.tmuxActiveWins[r.ID] = a
		}
		changed = changed || a.state != r.Outcome
		a.hostOwned, a.readOnly = true, true
		a.id, a.role, a.launchOrigin = r.ID, r.Role, r.LaunchOrigin
		a.taskID, a.provider, a.runID, a.label, a.state = r.TaskID, r.Provider, r.RunID, r.Label, r.Outcome
		a.supervisor, a.executionRunID, a.canonicalTaskID = r.Supervisor, r.ExecutionRunID, r.CanonicalTaskID
		return a
	}
	for _, r := range survivors {
		show(r)
	}
	for _, view := range workers {
		a := show(view.Record)
		a.driver, a.handle = view.Driver, view.Handle
	}
	for id, a := range w.tmuxActiveWins {
		if a.hostOwned && !shown[id] {
			delete(w.tmuxActiveWins, id)
			changed = true
		}
	}
	return changed
}

// StopAllWorkers terminates all worker agent windows and process groups while keeping MARSHAL intact.
// Decision 9: One key stops all workers but never the Marshal (and never the Marshal planning chat).
func (w *Workspace) StopAllWorkers(ctx context.Context) string {
	w.cancelGovernedDispatches()
	w.governedDispatchWG.Wait()
	w.tmuxMu.Lock()
	workers := false
	for _, agent := range w.tmuxActiveWins {
		workers = workers || agent.hostOwned
	}
	w.tmuxMu.Unlock()
	// Only sessions in a window need tmux to be stopped.
	if !workers && !w.isTmuxActive() {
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

// activeWorkerAgentLocked is the session a view command acts on. Workers have
// no window to show.
func (w *Workspace) activeWorkerAgentLocked() *activeTmuxAgent {
	if w.nativeProvider != "" {
		if a, ok := w.tmuxActiveWins[w.nativeProvider]; ok && a.role != "marshal-chat" && a.paneID != "" {
			return a
		}
	}
	for _, a := range w.tmuxActiveWins {
		if a.role != "marshal-chat" && a.paneID != "" {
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
		if a.role == "marshal-chat" || a.launchOrigin == nativeLaunchOperator || a.paneID == "" {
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
