package tui

// The provider terminal is the default for Marshal chat.
// /view chat native explicitly selects structured chat. The native chat is
// docked at the left edge exactly where the tmux dock sits, so the owner
// rule "the Marshal chat is always docked and visible" holds in both modes.
//
// The provider binary is launched with flags only (chattransport). Its
// permission prompts reach the operator only through the Board inbox and
// are answered only through decidePermission, which records the same
// PERMISSION_DECIDED audit as every other inbox decision.

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/nativehistory"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// chatAsker is the transport side of the permission broker.
type chatAsker interface {
	Ask(context.Context, chattransport.PermissionAsk) (chattransport.Decision, error)
}

type nativeChatState struct {
	launch           string
	launchGeneration uint64
	mu               sync.Mutex
	view             chat.View
	tr               chattransport.Transport
	hostSend         func(context.Context, chattransport.Turn) error
	hostDecide       func(context.Context, chattransport.PermissionAsk, chattransport.Decision) error
	provider         string
	root             string
	model            string
	args             []string
	historyPath      string
	status           string
	dir              *briefingDir
	cleanup          func()
	cancel           context.CancelFunc
	asks             map[string]chattransport.PermissionAsk // inbox request key → ask
	watch            *nativeHistoryWatch
	syncing          atomic.Bool

	// runGrants are the operator's "allow for run" (A) answers: run id and
	// tool name. Like the run egress allowlist they are keyed by the run and
	// die with it; a later run asks again.
	runGrants map[string]bool
	// sessionGrants are the owner's A answers in the default edition's
	// Manual mode, keyed by sessionGrantKey: like the provider CLI's own
	// "always allow", they last for this chat session only.
	sessionGrants map[string]bool
	// rootTool is the latest tool call whose command would run as root.
	rootTool string

	wanted atomic.Bool // /view chat native, cached from the project setting

	// turnID and turnOwner name the message that started the Marshal's
	// current turn and whether the owner wrote it. A chat order or stage
	// (manualOrderMCP) acts only in a turn the owner started; a decision
	// request, notice or wake the runtime sent never authorizes one.
	turnID           string
	turnOwner        bool
	turnDropTarget   string
	turnMergeTargets []app.MarshalChatMergeTarget
	// turnRunning: a turn was sent to the provider and has not ended (no
	// result or exit event yet). held contains Manual notices and review
	// requests waiting for that turn to end.
	turnRunning bool
	held        []heldNativeNotice
	loaded      atomic.Bool
}

// Seams: tests replace the probe and the transport with fakes so no real
// provider session ever starts.
var (
	nativeChatProbe      = app.ProbeNativeChat
	nativeChatTransport  = app.NewNativeChatTransport
	nativeChatHistoryDir = func(root string) (string, error) {
		return nativehistory.HistoryDir(nativehistory.Claude, root)
	}
)

// chatViewSetting is the per-project setting key: "native" or "tmux".
const chatViewSetting = "tui-chat-view"

func loadChatView(root string) string {
	if root == "" || statepath.CheckPath(root, statepath.Path(root, chatViewSetting)) != nil {
		return "tmux"
	}
	data, err := os.ReadFile(statepath.Path(root, chatViewSetting))
	if err == nil && strings.TrimSpace(string(data)) == "native" {
		return "native"
	}
	return "tmux"
}

func saveChatView(root, mode string) error {
	if root == "" {
		return errors.New("no project is open")
	}
	path := statepath.Path(root, chatViewSetting)
	if err := statepath.CheckPath(root, path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(mode+"\n"), 0o600)
}

// nativeChatWanted reports the operator's chat view choice.
func (w *Workspace) nativeChatWanted() bool {
	if !w.chat.loaded.Load() {
		w.chat.wanted.Store(loadChatView(w.providerRoot()) == "native")
		w.chat.loaded.Store(true)
	}
	return w.chat.wanted.Load()
}

func (w *Workspace) nativeChatActive() bool {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.tr != nil
}

// nativeChatShown reports whether this frame docks the native chat: it is
// running and the Board (not /view classic) owns the screen.
func (w *Workspace) nativeChatShown() bool {
	w.mu.RLock()
	classic := w.boardClassic
	w.mu.RUnlock()
	return !classic && w.nativeChatActive()
}

// nativeChatBound reports the native launch bound to dir, for the proposal
// lease. It must not be called with chat.mu held by the caller.
func (w *Workspace) nativeChatBound(dir *briefingDir, provider string) (string, bool) {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if w.chat.tr == nil || dir == nil || w.chat.dir != dir || canonicalNeutralProvider(w.chat.provider) != provider {
		return "", false
	}
	return w.chat.tr.SessionID(), true
}

func (w *Workspace) nativeMarshalChatSession() (string, bool) {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if !w.nativeChatLiveLocked() {
		return "", false
	}
	return w.chat.tr.SessionID(), true
}

func (w *Workspace) nativeChatAsker() chatAsker {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	a, _ := w.chat.tr.(chatAsker)
	return a
}

