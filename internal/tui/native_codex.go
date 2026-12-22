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

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/nativehistory"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/statepath"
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

func (w *Workspace) runNativeCodex(ctx context.Context, args []string) (string, error) {
	return w.runNativeAgent(ctx, "codex", args)
}

// runNativeAgent opens the Marshal's chat when it is given the Marshal's
// protocol. Without it the words are the owner's own for this provider.
func (w *Workspace) runNativeAgent(ctx context.Context, provider string, args []string, marshalBrief ...string) (string, error) {
	if len(marshalBrief) == 0 {
		return w.openProviderCommand(ctx, provider, args)
	}
	return w.openMarshal(ctx, provider, args, marshalBrief[0])
}

// openMarshal prepares the Marshal's launch and opens its chat.
func (w *Workspace) openMarshal(ctx context.Context, provider string, args []string, protocol string) (result string, resultErr error) {
	if provider == "opencode" {
		return "", marshalNotStarted(provider, errors.New(providerspec.OpenCodeWorkerOnly))
	}
	args = app.NormalizeProviderArgs(provider, args)
	if !oneOf(provider, "claude", "codex", "antigravity") {
		return "", fmt.Errorf("unsupported native provider %q", provider)
	}
	label := providerDisplayName(provider)
	root := w.providerRoot()
	if w.nativeChatActive() {
		// One Marshal: the native chat already holds the conversation.
		return "Marshal chat is open in the Board (native). m talks to it.", nil
	}
	if w.executionHost != nil {
		if _, err := w.executionHost.NativeTransport().NativeChat(provider); err == nil {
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

	binaryName := canonicalNeutralProvider(provider)
	binary, err := project.FindBinary(binaryName)
	if err != nil {
		return "", fmt.Errorf("%w; Install %s and make %s available on PATH, then retry", err, label, binaryName)
	}
	if err := app.ObserveProviderDialect(ctx, provider).Check(app.ProviderArgOperation(provider, args), true); err != nil {
		return "", err
	}
	args, refusal, _ := checkNativePassthroughSafety(provider, args)
	if refusal != "" {
		return refusal, nil
	}
	if w.terminal == nil || !w.terminal.IsTerminal() {
		return "", fmt.Errorf("native %s requires an interactive terminal; open marshal tui in a terminal, then retry", label)
	}
	plannerHome, err := w.plannerCodexHome(ctx, provider, root)
	if err != nil {
		return "", marshalNotStarted(provider, err)
	}
	watch, err := w.marshalHistoryWatch(provider, root, plannerHome)
	if err != nil {
		return "", err
	}
	// preferredModel is the /model select model the launch would take; the
	// Marshal's own model comes before it (marshalChatLaunchArgs).
	var preferredModel string
	if source := w.controlSource(); source != nil {
		if authority, ok := source.Authority.(*runtimeControlAuthority); ok {
			watch.consume = marshalChatMemoryConsume
			if provider == "codex" && nativeUsesModelPreference(args) {
				preferredModel, _ = authority.SelectedCodexModel(ctx)
			} else if provider == "claude" && claudeUsesModelPreference(args) {
				preferredModel, _ = authority.SelectedClaudeModel(ctx)
			}
		}
	}
	if watch.consume == nil {
		return "", fmt.Errorf("native %s memory capture requires an attached runtime; open marshal tui in an initialized project (marshal init), then retry", label)
	}

	// The shared channel: what this chat does goes into it as it happens, and
	// what the others did while it was closed is rendered before it starts. An
	// unreadable file means the default, because a missing preference is not a
	// decision.
	peers, _ := loadChannelConfig(root)
	if stream, err := openStream(root); err != nil {
		w.logTUIError("open the channel", err)
	} else {
		if peers.joins(provider) {
			watch.consume = func(tr importer.SessionTranscript) error { return publishNativeTranscript(stream, provider, tr) }
		}
		if err := drainInbox(root, provider, stream); err != nil {
			w.logTUIError("read the channel", err)
		}
	}

	// A provider that reads instructions from files gets a directory of
	// MARSHAL's own for this launch.
	var dir *briefingDir
	opened := false
	defer func() {
		if !opened {
			dir.remove()
		}
	}()
	deliver := func(briefing string, channel injectChannel) error {
		if channel != injectMarshalDir {
			updated, _, err := applyBriefing(provider, root, args, briefing, channel)
			if err == nil {
				args = updated
			}
			return err
		}
		if dir == nil {
			if dir, err = newBriefingDir(root, provider); err != nil {
				dir = nil
				return err
			}
		}
		_, err := dir.add(briefing)
		return err
	}
	channel, _ := resolveInjectChannel(provider, loadInjectChannel(root))
	// Briefings no longer go into the project's AGENTS.md or CLAUDE.md unless
	// the person chose that channel, so a block an earlier version left there
	// is removed rather than going stale in their repository.
	if channel != injectProjectDoc {
		if _, err := clearProjectDocBlock(root); err != nil {
			w.logTUIError("remove the old memory block", err)
		}
	}
	if channel != injectOff {
		inboxNote := inboxBriefingNote(root, provider) + marshalInboxBriefingNote()
		briefing, err := w.crossAgentBriefing(ctx, provider)
		switch {
		case err != nil:
		case strings.TrimSpace(briefing) == "":
			err = deliver(briefingHeader+inboxNote, channel)
		case channel == injectPrompt && hasOperatorPrompt(args):
		default:
			err = deliver(briefing+inboxNote, channel)
		}
		if err != nil {
			// A chat with no briefing is not a broken one.
			w.logTUIError("brief the Marshal", err)
		}
	}
	if args, err = w.marshalChatLaunchArgs(ctx, provider, root, args, preferredModel); err != nil {
		return "", marshalNotStarted(provider, err)
	}
	// The protocol is mandatory and must never become a conversation turn.
	if hiddenChannel(provider) == injectOff || strings.TrimSpace(protocol) == "" {
		return "", marshalNotStarted(provider, fmt.Errorf("%s has no hidden instruction channel", label))
	}
	if err := scrubMarshalInboxes(root); err != nil {
		return "", marshalNotStarted(provider, fmt.Errorf("retained briefing cleanup failed: %w", err))
	}
	resume, _ := loadChatBinding(root).plannerSessionFor(provider, root, plannerHome, w.marshalChatPolicy(ctx))
	if err := deliver(w.marshalContinuityBriefing(root, protocol)+chatHandoffBlock(root, provider, resume == ""), hiddenChannel(provider)); err != nil {
		return "", marshalNotStarted(provider, fmt.Errorf("hidden instruction delivery failed: %w", err))
	}
	// No opening turn is appended: the chat opens empty and waits for the
	// person.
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
	args, env, err := dir.launch(args)
	if err != nil {
		return "", marshalNotStarted(provider, fmt.Errorf("hidden instruction delivery failed: %w", redactedCause{err}))
	}
	env = plannerCodexEnv(env, plannerHome)
	// A free Manual chat keeps the owner's own Codex approval and sandbox
	// settings (freeManualChatArgs).
	own := w.manualChatFree(ctx) && !marshalChatArgsConfined(provider, args)
	if args, env, dir, err = configureMarshalMCPWith(provider, root, args, env, dir, "marshal", "", own); err == nil {
		args, env, dir, err = w.prepareMarshalChatMCP(ctx, provider, root, args, env, dir)
	}
	if err != nil {
		return "", w.marshalMCPLaunchFailed(ctx, provider, err)
	}
	// The Marshal's chat is drawn by Marshal or not at all: no window and no
	// terminal of the provider's own opens in its place.
	out, err := w.launchNativeChat(ctx, provider, root, binary, args, env, dir, watch)
	opened = err == nil // the chat owns the briefing directory now
	return out, err
}

// marshalHistoryWatch follows the history that the provider keeps of the
// Marshal's chat.
func (w *Workspace) marshalHistoryWatch(provider, root, plannerHome string) (*nativeHistoryWatch, error) {
	var watch *nativeHistoryWatch
	if provider == "antigravity" {
		var err error
		if watch, err = newAntigravityHistoryWatch(root); err != nil {
			return nil, err
		}
	} else {
		history, err := nativehistory.HistoryDir(nativehistory.Provider(provider), root)
		if err != nil {
			return nil, err
		}
		if plannerHome != "" {
			history = filepath.Join(plannerHome, "sessions")
		}
		watch = newNativeHistoryWatch(history, root)
		watch.claude = provider == "claude"
	}
	if w.runtime != nil {
		w.guardHistoryWatch(watch, provider)
	}
	watch.captureTools = true
	watch.indexPath = filepath.Join(root, statepath.DirName, provider, "history-index.json")
	if err := watch.loadIndex(); err != nil {
		w.logTUIError("read the history index", err)
	}
	if provider == "antigravity" {
		if err := watch.prepareAntigravityDirectLaunch(nil); err != nil {
			w.logTUIError("prepare the history", err)
		}
	}
	return watch, nil
}

// drainInbox renders what flowed past in the channel while this agent was
// closed, and moves its place in it.
func drainInbox(root, provider string, stream *stream) error {
	view, err := openInboxView(root, provider, true)
	if err != nil {
		return err
	}
	positions, err := loadCursors(root)
	if err != nil {
		return err
	}
	entries, err := stream.since(positions[provider])
	if err != nil || len(entries) == 0 {
		return err
	}
	if err := refreshInboxView(root, view, stream); err != nil {
		return err
	}
	positions[provider] = entries[len(entries)-1].Seq
	return saveCursors(root, positions)
}

func (w *Workspace) stopAgent(a *activeTmuxAgent) error {
	if a.role == "marshal-chat" {
		return fmt.Errorf("Marshal chat cannot be stopped as a worker")
	}
	return w.stopWorker(a.id)
}

// StopAllWorkers stops every worker and never the Marshal, its chat or a
// conversation of the owner's own.
func (w *Workspace) StopAllWorkers(ctx context.Context) string {
	w.cancelGovernedDispatches()
	w.governedDispatchWG.Wait()
	w.tmuxMu.Lock()
	var targets []*activeTmuxAgent
	for _, agent := range w.tmuxActiveWins {
		if agent.role != "marshal-chat" {
			targets = append(targets, agent)
		}
	}
	w.tmuxMu.Unlock()
	if len(targets) == 0 {
		return "No active worker sessions to stop. MARSHAL remains active."
	}
	var stopped, failures []string
	for _, agent := range targets {
		if err := w.stopAgent(agent); err != nil {
			failures = append(failures, agent.label+": "+err.Error())
			continue
		}
		stopped = append(stopped, agent.label)
	}
	if len(failures) > 0 {
		return "Some workers could not be stopped: " + strings.Join(failures, "; ")
	}
	return fmt.Sprintf("Stopped all worker sessions (%s). MARSHAL remains active.", strings.Join(stopped, ", "))
}

const viewUsage = "Usage: /view [console | board | classic | chat | worker | show <claude|codex|opencode|agy|chat|marshal> | hide | takeover]"

// handleViewCommand implements the /view command family. All views are drawn by
// this terminal itself.
func (w *Workspace) handleViewCommand(ctx context.Context, args []string) (string, error) {
	if len(args) == 0 {
		return viewUsage, nil
	}
	sub, rest := strings.ToLower(args[0]), args[1:]
	switch sub {
	case "chat":
		return w.handleViewChat(ctx, rest)
	case "console", "board", "classic":
		if len(rest) == 0 {
			return w.selectTerminalView(ctx, sub)
		}
	case "focus", "marshal", "hide", "others":
		w.hideHandSession()
		return "View: showing MARSHAL.", nil
	case "side-by-side", "split", "follow", "follow-active", "readonly", "view-only":
		return "/view " + sub + " belonged to windows of the providers, which Marshal no longer opens. Workers and their output are in the Board; /takeover <worker> goes on with one yourself.", nil
	case "worker", "active":
		if len(w.liveWorkers()) == 0 {
			return "No worker is running.", nil
		}
		return "Workers are in the Board: choose one there to read its output. /takeover <worker> stops it and goes on with it yourself.", nil
	case "show":
		if len(rest) == 0 {
			return viewUsage, nil
		}
		switch target := strings.ToLower(rest[0]); target {
		case "marshal":
			w.hideHandSession()
			return "View: showing MARSHAL.", nil
		case "chat":
			w.hideHandSession()
			return w.handleViewChat(ctx, nil)
		case "codex", "claude", "opencode", "agy", "antigravity":
			return w.openHandSession(ctx, target, handOpen{})
		}
	case "takeover":
		return w.handleTakeoverCommand(ctx, rest...)
	}
	return viewUsage, nil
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
