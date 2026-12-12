package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/nativehistory"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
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
		if !w.isTmuxActive() && !errors.Is(err, chattransport.ErrUnqualified) {
			return "", err
		}
		// Startup failed before any owner message was sent. Use visible paste fallback.
		fallback := "provider terminal fallback"
		if w.isTmuxActive() {
			fallback = "tmux paste fallback"
		}
		w.RecordActivity("Structured chat unavailable; transport: " + fallback + ": " + err.Error())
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
		// Runtime-dispatched workers instead enter tmuxTaskDriver.Launch.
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

	command := append([]string{binary}, args...)
	if len(marshalBrief) > 0 {
		command, err = confineMarshalCommandFor(ctx, provider, root, w.marshalChatPolicy(ctx), command)
		if err != nil {
			return "", marshalNotStarted(provider, err)
		}
	}
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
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
				if err := watch.sync(); err != nil {
					syncErr = err
				}
			}
			for _, pw := range peers {
				if err := pw.sync(); err != nil {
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

// marshalChatLaunchArgs adds the Marshal chat's model and effort to a launch.
// The order is one rule, here only: what the launch names itself, then the
// Marshal's own model and effort (marshal-model, marshal-effort), then the
// model chosen with /model select (preferred, when the caller already read
// it for this launch) and the effort chosen with /effort, then the
// provider's default. The own model and effort come from one read of the
// settings; when that read fails the chat is not started, because starting
// it on a default the owner did not choose would be a silent change.
func (w *Workspace) marshalChatLaunchArgs(ctx context.Context, provider, root string, args []string, preferred string) ([]string, error) {
	id := canonicalNeutralProvider(provider)
	var ownEffort string
	// The chat runs the model the owner chose for this provider, the one the
	// Board names: before this, a chosen Claude or Codex model reached the
	// label only and the chat ran the CLI's own default. OpenCode takes its
	// model through its launch config (openCodeSessionEnv). A launch that
	// names a model or a Codex profile keeps it.
	switch id {
	case "claude", "codex":
		ownModel, effort, err := w.marshalOwnChoice(ctx, provider)
		if err != nil {
			return nil, err
		}
		ownEffort = effort
		switch {
		case argsNameModel(args) || (id == "codex" && codexArgsHave(args, "-p", "--profile")):
		case ownModel != "":
			args = insertBeforeKickoff(provider, root, args, []string{"--model", ownModel})
		case preferred != "":
			args = append([]string{"--model", preferred}, args...)
		default:
			chosen := w.preferredMarshalModel(ctx, provider)
			if chosen == "" {
				// Nobody chose a model: claude plans on opus and codex on
				// gpt-6.2-sol when the installed CLI offers them.
				chosen = marshalDefaultModel(ctx, provider)
			}
			if chosen != "" {
				args = insertBeforeKickoff(provider, root, args, []string{"--model", chosen})
			}
		}
	}
	if id == "claude" && ownEffort != "" && chatEffortArg(args) == "" {
		// The Marshal's own effort (marshal-effort), unless the launch
		// names one itself.
		args = insertBeforeKickoff(provider, root, args, []string{"--effort", ownEffort})
	}
	if id == "agy" {
		// The agy Marshal runs Gemini 4 Neon (marshal_chat_model.go).
		out, defaulted := withAgyMarshalModel(ctx, root, args)
		if defaulted {
			// Which family agy's own default runs is unknown, but a current
			// reading with every family spent covers it too: refuse rather
			// than start a chat that fails at its first turn.
			if qs, ok := w.usageQuotas(); ok {
				for _, q := range qs {
					if q.Provider == "agy" && agyEveryFamilySpent(q, time.Now()) {
						return nil, errors.New(agyDefaultModelSpent)
					}
				}
			}
			w.RecordActivity(agyDefaultModelNote)
		}
		return out, nil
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