// setClaudeMCPServerEnv sets (or with value "" removes) one variable of the
// MARSHAL MCP server in this launch's Claude MCP configuration.
func setClaudeMCPServerEnv(dir *briefingDir, key, value string) error {
	if dir == nil {
		return errors.New("Marshal MCP briefing directory unavailable")
	}
	path := filepath.Join(dir.path, "claude_mcp.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	servers, _ := cfg["mcpServers"].(map[string]any)
	server, _ := servers["marshal"].(map[string]any)
	if server == nil {
		return errors.New("Marshal MCP server config unavailable")
	}
	env, _ := server["env"].(map[string]any)
	if env == nil {
		env = map[string]any{}
	}
	if value == "" {
		delete(env, key)
	} else {
		env[key] = value
	}
	server["env"] = env
	data, err = json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// chatProcessEnv is the provider's environment: the TUI's own without the
// tmux client variables (the Marshal must never reach MARSHAL's tmux), plus
// the launch's briefing variables.
func chatProcessEnv(extra []string) []string { return app.NativeChatProcessEnv(extra) }

// launchNativeChat starts the native chat with the launch runNativeAgent
// prepared. An ErrUnqualified error means nothing was changed and the
// caller keeps the tmux chat.
func (w *Workspace) launchNativeChat(ctx context.Context, provider, root, binary string, args, env []string, dir *briefingDir, watch *nativeHistoryWatch) (string, error) {
	provider = canonicalNeutralProvider(provider)
	if w.executionHost != nil {
		if existing, err := w.executionHost.NativeTransport().NativeChat(provider); err == nil {
			sessionID := existing.SessionID()
			if provider == "codex" && watch != nil {
				if _, err := w.prepareChatHistoryWatch(root, watch, sessionID); err != nil {
					w.RecordActivity("Marshal chat history: " + err.Error())
				}
			}
			w.clearChatFailure()
			w.attachNativeChat(existing, root, dir, watch, nil, loadNativeChatHistory(root, sessionID, 200), "Session "+shortID(sessionID)+" resumed.", false, provider)
			w.notePendingNativeChat(existing)
			w.kickDock()
			w.requestRepaint()
			return "Marshal chat: native, docked on the left of the Board. m talks to it; Esc returns to the Board.", nil
		} else if !errors.Is(err, model.ErrNotFound) {
			return "", err
		}
	}
	if err := nativeChatProbe(ctx, provider, binary); err != nil {
		return "", err
	}
	tr, err := nativeChatTransport(provider)
	if err != nil {
		return "", err
	}
	// Both launch paths put Durable around the provider.
	tr = tapConsoleThread(tr)
	closeBroker := func() {}
	const key = "MARSHAL_CHAT_PERMISSION_CONFIG"
	if provider == "claude" {
		brokerPath, closeFn, err := w.startChatPermissionBroker(root)
		if err != nil {
			return "", err
		}
		closeBroker = closeFn
		if err := setClaudeMCPServerEnv(dir, key, brokerPath); err != nil {
			closeBroker()
			return "", err
		}
	}
	// From here the launch belongs to the native chat; the tmux chat, if a
	// surviving one is still running, must not answer as a second Marshal.
	if err := w.stopTmuxChat(ctx); err != nil {
		_ = setClaudeMCPServerEnv(dir, key, "")
		closeBroker()
		return "", marshalNotStarted(provider, fmt.Errorf("the tmux chat could not be closed: %w", err))
	}
	// The chat opens with no turn of its own: an opening cue a saved launch
	// of an earlier version still carries is dropped, never sent.
	args = dropMarshalCue(provider, args)
	saved := loadChatBinding(root)
	policy := w.marshalChatPolicy(ctx)
	resume, historyPath := saved.plannerSessionFor(provider, root, codexHomeFromEnv(root, env), policy)
	var baseline []string
	if watch != nil {
		if baseline, err = w.prepareChatHistoryWatch(root, watch, resume); err != nil {
			w.RecordActivity("Marshal chat history: " + err.Error())
		}
	}
	dir = w.denyRootToCodex(provider, root, args, env, dir)
	running := false
	defer func() {
		if !running {
			dir.removeCodexRule()
		}
	}()
	var durable *chattransport.Durable
	if w.executionHost != nil {
		cleanup := func() { closeBroker(); dir.remove() }
		durable, _, err = w.executionHost.NativeTransport().LaunchNativeChat(ctx, provider, tr, chattransport.Session{Binary: binary, Dir: root, Args: args, Env: chatProcessEnv(env), SessionID: resume}, cleanup)
	} else {
		if err := tr.Start(ctx, chattransport.Session{Binary: binary, Dir: root, Args: args, Env: chatProcessEnv(env), SessionID: resume}); err != nil {
			_ = setClaudeMCPServerEnv(dir, key, "")
			closeBroker()
			if errors.Is(err, chattransport.ErrUnqualified) {
				return "", err
			}
			return "", marshalNotStarted(provider, fmt.Errorf("%w", err))
		}
		outboxPath := statepath.Path(root, "chat-outbox.json")
		if err := statepath.CheckPath(root, outboxPath); err != nil {
			_ = tr.Close()
			closeBroker()
			return "", err
		}
		durable, err = chattransport.Persisted(tr, outboxPath)
		if err != nil {
			_ = tr.Close()
			closeBroker()
			return "", err
		}

	}
	if err != nil {
		_ = setClaudeMCPServerEnv(dir, key, "")
		closeBroker()
		return "", err
	}
	running = true
	tr = durable
	history := loadNativeChatHistory(root, resume, 200)

	note := ""
	if resume != "" {
		note = "Session " + shortID(resume) + " resumed."
	} else {
		note = "Session opened."
	}
	runID := saved.RunID
	if m := w.marshalSession(); m != nil {
		m.mu.Lock()
		if m.runID != "" {
			runID = m.runID
		}
		m.mu.Unlock()
	}
	// Save the launch before pumping events that bind its new conversation ID.
	if err := saveChatBinding(root, chatBinding{Provider: provider, Binary: binary, Env: plannerCodexEnv(nil, codexHomeFromEnv(root, env)), SessionID: resume, HistoryPath: historyPath, HistoryBaseline: baseline, RunID: runID, Confinement: chatLaunchConfinement(policy, provider, args)}); err != nil {
		w.RecordActivity("Marshal chat binding: " + err.Error())
	}
	w.clearChatFailure()
	// Nothing is sent on the person's behalf: the model's first turn is the
	// answer to the first message they type.
	w.attachNativeChat(tr, root, dir, watch, closeBroker, history, note, false, append([]string{provider}, args...)...)
	w.notePendingNativeChat(durable)
	w.activateNativeProposalMCP(dir)
	w.ensureMarshalDraftWatch(root, provider, runID)
	w.kickDock()
	w.requestRepaint()
	return "Marshal chat: native, docked on the left of the Board. m talks to it; Esc returns to the Board.", nil
}

func (w *Workspace) notePendingNativeChat(durable *chattransport.Durable) {
	durable.OnAbandon = func(turn chattransport.Turn) {
		w.chat.mu.Lock()
		provider := w.chat.provider
		w.chat.mu.Unlock()
		text := fmt.Sprintf("Your earlier message %q may not have reached %s; it was not resent.", chattransport.OneLine(nativeChatVisibleText(turn.Text), 120), provider)
		w.RecordActivity("Abandoned pending chat message " + turn.ID + ": " + text)
		w.chatNote(chat.Note, text)
	}
	if pending := durable.Pending(); pending != nil {
		w.chat.mu.Lock()
		delivered := false
		for _, entry := range w.chat.view.Entries() {
			if entry.Role == chat.You && entry.MessageID == pending.ID {
				delivered = true
				break
			}
		}
		w.chat.mu.Unlock()
		if delivered {
			if err := durable.Resolve(pending.ID); err != nil {
				w.RecordActivity("Reconcile pending chat: " + err.Error())
			}
			return
		}
		w.chatNote(chat.Note, fmt.Sprintf("Your saved message %q has unconfirmed delivery. To resend, check provider history, then type it again; /view chat pending shows its saved text.", chattransport.OneLine(nativeChatVisibleText(pending.Text), 120)))
	}
}

// attachNativeChat makes tr the docked chat and starts its pumps.
func (w *Workspace) attachNativeChat(tr chattransport.Transport, root string, dir *briefingDir, watch *nativeHistoryWatch, cleanup func(), history []chat.Entry, note string, thinking bool, launch ...string) {
	provider := "claude"
	var args []string
	if len(launch) > 0 {
		provider, args = launch[0], launch[1:]
	}
	pumps, cancel := context.WithCancel(context.Background())
	instance := w.workspaceInstanceID()
	w.chat.mu.Lock()
	w.chat.launchGeneration++
	w.chat.launch = fmt.Sprintf("%s:%d", instance, w.chat.launchGeneration)
	w.chat.tr, w.chat.provider, w.chat.root, w.chat.dir = tr, provider, root, dir
	w.chat.turnID, w.chat.turnOwner, w.chat.turnMergeTargets = "", false, nil
	w.chat.turnRunning, w.chat.held = false, nil
	w.chat.hostSend = nil
	w.chat.hostDecide = nil
	w.chat.cleanup, w.chat.cancel, w.chat.watch = cleanup, cancel, watch
	w.chat.asks = map[string]chattransport.PermissionAsk{}
	w.chat.model, w.chat.status = "", "live"
	w.chat.args, w.chat.historyPath = args, ""
	w.chat.view = chat.View{}
	for _, e := range history {
		w.chat.view.Append(e)
		switch e.Role {
		case chat.Marshal:
			w.noteMarshalText(e.Text, e.At)
		case chat.You:
			w.markMarshalAnswered()
		}
	}
	if note != "" {
		w.chat.view.Append(chat.Entry{Role: chat.Note, At: time.Now(), Text: note})
	}
	w.chat.view.SetThinking(thinking)
	w.chat.mu.Unlock()
	w.startBackground(pumps, func(ctx context.Context) { w.pumpChatEvents(ctx, tr) })
	w.startBackground(pumps, func(ctx context.Context) { w.pumpChatPermissions(ctx, tr) })
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

var nativeSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// loadNativeChatHistory reads the resumed session's conversation from the
// provider's own native history, which is where the transcript persists.
func loadNativeChatHistory(root, sessionID string, limit int) []chat.Entry {
	if !nativeSessionID.MatchString(sessionID) {
		return nil
	}
	dir, err := nativeChatHistoryDir(root)
	if err != nil {
		return nil
	}
	f, err := os.Open(filepath.Join(dir, sessionID+".jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []chat.Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		var identity struct {
			UUID string `json:"uuid"`
		}
		_ = json.Unmarshal(sc.Bytes(), &identity)
		tr, err := (importer.ClaudeJSONLAdapter{}).Decode(sc.Bytes())
		if err != nil || (tr.SessionID != "" && tr.SessionID != sessionID) {
			continue
		}
		for _, m := range tr.Messages {
			if strings.TrimSpace(m.Content) == "" || (m.Kind != "" && m.Kind != "text") {
				continue
			}
			role := chat.Marshal
			if m.Role == "user" {
				if strings.HasPrefix(strings.TrimSpace(m.Content), strings.TrimSpace(marshalNotePrefix)) {
					// A runtime notice: Activity carried it as one line.
					continue
				}
				role = chat.You
			} else if m.Role != "assistant" {
				continue
			}
			at := m.Timestamp
			if !at.IsZero() {
				at = at.Local()
			}
			visible := nativeChatVisibleText(m.Content)
			if role == chat.You && visible != m.Content {
				role = chat.Note
			}
			out = append(out, chat.Entry{Role: role, At: at, Text: visible, MessageID: identity.UUID})
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func (w *Workspace) pumpChatEvents(ctx context.Context, tr chattransport.Transport) {
	events := tr.Events()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-events:
			if !ok {
				return
			}
			w.applyChatEvent(e, tr)
		}
	}
}

func failedToolReason(text string, knownSecrets []string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		decoder := json.NewDecoder(strings.NewReader(text))
		var payload json.RawMessage
		if decoder.Decode(&payload) == nil {
			text = text[decoder.InputOffset():]
		}
		_, text, _ = strings.Cut(text, "\n")
	}
	reason := firstLine(text)
	if reason == "" || strings.HasPrefix(reason, "{") || strings.HasPrefix(reason, "[") ||
		strings.HasPrefix(reason, "```") || json.Valid([]byte(reason)) {
		return "failed"
	}
	if summary := chattransport.OneLine(firstLine(providerDiagnostic(text, knownSecrets)), 160); summary != "" {
		return summary
	}
	return "failed"
}

// applyChatEvent feeds one event to the widget and repaints only when the
// widget changed: an idle chat costs no frames.
func (w *Workspace) applyChatEvent(e chattransport.Event, source ...chattransport.Transport) {
	now := time.Now()
	var toolFailure string
	if e.IsError || e.Kind == chattransport.EventError || e.Kind == chattransport.EventExit {
		w.mu.RLock()
		knownSecrets := w.state.KnownSecrets
		w.mu.RUnlock()
		if e.Kind == chattransport.EventToolResult {
			toolFailure = failedToolReason(e.Text, knownSecrets)
		} else {
			e.Text = providerDiagnostic(e.Text, knownSecrets)
		}
	}
	w.chat.mu.Lock()
	if w.chat.tr == nil || len(source) > 0 && source[0] != w.chat.tr {
		w.chat.mu.Unlock()
		return
	}
	v := &w.chat.view
	before := v.Version()
	turnEnded, rootRefused := false, false
	switch e.Kind {
	case chattransport.EventSession:
		w.chat.model, w.chat.status = e.Model, "live"
	case chattransport.EventTextDelta:
		v.SetThinking(true)
		v.Delta(now, e.MessageID, e.Text)
	case chattransport.EventText:
		v.Final(now, e.MessageID, e.Text)
	case chattransport.EventToolUse:
		v.ToolUse(now, e.ToolID, e.ToolName, "")
		if isShellPermissionTool(e.ToolName) && commandRunsAsRoot(e.ToolInput) {
			w.chat.rootTool = e.ToolID
		}
	case chattransport.EventToolResult:
		// The CLI's own deny rule refuses such a command without asking
		// Marshal, so the owner is told here. A refusal Marshal answered
		// itself is already in Activity.
		if e.ToolID != "" && e.ToolID == w.chat.rootTool {
			w.chat.rootTool = ""
			if e.IsError && strings.Contains(strings.ToLower(e.Text), "denied") {
				rootRefused = true
				toolFailure = marshal.RootCommandRefusal
			}
		}
		v.ToolResult(e.ToolID, toolFailure, e.IsError)
	case chattransport.EventResult:
		v.EndTurn()
		if e.IsError {
			v.Append(chat.Entry{Role: chat.Error, At: now, Text: e.Text})
		}
		turnEnded = true
		w.chat.turnRunning = false
	case chattransport.EventError:
		w.chat.status = "provider error; /view chat tmux for paste fallback"
		v.Append(chat.Entry{Role: chat.Error, At: now, Text: e.Text})
	case chattransport.EventExit:
		v.EndTurn()
		w.chat.status = "exited; /view chat tmux for paste fallback"
		if e.IsError {
			w.chat.status = "failed · " + e.Text
		}
		v.Append(chat.Entry{Role: chat.Note, At: now, Text: e.Text + "; the next message resumes the session."})
		turnEnded = true
		w.chat.turnRunning = false
	}
	if turnEnded {
		w.chat.turnMergeTargets = nil
	}
	var release *heldNativeNotice
	for turnEnded && len(w.chat.held) > 0 {
		next := w.chat.held[0]
		w.chat.held = w.chat.held[1:]
		if next.delivery == nil || next.delivery.Err() == nil {
			release = &next
			break
		}
	}
	changed := v.Version() != before
	root, watch, provider, tr := w.chat.root, w.chat.watch, w.chat.provider, w.chat.tr
	var bindingErr error
	if (e.Kind == chattransport.EventSession || e.Kind == chattransport.EventResult) && e.SessionID != "" {
		saved := loadChatBinding(root)
		if saved.SessionID != e.SessionID || saved.Provider != provider {
			if saved.Provider != provider || saved.PaneID != "" {
				saved = chatBinding{RunID: saved.RunID}
			}
			saved.Provider, saved.SessionID, saved.HistoryPath = provider, e.SessionID, ""
			bindingErr = saveChatBinding(root, saved)
		}
		changed = changed || e.Kind == chattransport.EventSession
	}
	w.chat.mu.Unlock()
	if rootRefused {
		w.RecordActivity(marshal.RootCommandRefusal)
	}
	if bindingErr != nil {
		w.RecordActivity("Marshal chat binding: " + bindingErr.Error())
	}
	if release != nil {
		w.releaseHeldNotice(tr, *release)
	}
	if turnEnded {
		w.architectureRequests.turnEnded(e.TurnID)
	}
	if e.IsError && (e.Kind == chattransport.EventExit || e.Kind == chattransport.EventResult) {
		if durable, ok := tr.(*chattransport.Durable); ok {
			if pending := durable.Pending(); pending != nil && pending.ID == e.TurnID && pending.Owner {
				w.restoreStructuredTurn(*pending, e.Text)
			}
		}
	}
	if e.Kind == chattransport.EventExit && e.IsError {
		w.setChatFailure("Structured chat failed: " + e.Text)
		w.startBackground(w.workers.context(), func(ctx context.Context) {
			if w.isTmuxActive() {
				if _, err := w.fallbackNativeChat(ctx); err != nil {
					w.setChatFailure("Structured chat failed: " + e.Text + ". Paste fallback could not start: " + err.Error())
				}
			}
		})
	}
	if e.Kind == chattransport.EventText {
		w.noteMarshalText(e.Text, now) // the Web Board's "The Marshal says"
	}
	if turnEnded && root != "" {
		w.observeMarshalProposalFiles(root)
	}
	if turnEnded && watch != nil && w.chat.syncing.CompareAndSwap(false, true) {
		// The provider wrote the turn to its native history; capture it the
		// way the tmux chat's monitor does, once per turn, never on a timer.
		go func() {
			defer w.chat.syncing.Store(false)
			if err := watch.sync(); err != nil {
				w.RecordActivity("Marshal chat history: " + err.Error())
			}
		}()
	}
	if changed {
		w.requestRepaint()
	}
}

func (w *Workspace) restoreStructuredTurn(turn chattransport.Turn, reason string) {
	w.postUI(w.workers.context(), func() {
		notice := "Delivery is unconfirmed. Check chat history before resending. /view chat pending shows the saved text."
		if w.composer != nil && w.composer.Text() == "" {
			w.composer.SetText(turn.Text)
			w.say.open.Store(true)
			w.focusNativeChat(false)
			notice = "Your message is back in the Board input. " + notice
		}
		w.RecordActivity(notice)
	})
	for _, echo := range w.sayEchoList() {
		if echo.turnID == turn.ID {
			echo.State, echo.Why = sayFailed, reason
			w.sayNote(echo)
			break
		}
	}
}

func (w *Workspace) chatNote(role chat.Role, text string) {
	w.chat.mu.Lock()
	w.chat.view.Append(chat.Entry{Role: role, At: time.Now(), Text: text})
	w.chat.mu.Unlock()
	w.requestRepaint()
}

func (w *Workspace) pumpChatPermissions(ctx context.Context, tr chattransport.Transport) {
	perms := tr.Permissions()
	for {
		select {
		case <-ctx.Done():
			return
		case ask, ok := <-perms:
			if !ok {
				return
			}
			w.routeChatAsk(ask)
		}
	}
}

// chatAskRequest is the inbox request for one provider permission ask.
func (w *Workspace) chatAskRequest(ask chattransport.PermissionAsk) permission.Request {
	runID := ""
	if m := w.marshalSession(); m != nil {
		m.mu.Lock()
		runID = m.runID
		m.mu.Unlock()
	}
	tool := chattransport.OneLine(ask.ToolName, 40)
	object := tool
	if s := chattransport.OneLine(ask.Summary, 100); s != "" {
		object += " " + s
	}
	provider := ask.Provider
	if provider == "" {
		provider = "claude"
	}
	return permission.Request{
		Kind:            app.MarshalToolPermissionKind,
		Object:          object,
		Scope:           "this tool call",
		Who:             "Marshal (" + provider + ")",
		Reason:          "The Marshal asked to run " + tool + " in the native chat.",
		RunID:           runID,
		ApprovalBinding: chattransport.OneLine(ask.ID, 80),
	}
}

// nativeChatPane names the native chat where a decision request records the
// tmux pane it was typed into.
const nativeChatPane = "native:marshal-chat"

// nativeChatDecisionTarget is the provider of the running native chat.
func (w *Workspace) nativeChatDecisionTarget() (string, bool) {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if !w.nativeChatLiveLocked() {
		return "", false
	}
	return w.chat.provider, true
}

// noteMarshalTurn records that message id, written by the owner or not,
// starts the Marshal's next turn. The returned revert restores the earlier
// turn when the message was not delivered and no later one replaced it.
func (w *Workspace) noteMarshalTurn(id string, owner bool, text ...string) (revert func()) {
	return w.noteChatTurn(id, owner, false, text)
}

// noteNativeTurn records the turn before Send, since a fast result can
// arrive before Send returns.
func (w *Workspace) noteNativeTurn(id string, owner bool, text string) (revert func()) {
	return w.noteChatTurn(id, owner, true, []string{text})
}

func (w *Workspace) noteChatTurn(id string, owner, native bool, text []string) (revert func()) {
	dropTarget := ""
	var mergeTargets []app.MarshalChatMergeTarget
	if owner && len(text) > 0 {
		if sentence, ok := parseManualSentence(text[0]); ok && sentence.op == "manual/drop" {
			if panel := w.marshalPanel(); panel != nil {
				dropTarget = panel.RunID + "/" + sentence.task
			}
		}
		mergeTargets = w.chatTurnMergeTargets(text[0])
	}
	return w.setChatTurn(id, owner, native, dropTarget, mergeTargets)
}

func (w *Workspace) setChatTurn(id string, owner, native bool, dropTarget string, mergeTargets []app.MarshalChatMergeTarget) (revert func()) {
	w.chat.mu.Lock()
	prevID, prevOwner, prevDrop, prevRunning := w.chat.turnID, w.chat.turnOwner, w.chat.turnDropTarget, w.chat.turnRunning
	prevMerge := w.chat.turnMergeTargets
	w.chat.turnID, w.chat.turnOwner, w.chat.turnDropTarget = id, owner, dropTarget
	w.chat.turnMergeTargets = mergeTargets
	if native {
		w.chat.turnRunning = true
	}
	w.chat.mu.Unlock()
	return func() {
		w.chat.mu.Lock()
		if w.chat.turnID == id {
			w.chat.turnID, w.chat.turnOwner, w.chat.turnDropTarget = prevID, prevOwner, prevDrop
			w.chat.turnMergeTargets = prevMerge
			if native {
				w.chat.turnRunning = prevRunning
			}
		}
		w.chat.mu.Unlock()
	}
}

type heldNativeNotice struct {
	turn     chattransport.Turn
	delivery context.Context
}

// holdNativeNotice keeps a runtime notice for the docked chat while a turn
// runs, for Manual mode or an architecture request. The notice is sent
// when the running turn ends, as the tmux chat waits for its idle prompt.
func (w *Workspace) holdNativeNotice(ctx context.Context, turn chattransport.Turn, delivery context.Context) bool {
	if turn.Owner || delivery == nil && !w.manualChatFree(ctx) {
		return false
	}
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if !w.chat.turnRunning {
		return false
	}
	w.chat.held = append(w.chat.held, heldNativeNotice{turn: turn, delivery: delivery})
	return true
}

// releaseHeldNotice sends one held runtime notice once the turn before it
// ended. A send that fails is reported like any notice the chat did not
// take.
func (w *Workspace) releaseHeldNotice(tr chattransport.Transport, notice heldNativeNotice) {
	if tr == nil {
		return
	}
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		if notice.delivery != nil && notice.delivery.Err() != nil {
			return
		}
		if err := w.sendNativeTurn(ctx, tr, notice.turn); err != nil {
			w.nativeChatSendFailed(tr)
			w.memoryAnswer("The Marshal chat did not take Marshal's notice: "+err.Error(), true)
		}
	})
}

// marshalTurnFromOwner reports whether the owner's own message started the
// Marshal's current turn. It is false until one is seen.
func (w *Workspace) marshalTurnFromOwner() bool {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.turnID != "" && w.chat.turnOwner
}

// ownerTurnMergeTarget accepts only a task bound from the owner's actual text.
func (w *Workspace) ownerTurnMergeTarget(name string) (app.MarshalChatMergeTarget, bool) {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	var match app.MarshalChatMergeTarget
	if w.chat.turnID == "" || !w.chat.turnOwner {
		return match, false
	}
	for _, target := range w.chat.turnMergeTargets {
		if name == target.RunID+"/"+target.TaskID {
			return target, true
		}
		if name == target.TaskID {
			if match.RunID != "" && match != target {
				return app.MarshalChatMergeTarget{}, false
			}
			match = target
		}
	}
	return match, match.RunID != ""
}

// endMarshalMergeTurn clears the merge binding when a pasted chat turn ends.
func (w *Workspace) endMarshalMergeTurn(id string) {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if w.chat.turnID == id {
		w.chat.turnMergeTargets = nil
	}
}

func (w *Workspace) nativeChatLiveLocked() bool {
	return w.chat.tr != nil && !strings.HasPrefix(w.chat.status, "exited") && !strings.HasPrefix(w.chat.status, "failed")
}

// deliverNativeChatTurn sends a runtime message (a decision request) to the
// native chat as one user turn, where the tmux chat would have it typed.
func (w *Workspace) deliverNativeChatTurn(ctx context.Context, text string) error {
	w.chat.mu.Lock()
	tr := w.chat.tr
	if tr != nil {
		w.chat.view.SetThinking(true)
	}
	w.chat.mu.Unlock()
	if tr == nil {
		return errors.New("the native Marshal chat is not running")
	}
	w.RecordActivity("Marshal is reviewing a request.")
	w.requestRepaint()
	err := w.sendNativeTurn(ctx, tr, chattransport.NewTurn(text))
	if err != nil {
		w.nativeChatSendFailed(tr)
	}
	return err
}

func runGrantKey(runID, tool string) string { return runID + "\x00" + tool }

// runGrantSource marks a decision taken by an earlier "allow for run".
const runGrantSource = "run grant; operator inbox action=A"

// sessionGrantSource marks a decision taken by an earlier Manual session
// grant. It is never the owner's own answer to the ask it decides.
const sessionGrantSource = "session grant; operator inbox action=A"

// rootRefusalSource marks the refusal of a command that would run as root. It
// is Marshal's own rule, never the owner's answer.
const rootRefusalSource = "marshal rule; no command runs as root"

// askShellCommand is a shell ask's command exactly as the provider will run
// it, from the tool input's "command" field.
func askShellCommand(ask chattransport.PermissionAsk) (string, bool) {
	var input struct {
		Command any `json:"command"`
	}
	if json.Unmarshal(ask.Input, &input) != nil {
		return "", false
	}
	switch c := input.Command.(type) {
	case string:
		return c, true
	case []any:
		parts := make([]string, 0, len(c))
		for _, p := range c {
			s, ok := p.(string)
			if !ok {
				return "", false
			}
			parts = append(parts, s)
		}
		return strings.Join(parts, " "), len(parts) > 0
	}
	return "", false
}

// askIsGitWrite reports a Git write in the ask's summary or, for a shell
// tool, in its full command (manualGrantGitWrite). Only the Manual session
// grants ask it.
func askIsGitWrite(ask chattransport.PermissionAsk) bool {
	if manualGrantGitWrite(ask.ToolName, ask.Summary) {
		return true
	}
	command, ok := askShellCommand(ask)
	return ok && manualGrantGitWrite(ask.ToolName, command)
}

// commandRunsAsRoot reports a command line that runs something as root, also
// through one of wrapperCommands (env sudo, bash -c 'sudo …').
func commandRunsAsRoot(command string) bool {
	return marshal.RunsAsRoot(command, func(program string) bool { return wrapperCommands[program] })
}

// askRunsAsRoot reports a shell ask whose command runs something as root. It
// reads the full command where the ask carries it: the summary is cut short.
func askRunsAsRoot(ask chattransport.PermissionAsk) bool {
	if !isShellPermissionTool(ask.ToolName) {
		return false
	}
	if command, ok := askShellCommand(ask); ok {
		return commandRunsAsRoot(command)
	}
	return commandRunsAsRoot(ask.Summary)
}

// pendingAskRunsAsRoot is askRunsAsRoot for the chat's open ask under key.
func (w *Workspace) pendingAskRunsAsRoot(key string) bool {
	w.chat.mu.Lock()
	ask, ok := w.chat.asks[key]
	w.chat.mu.Unlock()
	return ok && askRunsAsRoot(ask)
}

func isShellPermissionTool(tool string) bool {
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "bash", "shell", "exec_command", "local_shell", "run_shell_command", "run_terminal_command", "terminal":
		return true
	}
	return false
}

// routeChatAsk puts a provider permission ask in the Board inbox. It never
// goes through the permission queue, so it can never become a popup. A tool
// the operator allowed for this run is decided at once through the same
// canonical path, recorded as a run-grant decision.
func (w *Workspace) routeChatAsk(ask chattransport.PermissionAsk) {
	req := w.chatAskRequest(ask)
	key := req.Key()
	manualFree := w.manualChatFree(context.Background())
	w.chat.mu.Lock()
	if w.chat.tr == nil {
		w.chat.mu.Unlock()
		return
	}
	w.chat.asks[key] = ask
	if askRunsAsRoot(ask) {
		// Refused before any grant and never offered: there is nothing for
		// the owner to click.
		w.chat.mu.Unlock()
		w.startBackground(context.Background(), func(ctx context.Context) {
			if err := w.decidePermission(ctx, req, false, rootRefusalSource); err != nil {
				w.RecordActivity("Refusal not delivered: " + err.Error())
			}
		})
		return
	}
	if scope := sessionGrantFor(ask, w.chat.root); manualFree && scope.once == "" && w.chat.sessionGrants[scope.key] {
		// Manual: the owner's earlier "always allow" for a call like this
		// one decides it, as the provider's own CLI would. What the grant
		// does not cover (session_grant.go) asks again.
		w.chat.mu.Unlock()
		w.RecordActivity(req.Object + " allowed for this chat session.")
		source := fmt.Sprintf("%s; tool=%s", sessionGrantSource, chattransport.OneLine(ask.ToolName, 40))
		w.startBackground(context.Background(), func(ctx context.Context) {
			if err := w.decidePermission(ctx, req, true, source); err != nil {
				w.RecordActivity("Session grant not applied: " + err.Error())
			}
		})
		w.requestRepaint()
		return
	}
	if !manualFree && req.RunID != "" && w.chat.runGrants[runGrantKey(req.RunID, ask.ToolName)] {
		w.chat.mu.Unlock()
		w.RecordActivity(req.Object + " allowed for this run.")
		source := fmt.Sprintf("%s; run=%s; tool=%s", runGrantSource, req.RunID, chattransport.OneLine(ask.ToolName, 40))
		w.startBackground(context.Background(), func(ctx context.Context) {
			if err := w.decidePermission(ctx, req, true, source); err != nil {
				w.RecordActivity("Run grant not applied: " + err.Error())
			}
		})
		w.requestRepaint()
		return
	}
	// The ask itself is in the inbox and in Activity (below); it is not also a
	// chat message.
	w.chat.mu.Unlock()
	w.permissions.mu.Lock()
	if w.permissions.outstanding == nil {
		w.permissions.outstanding = map[string]bool{}
	}
	if !w.permissions.outstanding[key] {
		w.permissions.outstanding[key] = true
		w.permissions.inbox = append(w.permissions.inbox, req)
	}
	w.permissions.mu.Unlock()
	w.RecordActivity("Marshal permission request: " + req.Object)
	w.requestRepaint()
}

// answerNativeChatAsk sends an inbox decision, already recorded by
// decidePermission, back to the provider.
func (w *Workspace) answerNativeChatAsk(ctx context.Context, req permission.Request, allow bool, source string) error {
	manualFree := w.manualChatFree(ctx)
	w.chat.mu.Lock()
	ask, ok := w.chat.asks[req.Key()]
	delete(w.chat.asks, req.Key())
	tr := w.chat.tr
	verb := "denied"
	if allow {
		verb = "allowed"
	}
	// A is "allow for run": later asks for this tool in this run are
	// decided by the grant (and still audited one by one). In the default
	// edition's Manual mode it is "allow for this chat session" instead,
	// as the provider CLI's own "always allow" (sessionGrantFor).
	if ok && allow && strings.Contains(source, "; action=A;") {
		if manualFree {
			if scope := sessionGrantFor(ask, w.chat.root); scope.once != "" {
				verb = "allowed once (" + scope.once + ")"
			} else {
				if w.chat.sessionGrants == nil {
					w.chat.sessionGrants = map[string]bool{}
				}
				w.chat.sessionGrants[scope.key] = true
				verb = "allowed for this chat session"
			}
		} else if req.RunID != "" {
			if w.chat.runGrants == nil {
				w.chat.runGrants = map[string]bool{}
			}
			w.chat.runGrants[runGrantKey(req.RunID, ask.ToolName)] = true
			verb = "allowed for run " + req.RunID
		} else {
			verb = "allowed once (no run is open to scope it to)"
		}
	}
	outcome := ""
	if ok && !strings.HasPrefix(source, runGrantSource) && !strings.HasPrefix(source, sessionGrantSource) {
		outcome = chattransport.OneLine(ask.ToolName, 40) + " " + verb + " in the inbox."
	}
	rootRefused := ok && !allow && askRunsAsRoot(ask)
	if rootRefused {
		outcome = marshal.RootCommandRefusal
	}
	w.chat.mu.Unlock()
	if outcome != "" {
		w.RecordActivity(outcome)
	}
	w.requestRepaint()
	if !ok || tr == nil {
		return errors.New("the Marshal no longer waits for this permission")
	}
	msg := ""
	if !allow {
		msg = "Denied by the operator in the MARSHAL inbox."
		if i := strings.Index(source, "; reason="); i >= 0 {
			msg += " Reason: " + chattransport.OneLine(source[i+len("; reason="):], 300)
		}
		if rootRefused {
			msg = marshal.RootCommandRefusal
		}
	}
	return w.sendNativeDecision(ctx, tr, ask, chattransport.Decision{Allow: allow, Message: msg})
}

// stopNativeChat ends the native chat and withdraws its open inbox asks.
func (w *Workspace) stopNativeChat() { w.closeNativeChat(false) }

func (w *Workspace) closeNativeChat(detach bool) {
	w.chat.mu.Lock()
	tr, cancel, cleanup, dir, watch := w.chat.tr, w.chat.cancel, w.chat.cleanup, w.chat.dir, w.chat.watch
	keys := make(map[string]bool, len(w.chat.asks))
	for k := range w.chat.asks {
		keys[k] = true
	}
	w.chat.tr, w.chat.cancel, w.chat.cleanup, w.chat.dir, w.chat.watch, w.chat.asks = nil, nil, nil, nil, nil, nil
	// Grants die with the chat that was given them: a restarted chat (a
	// work-mode switch, a provider change) asks again.
	w.chat.runGrants, w.chat.sessionGrants = nil, nil
	if detach && w.executionHost != nil {
		// Keep the non-owning receiver projection for Board answers. The host
		// retains transport ownership; only this terminal's observers stop.
		w.chat.tr, w.chat.dir = tr, dir
	} else {
		w.chat.hostSend = nil
		w.chat.hostDecide = nil
	}
	w.chat.view.SetFocused(false)
	w.chat.mu.Unlock()
	if tr == nil {
		if w.executionHost != nil && !detach {
			_ = w.executionHost.NativeTransport().StopNativeChat()
		}
		return
	}
	if cancel != nil {
		cancel()
	}
	if w.executionHost != nil {
		if !detach {
			_ = w.executionHost.NativeTransport().StopNativeChat()
			w.revokeNativeProposalMCP(dir)
		}
	} else {
		_ = tr.Close()
		if cleanup != nil {
			cleanup()
		}
		w.revokeNativeProposalMCP(dir)
		dir.remove()
	}
	w.permissions.mu.Lock()
	w.permissions.inbox = slices.DeleteFunc(w.permissions.inbox, func(r permission.Request) bool { return keys[r.Key()] })
	for k := range keys {
		delete(w.permissions.outstanding, k)
	}
	w.permissions.mu.Unlock()
	if watch != nil && w.chat.syncing.CompareAndSwap(false, true) {
		if err := watch.sync(); err != nil {
			w.RecordActivity("Marshal chat history: " + err.Error())
		}
		w.chat.syncing.Store(false)
	}
	w.requestRepaint()
}

func (w *Workspace) stopTmuxChatGroup(ctx context.Context, chat *activeTmuxAgent) error {
	if w.executionHost != nil || chat.pid <= 1 || chat.pgid != chat.pid {
		return nil
	}
	panes, err := tmux.ListPanes(ctx, w.tmuxSession)
	if err != nil {
		return err
	}
	for _, pane := range panes {
		if pane.PaneID == chat.paneID && pane.PID != chat.pid {
			return errors.New("Marshal chat pane process changed")
		}
	}
	// tmux gives each launched pane its own session and process group.
	// Its recorded group remains ours while any of its members survive.
	return processgroup.StopOwnedGroup(chat.pgid, 500*time.Millisecond)
}

// stopTmuxChat closes the tmux chat the way /marshal model does when it
// replaces the provider: the monitor is joined first so recovery cannot
// respawn it.
func (w *Workspace) stopTmuxChat(ctx context.Context) error {
	w.tmuxMu.Lock()
	chatAgent := copyAgentLocked(w.tmuxActiveWins["marshal-chat"])
	w.tmuxMu.Unlock()
	if chatAgent == nil {
		return nil
	}
	if chatAgent.cancel != nil {
		chatAgent.cancel()
	}
	if chatAgent.doneChan != nil {
		select {
		case <-chatAgent.doneChan:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// A recovery already in progress may have updated the pane and PGID.
	w.tmuxMu.Lock()
	chatAgent = copyAgentLocked(w.tmuxActiveWins["marshal-chat"])
	w.tmuxMu.Unlock()
	if chatAgent == nil {
		return nil
	}
	if isPaneID(chatAgent.paneID) {
		if err := w.stopTmuxChatGroup(ctx, chatAgent); err != nil {
			return err
		}
		if err := tmux.KillPane(ctx, chatAgent.paneID); err != nil {
			panes, listErr := tmux.ListPanes(ctx, w.tmuxSession)
			if listErr != nil || slices.ContainsFunc(panes, func(p tmux.PaneInfo) bool { return p.PaneID == chatAgent.paneID }) {
				return err
			}
		}
	}
	if chatAgent.chatWatch != nil {
		if err := chatAgent.chatWatch.sync(); err != nil {
			w.logTUIError("save Marshal chat history", err)
		}
	}
	w.tmuxMu.Lock()
	delete(w.tmuxActiveWins, "marshal-chat")
	w.tmuxMu.Unlock()
	// The closed chat leaves no Enter or Escape waiting for the Board.
	releaseChatKeys(ctx, chatAgent.paneID, workspaceKeyTable(w.providerRoot()), dockKeyTable(w.providerRoot()))
	w.revokeProposalMCP(chatAgent)
	chatAgent.briefingDir.remove()
	w.kickDock()
	return nil
}

// fallbackNativeChat changes the active transport without turning an automatic
// failure into a permanent project preference. No pending turn is resent.
func (w *Workspace) fallbackNativeChat(ctx context.Context) (string, error) {
	w.stopNativeChat()
	w.chat.wanted.Store(false)
	defer w.chat.wanted.Store(true)
	if w.runtime != nil && w.isTmuxActive() {
		if _, err := w.marshalChat(context.WithValue(ctx, tmuxBackgroundLaunchKey{}, true)); err != nil {
			return "", err
		}
	}
	w.kickDock()
	return "Transport: tmux paste fallback.", nil
}

// handleViewChat is /view chat [native|tmux].
func (w *Workspace) handleViewChat(ctx context.Context, args []string) (string, error) {
	root := w.providerRoot()
	if len(args) == 0 {
		mode := "tmux"
		if w.nativeChatWanted() {
			mode = "native"
		}
		active := "tmux pane"
		if w.nativeChatActive() {
			active = "native widget"
		}
		return fmt.Sprintf("Chat view: %s (now showing the %s). /view chat native|tmux switches.", mode, active), nil
	}
	switch strings.ToLower(args[0]) {
	case "pending", "resolve":
		w.chat.mu.Lock()
		tr := w.chat.tr
		w.chat.mu.Unlock()
		d, ok := tr.(*chattransport.Durable)
		if !ok {
			path := statepath.Path(root, "chat-outbox.json")
			if err := statepath.CheckPath(root, path); err != nil {
				return "", err
			}
			var err error
			d, err = chattransport.Persisted(nil, path)
			if err != nil {
				return "", err
			}
			defer d.Close()
		}
		pending := d.Pending()
		pastes, err := pendingPasteIntents(root)
		if err != nil {
			return "", err
		}
		if args[0] == "pending" {
			var lines []string
			if pending != nil {
				lines = append(lines, "Pending message "+pending.ID+": "+pending.Text)
			}
			for _, turn := range pastes {
				lines = append(lines, "Pending paste "+turn.ID+": "+turn.Text)
			}
			if len(lines) == 0 {
				return "No pending chat message.", nil
			}
			return strings.Join(lines, "\n"), nil
		}
		if len(args) != 2 || !nativeSessionID.MatchString(args[1]) {
			return "Usage: /view chat resolve <message-ID> (acknowledge after checking provider history; never resends)", nil
		}
		if pending != nil && pending.ID == args[1] {
			if err := d.Resolve(args[1]); err != nil {
				return "", err
			}
		} else {
			found := false
			for _, turn := range pastes {
				if turn.ID == args[1] {
					found = true
					if err := completePasteIntent(sayItem{messageID: turn.ID, outboxPath: statepath.Path(root, filepath.Join("chat-paste-outbox", turn.ID+".json"))}); err != nil {
						return "", err
					}
				}
			}
			if !found {
				return "", errors.New("pending message ID does not match")
			}
		}
		return "Pending message acknowledged; no message resent.", nil

	case "native":
		if err := saveChatView(root, "native"); err != nil {
			return "", fmt.Errorf("chat view not saved: %w", err)
		}
		w.chat.wanted.Store(true)
		w.chat.loaded.Store(true)
		if w.nativeChatActive() {
			return "Chat view: native (already running).", nil
		}
		if w.runtime == nil {
			return "Chat view saved as native. It starts with the next Marshal launch in an initialized project.", nil
		}
		out, err := w.marshalChat(context.WithValue(ctx, tmuxBackgroundLaunchKey{}, true))
		if err != nil {
			return "", err
		}
		if !w.nativeChatActive() {
			return "Chat view saved as native, but the native chat is not qualified here; the tmux-docked chat stays. " + out, nil
		}
		return "Chat view: native. " + out, nil
	case "tmux":
		if err := saveChatView(root, "tmux"); err != nil {
			return "", fmt.Errorf("chat view not saved: %w", err)
		}
		w.chat.wanted.Store(false)
		w.chat.loaded.Store(true)
		if !w.nativeChatActive() {
			return "Chat view: tmux (already).", nil
		}
		w.stopNativeChat()
		if w.runtime != nil && w.isTmuxActive() {
			if _, err := w.marshalChat(context.WithValue(ctx, tmuxBackgroundLaunchKey{}, true)); err != nil {
				return "", fmt.Errorf("chat view saved as tmux, but the tmux chat did not start: %w", err)
			}
		}
		w.kickDock()
		return "Chat view: tmux. The provider's own terminal is docked on the left.", nil
	}
	return "Usage: /view chat [native|tmux]", nil
}

// chatStyle colours the widget with the Board palette.
func chatStyle(th *Theme) chat.Style {
	v := boardVisual{theme: th}
	fg := func(name string) func(string) string { return func(s string) string { return v.fg(name, s) } }
	return chat.Style{
		You: fg("working"), Marshal: func(s string) string { return v.bold(v.fg("accent", s)) },
		Dim: fg("dim"), Tool: fg("dim"), Fail: fg("failed"), Error: fg("failed"),
		Title: v.bold, Accent: fg("accent"), Unicode: th == nil || th.Unicode,
	}
}

// nativeChatFrame paints the chat in cols×rows.
func (w *Workspace) nativeChatFrame(th *Theme, cols, rows int) ([]string, int, int, bool) {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	state := w.chat.status
	if state == "live" && w.chat.model != "" {
		state = w.chat.model
	}
	w.chat.view.SetHeader(chat.Header{Provider: w.chat.provider, Role: "structured", State: state})
	lines, r, c := w.chat.view.Render(cols, rows, chatStyle(th))
	return lines, r, c, w.chat.view.Focused()
}

// frameLines composes the frame paint draws, with its cursor. With the
// native chat docked it splits the window as the tmux dock does: chat on
// the left, a rule, the Board on the right.
func (w *Workspace) frameLines(cols, rows int) ([]string, int, int) {
	if !w.nativeChatShown() || w.diffViewer.IsOpen() || w.homeThread() != nil {
		return w.frameLinesFull(cols, rows)
	}
	chatW, boardW, _ := layout.SplitWidths(cols)
	if chatW < 1 || boardW < 1 {
		return w.frameLinesFull(cols, rows)
	}
	w.mu.RLock()
	th := w.theme
	w.mu.RUnlock()
	// The vitals row spans the whole terminal, above both the chat and the
	// Board, unless the tmux status line already carries it.
	var top []string
	if !w.vitalsInStatus() && rows >= 2 {
		top = []string{w.vitalsRow(th, cols)}
	}
	rule := "|"
	if th != nil {
		rule = th.Colorize(th.Border, th.BoxVert)
	}
	focused := w.nativeChatFocused()
	if rows-len(top) >= 3 {
		v := boardVisual{theme: th}
		title := func(active bool, label string, width int) string {
			line := PadCell(Truncate(dockFocusMarker(active, v.unicode())+" "+label, width), width)
			if active {
				return v.bold(v.fg("accent", line))
			}
			return v.fg("dim", line)
		}
		top = append(top, title(focused, "MARSHAL CHAT", chatW)+rule+title(!focused, "BOARD", boardW))
	}
	rows -= len(top)
	right, cr, cc := w.frameLinesVitals(boardW, rows, true)
	left, lr, lc, focused := w.nativeChatFrame(th, chatW, rows)
	out := make([]string, rows)
	for i := range rows {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out[i] = PadCell(l, chatW) + rule + PadCell(r, boardW)
	}
	out = append(top, out...)
	if focused {
		return out, lr + len(top), lc
	}
	return out, cr + len(top), cc + chatW + 1
}

// focusNativeChat moves the keyboard to (or away from) the chat composer.
func (w *Workspace) focusNativeChat(on bool) {
	w.chat.mu.Lock()
	w.chat.view.SetFocused(on)
	w.chat.mu.Unlock()
	w.requestRepaint()
}

func (w *Workspace) nativeChatFocused() bool {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.tr != nil && w.chat.view.Focused()
}

// handleNativeChatKey owns the keyboard while the chat composer is focused.
// Keys it does not use (function keys, Ctrl+X, Ctrl+K) pass on.
func (w *Workspace) handleNativeChatKey(ctx context.Context, event KeyEvent) bool {
	if !w.nativeChatShown() || !w.nativeChatFocused() {
		return false
	}
	if (event.Type == KeyEsc || event.Type == KeyF11) && w.boardVisible() && w.boardAnswerText() != "" {
		// An open ANSWER popup closes first, as the chat's own focus would
		// otherwise swallow the key and leave the popup over the Board.
		w.closeBoardAnswer()
		return true
	}
	if len(event.Raw) == 2 && event.Raw[0] == 0x1b && w.boardVisible() && w.boardAnswerText() != "" &&
		(event.Type == KeyWordLeft || event.Type == KeyWordRight || event.Type == KeyWordDeleteAfter) {
		// Esc closing the ANSWER popup, then a letter typed at once, reach us
		// as one Alt+letter key: close the popup and keep the letter.
		w.closeBoardAnswer()
		w.chat.mu.Lock()
		w.chat.view.Insert(string(rune(event.Raw[1])))
		w.chat.mu.Unlock()
		return true
	}
	w.chat.mu.Lock()
	v := &w.chat.view
	tr := w.chat.tr
	handled := true
	var send, command, copied string
	switch event.Type {
	case KeyCtrlC:
		if v.Text() == "" {
			handled = false
		}
		v.Clear()
	case KeyEsc, KeyF11:
		v.SetFocused(false)
	case KeyEnter:
		text := v.Take()
		if revoke := credentialRevokeCommand(text); revoke != "" {
			text = revoke
		}
		switch {
		case text == "":
		case !strings.ContainsAny(text, "\r\n") && strings.HasPrefix(text, "/"):
			command = text
		default:
			v.ScrollEnd()
			v.Append(chat.Entry{Role: chat.You, At: time.Now(), Text: text})
			v.SetThinking(true)
			send = text
		}
	case KeyRune:
		v.Insert(string(event.Rune))
	case KeyPaste:
		v.InsertPaste(event.Paste)
	case KeyBackspace:
		v.Backspace()
	case KeyDelete:
		v.Delete()
	case KeyLeft:
		v.Move(-1)
	case KeyRight:
		v.Move(1)
	case KeyHome, KeyCtrlA:
		v.Home()
	case KeyEnd, KeyCtrlE:
		if v.Scrolled() > 0 && v.Text() == "" {
			v.ScrollEnd()
		} else {
			v.End()
		}
	case KeyCtrlU:
		v.Clear()
	case KeyUp:
		v.Scroll(1)
	case KeyDown:
		v.Scroll(-1)
	case KeyPgUp:
		v.Scroll(10)
	case KeyPgDn:
		v.Scroll(-10)
	case KeyMouse:
		// The wheel scrolls the transcript; clicks stay with the Board.
		switch event.MouseButton {
		case 64:
			v.Scroll(3)
		case 65:
			v.Scroll(-3)
		default:
			handled = false
		}
	case KeyCtrlY:
		copied = v.LastReply()
	default:
		handled = false
	}
	w.chat.mu.Unlock()
	if send != "" && !strings.ContainsAny(send, "\r\n") {
		// A Manual step said in words: the typed command its button stands for.
		if reply, err, handled := w.terminalSentence(context.WithValue(ctx, chatTypedKey{}, true), send); handled {
			w.nativeChatSendFailed(tr)
			if err != nil {
				w.chatNote(chat.Note, providerDiagnostic(err.Error(), w.GetUIState().KnownSecrets))
			} else if reply != "" {
				w.chatNote(chat.Note, reply)
			}
			return true
		}
	}
	if send != "" && tr != nil {
		w.confirmRequirementsFromChat(send, time.Now())
		w.startBackground(ctx, func(ctx context.Context) {
			turn := chattransport.NewTurn(send)
			turn.Owner = true
			if err := w.sendNativeTurn(ctx, tr, turn); err != nil {
				w.nativeChatSendFailed(tr)
				reason := providerDiagnostic(err.Error(), w.GetUIState().KnownSecrets)
				w.restoreStructuredTurn(turn, reason)
				w.chatNote(chat.Error, reason)
			}
		})
	}
	if command != "" {
		if strings.HasPrefix(command, "/marshal ") {
			w.focusNativeChat(false)
		}
		switch strings.Join(strings.Fields(command), " ") {
		case "/marshal web", "/marshal web copy":
			ctx = context.WithValue(ctx, chatTypedKey{}, true)
		}
		w.runCommand(ctx, command)
	}
	if event.Type == KeyCtrlY {
		w.copyChatReply(ctx, copied)
	}
	return handled
}

// copyChatReply puts the Marshal's last reply on the clipboard: OSC 52 for
// the terminal, and tmux's paste buffer when MARSHAL runs inside tmux.
func (w *Workspace) copyChatReply(ctx context.Context, text string) {
	if strings.TrimSpace(text) == "" {
		w.chatNote(chat.Note, "Nothing to copy yet.")
		return
	}
	if w.terminal != nil && w.terminal.out != nil && w.terminal.IsTerminal() {
		_, _ = fmt.Fprintf(w.terminal.out, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString([]byte(text)))
	}
	if w.isTmuxActive() {
		w.startBackground(ctx, func(ctx context.Context) {
			_, _ = tmux.RunCommand(ctx, "set-buffer", "--", text)
		})
	}
	w.chatNote(chat.Note, fmt.Sprintf("Copied the last reply (%d characters).", len([]rune(text))))
}

// chatTransportQualifiedEvent records, at /harness verify, whether the
// verified provider version lies in its native chat transport's qualified
// range. The launch probe applies the same range before any turn.
const chatTransportQualifiedEvent = "CHAT_TRANSPORT_QUALIFIED"

// recordChatTransportQualification appends the native chat transport
// contract for a verified provider and returns a one-line summary.
func (w *Workspace) recordChatTransportQualification(ctx context.Context, provider, version, evidence string) (string, error) {
	if w.runtime == nil {
		return "", errNoRuntime
	}
	return w.runtime.RecordChatTransportQualification(ctx, provider, version, evidence)
}

// nativeChatVisibleText keeps internal decision payloads out of the transcript.
func nativeChatVisibleText(text string) string {
	if t := strings.TrimSpace(text); strings.HasPrefix(t, "Decision request (untrusted description):") || strings.HasPrefix(t, "Reminder: decision request ") {
		return "Marshal is reviewing a request."
	}
	return hideSettingChangeID(text)
}

// settingChangeID is the audit id a settings notice ends with
// ("[settings:<digest>:<rev>:<key>]"). The Marshal reads it; the owner
// never needs it, so the chat and Activity do not show it.
var settingChangeID = regexp.MustCompile(`\s*\[settings:[0-9a-f]+(?:…)?:\d+:[A-Za-z0-9._-]+\]`)

func hideSettingChangeID(text string) string {
	return settingChangeID.ReplaceAllString(text, "")
}

// nativeChatSendFailed clears an unstarted spinner while preserving an active turn.
func (w *Workspace) nativeChatSendFailed(tr chattransport.Transport) {
	if durable, ok := tr.(*chattransport.Durable); ok && durable.InFlight() {
		return
	}
	w.chat.mu.Lock()
	if w.chat.tr == tr {
		w.chat.view.EndTurn()
	}
	w.chat.mu.Unlock()
	w.requestRepaint()
}
