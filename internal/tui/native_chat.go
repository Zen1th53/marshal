package tui

// The Marshal's conversation is always drawn by Marshal, in a column at the
// left edge of the Board. No other program's screen holds it.
//
// The provider binary is launched with flags only (chattransport). Its
// permission prompts reach the operator only through the Board inbox and
// are answered only through decidePermission, which records the same
// PERMISSION_DECIDED audit as every other inbox decision.

import (
	"bufio"
	"context"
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
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memo"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/nativehistory"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

type nativeChatState struct {
	left             *leftTyping // until the loop has taken it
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

	// retiredView: the saved view of an earlier version was looked at, and
	// explained if it named a view that no longer exists.
	retiredView atomic.Bool
	// startFailed is why the last start failed, until the next one. It stops
	// a caller that would open the chat somewhere else instead.
	startFailed atomic.Pointer[chatStartFailure]

	// turnID and turnOwner name the message that started the Marshal's
	// current turn and whether the owner wrote it. A chat order or stage
	// (manualOrderMCP) acts only in a turn the owner started; a decision
	// request, notice or wake the runtime sent never authorizes one.
	turnID           string
	turnOwner        bool
	turnDropTarget   string
	turnMergeTargets []app.MarshalChatMergeTarget
	savedGoal        savedGoalNote
	// turnRunning: a turn was sent to the provider and has not ended (no
	// result or exit event yet). held contains Manual notices and review
	// requests waiting for that turn to end.
	turnRunning bool
	held        []heldNativeNotice
	// sent are the messages this window gave to the host whose turn has not
	// ended, by ID.
	sent map[string]hostedTurn
}

type chatStartFailure struct{ err error }

// nativeChatHistoryDir is replaced in tests, so that none reads a real history.
var nativeChatHistoryDir = func(root string) (string, error) {
	return nativehistory.HistoryDir(nativehistory.Claude, root)
}

// chatViewSetting is the project setting in which earlier versions kept the
// owner's choice between two chat views. There is one view now.
const chatViewSetting = "tui-chat-view"

// retiredChatView reports a saved choice of the view that no longer exists.
func retiredChatView(root string) bool {
	if root == "" || statepath.CheckPath(root, statepath.Path(root, chatViewSetting)) != nil {
		return false
	}
	data, err := os.ReadFile(statepath.Path(root, chatViewSetting))
	return err == nil && strings.TrimSpace(string(data)) == "tmux"
}

const retiredChatViewLine = "The Marshal chat is always drawn by Marshal now: the saved setting \"/view chat tmux\" is ignored."

func (w *Workspace) explainRetiredChatView(root string) {
	if w.chat.retiredView.CompareAndSwap(false, true) && retiredChatView(root) {
		w.RecordActivity(retiredChatViewLine)
	}
}

// nativeChatWanted is always true: Marshal draws the chat itself. The last
// caller's change removes it.
func (w *Workspace) nativeChatWanted() bool { return true }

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

// chatProcessEnv is the provider's environment: the TUI's own without the
// variables of marshalChatHiddenVars, plus the launch's briefing variables.
func chatProcessEnv(extra []string) []string {
	env := slices.DeleteFunc(app.NativeChatProcessEnv(nil), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(marshalChatHiddenVars, name) || name == noPromptSuggestionVar
	})
	return append(append(env, noPromptSuggestionVar+"=false"), extra...)
}

// chatRefusal is a chat start Marshal refused, in words for the owner.
type chatRefusal struct{ reason string }

func (e *chatRefusal) Error() string { return e.reason }

// launchNativeChat asks the Marshal host to start the conversation with a
// prepared launch, or draws the one it has open. It is the only way a chat
// starts, and this window never starts a provider itself. On an error nothing runs and the reason is
// kept, so no caller opens the conversation in another place instead.
func (w *Workspace) launchNativeChat(ctx context.Context, provider, root, binary string, args, env []string, dir *briefingDir, watch *nativeHistoryWatch) (string, error) {
	w.chat.startFailed.Store(nil)
	w.explainRetiredChatView(root)
	out, err := w.openNativeChat(ctx, provider, root, binary, args, env, dir, watch)
	if err != nil {
		w.chat.startFailed.Store(&chatStartFailure{err})
	}
	return out, err
}

// agyConversation gives the Marshal's launch in the form agy takes it: the
// model, the instructions and Marshal's own tools go over agy's protocol, and
// nothing is written into the project or into agy's configuration.
func (w *Workspace) agyConversation(l *app.HostLaunch, root string, env []string, dir *briefingDir) error {
	if dir == nil || dir.size == 0 {
		return errors.New("the Marshal's instructions are missing")
	}
	text, err := os.ReadFile(dir.file())
	if err != nil {
		return err
	}
	role := "marshal"
	if !nativeMarshalAuthority {
		role = "session"
	}
	tools := &app.HostOwnTools{Command: marshalMCPBinary(), Args: marshalMCPServerArgs(root, role, ""), Names: w.marshalOwnToolNames(root)}
	for _, entry := range env {
		if name, value, _ := strings.Cut(entry, "="); name == proposalConfigVar {
			tools.Env = append(tools.Env, acp.EnvVar{Name: name, Value: value})
		}
	}
	if dir.mcpToken != "" {
		tools.Env = append(tools.Env, acp.EnvVar{Name: "MARSHAL_MCP_TOKEN", Value: dir.mcpToken})
	}
	l.Model, l.Instructions, l.Tools, l.Args = chatModelArg(l.Args), string(text), tools, nil
	return nil
}

const proposalConfigVar = "MARSHAL_PROPOSAL_MCP_CONFIG"

// chatVersionRefusal says why the installed provider cannot run the chat.
func chatVersionRefusal(provider string, err error) error {
	var refused *app.HostRefusal
	if errors.As(err, &refused) {
		text := strings.TrimSuffix(refused.Reason, ".")
		var others []string
		for _, id := range refused.SwitchTo {
			others = append(others, providerDisplayName(id))
		}
		if len(others) > 0 {
			text += ". Choose " + strings.Join(others, " or ") + " with /marshal model"
		}
		return marshalNotStarted(provider, &chatRefusal{text})
	}
	if !errors.Is(err, chattransport.ErrUnqualified) {
		if errors.Is(err, app.ErrNotContinued) {
			_, reason, _ := strings.Cut(err.Error(), " The reason: ")
			text := "the earlier conversation was not continued; it stays readable. Press Enter to try again, or type /view chat new to begin a new one"
			if reason != "" {
				text += " (" + chattransport.OneLine(RedactContent(reason, nil), 200) + ")"
			}
			return marshalNotStarted(provider, &chatRefusal{text})
		}
		return marshalNotStarted(provider, err)
	}
	detail := strings.TrimPrefix(err.Error(), chattransport.ErrUnqualified.Error()+": ")
	return marshalNotStarted(provider, &chatRefusal{"the installed " + providerDisplayName(provider) + " cannot run in Marshal's chat (" + chattransport.OneLine(RedactContent(detail, nil), 200) + ")"})
}

func (w *Workspace) openNativeChat(ctx context.Context, provider, root, binary string, args, env []string, dir *briefingDir, watch *nativeHistoryWatch) (string, error) {
	provider = canonicalNeutralProvider(provider)
	if w.attachedWindow() {
		return "", marshalNotStarted(provider, errAttachedChat)
	}
	if w.executionHost == nil {
		return "", marshalNotStarted(provider, errNoChatHost)
	}
	opened := "The Marshal's conversation is open. " + w.chatOpenHint()
	// show draws a conversation that the host already runs.
	show := func(existing *app.HostChat) (string, error) {
		sessionID := existing.SessionID()
		if provider == "codex" && watch != nil {
			if _, err := w.prepareChatHistoryWatch(root, watch, sessionID); err != nil {
				w.RecordActivity("Marshal chat history: " + err.Error())
			}
		}
		w.clearChatFailure()
		note := "Conversation opened."
		if sessionID != "" {
			note = "Session " + shortID(sessionID) + " resumed."
		}
		history := w.withJournalKnows(ctx, existing.ConversationID(), loadNativeChatHistory(root, sessionID, 200))
		w.attachNativeChat(newHostChatView(existing), root, dir, watch, nil, history, note, false, provider)
		w.noteOldPendingChat(root)
		w.kickDock()
		w.requestRepaint()
		return opened, nil
	}
	policy := w.marshalChatPolicy(ctx)
	if existing, err := w.executionHost.NativeTransport().NativeChat(provider); err == nil {
		if existing.HasRightsOf(policy.ManualFree) {
			return show(existing)
		}
		// The owner changed the work mode: a conversation never goes on with
		// the rights of the other one.
		_ = existing.Close()
		if err := w.endHostedChat(w.chosenWorkMode(ctx)); err != nil {
			return "", err
		}
		if binary == "" {
			return "", marshalNotStarted(provider, &chatRefusal{"the work mode changed. Press Enter to open the conversation again"})
		}
	} else if !errors.Is(err, model.ErrNotFound) {
		return "", err
	}
	// Before anything starts: an earlier version's chat window may still hold
	// this conversation.
	if err := oldChatStillOpen(root); err != nil {
		return "", marshalNotStarted(provider, err)
	}
	// The chat opens with no turn of its own: an opening cue a saved launch
	// of an earlier version still carries is dropped, never sent.
	args = dropMarshalCue(provider, args)
	saved := loadChatBinding(root)
	resume, historyPath := saved.plannerSessionFor(provider, root, codexHomeFromEnv(root, env), policy)
	var baseline []string
	if watch != nil {
		var err error
		if baseline, err = w.prepareChatHistoryWatch(root, watch, resume); err != nil {
			w.RecordActivity("Marshal chat history: " + err.Error())
		}
	}
	if !editionExtreme || !policy.confined() {
		// The sandbox of a confined Codex keeps commands from becoming root, and
		// the host refuses to let one out of it.
		dir = w.denyRootToTrustedCodex(provider, root, args, env, dir, app.HostTrustsCodexProject())
	}
	running := false
	defer func() {
		if !running {
			dir.removeCodexRule()
		}
	}()
	launch := app.HostChatLaunch{
		HostLaunch: app.HostLaunch{
			Provider: provider, Binary: binary, Args: args, Env: chatProcessEnv(env), ProviderSession: resume,
			Free: policy.ManualFree, Again: ownerOpensChat(ctx),
			Secrets: func() []string { return w.GetUIState().KnownSecrets },
		},
		Conversation: saved.Conversation,
		WorkMode:     w.launchedWorkMode(ctx),
		Cleanup:      dir.remove,
	}
	if provider == "agy" {
		if err := w.agyConversation(&launch.HostLaunch, root, env, dir); err != nil {
			return "", marshalNotStarted(provider, err)
		}
	}
	view, fresh, err := w.executionHost.LaunchNativeChat(ctx, launch)
	if errors.Is(err, app.ErrOtherRights) {
		// It was opened meanwhile, before the work mode changed.
		if err = w.endHostedChat(w.chosenWorkMode(ctx)); err == nil {
			view, fresh, err = w.executionHost.LaunchNativeChat(ctx, launch)
		}
	}
	if err != nil {
		return "", chatVersionRefusal(provider, err)
	}
	running = true
	if !fresh {
		// It was opened meanwhile: what was prepared here is not used, and the
		// launch it runs with stays the recorded one.
		return show(view)
	}
	tr := newHostChatView(view)
	history := loadNativeChatHistory(root, resume, 200)
	if len(history) == 0 {
		history = w.journalChatHistory(ctx, view.ConversationID(), 200)
	} else {
		history = w.withJournalKnows(ctx, view.ConversationID(), history)
	}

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
	if err := saveChatBinding(root, chatBinding{Conversation: view.ConversationID(), Provider: provider, Binary: binary, Args: args, Env: plannerCodexEnv(nil, codexHomeFromEnv(root, env)), SessionID: resume, HistoryPath: historyPath, HistoryBaseline: baseline, RunID: runID, Confinement: chatLaunchConfinement(policy, provider, args)}); err != nil {
		w.RecordActivity("Marshal chat binding: " + err.Error())
	}
	// A held message is not carried into the conversation that follows a mode or
	// provider change.
	if told := w.leftWaiting(ctx, saved.Conversation); told != "" {
		w.memoryAnswer(told, false)
	}
	if told := w.earlierChatNote(view.ConversationID()); told != "" {
		note = told
		if saved.Conversation == "" {
			w.RecordActivity(told)
		}
	}
	view.Announce()
	w.clearChatFailure()
	// Nothing is sent on the person's behalf: the model's first turn is the
	// answer to the first message they type.
	w.attachNativeChat(tr, root, dir, watch, nil, history, note, false, append([]string{provider}, args...)...)
	w.noteOldPendingChat(root)
	w.activateNativeProposalMCP(dir)
	w.kickDock()
	w.requestRepaint()
	return opened, nil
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
	w.chat.turnRunning, w.chat.held, w.chat.sent = false, nil, nil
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
			if !e.CutOff {
				w.noteMarshalText(e.Text, e.At)
			}
		case chat.You:
			w.markMarshalAnswered()
		}
	}
	if note != "" {
		w.chat.view.Append(chat.Entry{Role: chat.Note, At: time.Now(), Text: note})
	}
	w.chat.view.SetThinking(thinking)
	w.chat.mu.Unlock()
	w.followTypingSoon()
	if hosted, ok := tr.(*hostChatView); ok {
		w.observeHostedChat(hosted)
	}
	if hostedConversation(tr) != "" {
		w.consoleThreadCurrent() // every surface names the model from it
	}
	// From here on nothing is missed: a turn that ended before the pump runs
	// would leave the question it asked unread.
	events := tr.Events()
	w.startBackground(pumps, func(ctx context.Context) { w.pumpChatEvents(ctx, tr, events) })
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

func (w *Workspace) pumpChatEvents(ctx context.Context, tr chattransport.Transport, events <-chan chattransport.Event) {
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
	if e.Kind == chattransport.EventResult && e.IsError && e.Text == "interrupted" {
		// Stopped in the middle: no failure, and the message has arrived.
		e.IsError, e.Text = false, ""
	}
	if !e.At.IsZero() {
		now = e.At.Local() // told again, from the journal
	}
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
	var turn chattransport.Turn // of a conversation in the host
	var known, hosted, client bool
	if len(source) > 0 {
		switch view := source[0].(type) {
		case *hostChatView:
			hosted = true
			turn, known = view.Turn(e.TurnID)
		case *clientChat:
			client = true
			turn, known = view.turn(e.TurnID)
		}
	}
	w.chat.mu.Lock()
	if w.chat.tr == nil || len(source) > 0 && source[0] != w.chat.tr {
		w.chat.mu.Unlock()
		return
	}
	// The host may hand over the next message before this window has drawn the
	// end of the turn before it.
	over := !hosted || e.TurnID == "" || e.TurnID == w.chat.turnID || !w.chat.turnRunning
	_, sentHere := w.chat.sent[e.TurnID]
	v := &w.chat.view
	before := v.Version()
	turnEnded, rootRefused := false, false
	switch e.Kind {
	case app.HostTurnBegan:
		w.showBegunTurnLocked(e, turn, known, now)
		if client {
			w.chat.turnID, w.chat.turnOwner, w.chat.turnRunning = e.TurnID, false, true
		}
	case chattransport.EventSession:
		if e.Model != "" || !hosted {
			w.chat.model = e.Model
		}
		w.chat.status = "live"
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
	case chatNote:
		v.Append(chat.Entry{Role: chat.Note, At: now, Text: e.Text})
	case chattransport.EventResult:
		v.EndTurn()
		if e.IsError {
			v.Append(chat.Entry{Role: chat.Error, At: now, Text: e.Text})
		}
		turnEnded = true
	case chattransport.EventError:
		if e.Note != "" { // no failure: the turn goes on
			v.Append(chat.Entry{Role: chat.Note, At: now, Text: e.Text})
			break
		}
		w.chat.status = "provider error; send your message again"
		v.Append(chat.Entry{Role: chat.Error, At: now, Text: e.Text})
	case chattransport.EventExit:
		v.EndTurn()
		w.chat.status = "exited; the next message resumes it"
		if e.IsError {
			w.chat.status = "failed · " + e.Text
		}
		next := "; the next message resumes the session."
		if e.TurnID != "" {
			// It may not be known whether the message of that turn arrived.
			next = "; the next message resumes the session, unless an earlier one still waits for your answer."
		}
		v.Append(chat.Entry{Role: chat.Note, At: now, Text: e.Text + next})
		turnEnded = true
	}
	if turnEnded {
		delete(w.chat.sent, e.TurnID)
	}
	if turnEnded && over {
		w.chat.turnRunning = false
		w.chat.turnMergeTargets = nil
	}
	var release *heldNativeNotice
	for turnEnded && over && len(w.chat.held) > 0 {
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
				saved = chatBinding{RunID: saved.RunID, Conversation: saved.Conversation}
			}
			// The path follows when the history file is read at the turn's end.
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
		if hosted && known && sentHere && turn.Owner {
			w.restoreStructuredTurn(turn, e.Text)
		}
		if durable, ok := tr.(*chattransport.Durable); ok {
			if pending := durable.Pending(); pending != nil && pending.ID == e.TurnID && pending.Owner {
				w.restoreStructuredTurn(*pending, e.Text)
			}
		}
	}
	if e.Kind == chattransport.EventExit && e.IsError {
		w.setChatFailure("The Marshal chat stopped: " + e.Text + ".")
	}
	if e.Kind == chattransport.EventResult && !e.IsError {
		// The provider answers again: the conversation went on after the stop.
		w.chatWentOn()
	}
	if e.Kind == chattransport.EventText {
		w.noteMarshalText(e.Text, now) // the Web Board's "The Marshal says"
	}
	if turnEnded && root != "" {
		w.observeMarshalProposalFiles(root)
	}
	if turnEnded && watch != nil && w.chat.syncing.CompareAndSwap(false, true) {
		// The provider wrote the turn to its native history; capture it once
		// per turn, never on a timer.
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
		if app.NamesProviderLimit(reason) {
			notice = "It was not answered: the provider's limit is reached (" + chattransport.OneLine(reason, 160) + "). Send it again after the reset, or choose another Marshal."
		}
		if w.composer != nil && w.composer.Text() == "" {
			w.composer.SetText(turn.Text)
			w.say.open.Store(true)
			w.focusNativeChat(false)
			w.dropDraftOnArrival(turn)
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

// nativeChatPane names the chat where a decision request records the place
// it was delivered to.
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
		dropTarget, mergeTargets = w.chatTurnTargets(text[0])
	}
	return w.setChatTurn(id, owner, native, dropTarget, mergeTargets)
}

// chatTurnTargets are the tasks that the owner's own words name.
func (w *Workspace) chatTurnTargets(text string) (dropTarget string, mergeTargets []app.MarshalChatMergeTarget) {
	if sentence, ok := parseManualSentence(text); ok && sentence.op == "manual/drop" {
		if panel := w.marshalPanel(); panel != nil {
			dropTarget = panel.RunID + "/" + sentence.task
		}
	}
	return dropTarget, w.chatTurnMergeTargets(text)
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
// when the running turn ends.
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
		if w.modeChangeOver(ctx) {
			tr = w.chatNow() // the chat this was held for has been replaced
		}
		if notice.delivery != nil && notice.delivery.Err() != nil {
			return
		}
		if receipt := w.sendMarshalChat(ctx, tr, notice.turn); receipt.State != app.ChatAccepted {
			w.memoryAnswer("The Marshal chat did not take Marshal's notice: "+receipt.Err.Error(), true)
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

// endMarshalMergeTurn clears the merge binding when a chat turn ends.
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
// chat as one user turn.
func (w *Workspace) deliverNativeChatTurn(ctx context.Context, text string) error {
	w.modeChangeOver(ctx)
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
	return w.sendMarshalChat(ctx, tr, chattransport.NewTurn(text)).Err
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
		msg = chattransport.DeniedInInbox
		if by, reason, ok := strings.Cut(source, "; reason="); ok {
			reason = chattransport.OneLine(reason, 300)
			if strings.Contains(by, "; refused=") {
				msg = chattransport.RefusedByMarshal + reason
			} else {
				msg += chattransport.DeniedReason + reason
			}
		}
		if rootRefused {
			msg = marshal.RootCommandRefusal
		}
	}
	return w.sendNativeDecision(ctx, tr, ask, chattransport.Decision{Allow: allow, Message: msg})
}

// stopNativeChat ends the chat and withdraws its open inbox asks.
func (w *Workspace) stopNativeChat() { w.closeNativeChat(false, "") }

// endHostedChat ends the conversation in this window's host. mode is the work
// mode that was chosen, or empty when it ends for another reason. An answer that
// is cut off for the mode is marked in the conversation; Activity says it too.
func (w *Workspace) endHostedChat(mode string) error {
	native := w.executionHost.NativeTransport()
	if mode == "" {
		return native.StopNativeChat()
	}
	cut, err := native.StopNativeChatForMode(mode)
	if cut {
		w.RecordActivity("The Marshal's answer was " + lowerFirst(vm.CutOffWords(mode)) + ". Your message stays in the conversation. " + vm.CutOffAdvice)
	}
	return err
}

// chosenWorkMode is the saved work mode, for a chat that ends because of it.
func (w *Workspace) chosenWorkMode(ctx context.Context) string {
	saved, _ := w.savedWorkMode(ctx)
	return saved.mode
}

func (w *Workspace) closeNativeChat(detach bool, mode string) { w.endNativeChat(detach, mode, false) }

// endNativeChat is closeNativeChat. With replaced, another chat follows and the
// owner types on (chat_keep_typing.go).
func (w *Workspace) endNativeChat(detach bool, mode string, replaced bool) {
	w.chat.mu.Lock()
	typing := replaced && w.chat.tr != nil && w.chat.view.Focused()
	if typing {
		w.chat.left = &leftTyping{text: w.chat.view.Text(), caret: w.chat.view.Cursor()}
	}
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
	if typing {
		w.followTypingSoon()
	}
	switch view := tr.(type) {
	case *hostChatView:
		_ = view.Close() // the view; the conversation ends below, if at all
	case *clientChat:
		_ = view.Close()
	}
	if tr == nil {
		if w.executionHost != nil && !detach {
			_ = w.endHostedChat(mode)
		}
		return
	}
	if cancel != nil {
		cancel()
	}
	if w.executionHost != nil {
		if !detach {
			_ = w.endHostedChat(mode)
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

// handleViewChat is /view chat [new|closed|pending|resolve].
func (w *Workspace) handleViewChat(ctx context.Context, args []string) (string, error) {
	root := w.providerRoot()
	if len(args) == 0 {
		if w.nativeChatActive() {
			return "Marshal draws its chat on the left of the Board. The chat is open.", nil
		}
		return "Marshal draws its chat on the left of the Board. No chat is open; /marshal chat starts it.", nil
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
			lines := w.waitingLines(ctx)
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
		found, unread := w.resolveWaiting(ctx, args[1])
		if found && unread != nil {
			return "", unread
		} else if found {
			return "Message acknowledged; it is not sent again.", nil
		}
		if pending != nil && pending.ID == args[1] {
			if err := d.Resolve(args[1]); err != nil {
				return "", err
			}
		} else {
			for _, turn := range pastes {
				if turn.ID == args[1] {
					found = true
					if err := completePasteIntent(sayItem{messageID: turn.ID, outboxPath: statepath.Path(root, filepath.Join("chat-paste-outbox", turn.ID+".json"))}); err != nil {
						return "", err
					}
				}
			}
			if !found && unread != nil {
				return "", unread
			}
			if !found {
				return "", errors.New("pending message ID does not match")
			}
		}
		return "Pending message acknowledged; no message resent.", nil

	case "native":
		if w.nativeChatActive() {
			return "Marshal draws its chat on the left of the Board. The chat is open.", nil
		}
		return w.startViewedChat(ctx)
	case "tmux":
		return "The Marshal chat is always drawn by Marshal, on the left of the Board. Nothing was changed.", nil
	case "new":
		if w.attachedWindow() {
			defer w.holdSaidForChoice()()
			before := loadChatBinding(root).Conversation
			out, err := w.openHostChat(ctx, true)
			if err != nil {
				w.leftWaiting(ctx, before)
				return out, err
			}
			return w.withLeftWaiting(ctx, out, before), nil
		}
		before := loadChatBinding(root).Conversation
		// The owner asked for a new conversation: the old one stays in the
		// provider's own history, and an old window keeps it.
		w.leaveSaidConversation()
		w.stopNativeChat()
		if err := forgetChatConversation(root); err != nil {
			return "", err
		}
		out, err := w.startViewedChat(ctx)
		if err != nil {
			w.leftWaiting(ctx, before)
			return out, err
		}
		return w.withLeftWaiting(ctx, out, before), nil
	case "closed":
		// The owner's word that the old window is gone: the conversation may
		// be resumed.
		if err := forgetOldChatWindow(root); err != nil {
			return "", err
		}
		return w.startViewedChat(ctx)
	}
	return "Usage: /view chat [new|closed|pending|resolve <message-ID>]", nil
}

func (w *Workspace) startViewedChat(ctx context.Context) (string, error) {
	if w.runtime == nil {
		return "The Marshal chat starts with the next Marshal launch in an initialized project.", nil
	}
	return w.marshalChat(byOwner(ctx))
}

// chatStyle colours the widget with the Board palette.
func chatStyle(th *Theme, secrets []string) chat.Style {
	v := boardVisual{theme: th}
	fg := func(name string) func(string) string { return func(s string) string { return v.fg(name, s) } }
	return chat.Style{
		You: fg("working"), Marshal: func(s string) string { return v.bold(v.fg("accent", s)) },
		Dim: fg("dim"), Tool: fg("dim"), Fail: fg("failed"), Error: fg("failed"),
		Title: v.bold, Accent: fg("accent"), Unicode: th == nil || th.Unicode,
		Mask: func(s string) string { return chatShown(s, secrets) },
	}
}

// chatShownTexts holds masked messages: the chat is drawn again and again.
var chatShownTexts = memo.New[string](4 << 20)

// chatShown is a message as the chat shows it, masked like on the Web Board.
func chatShown(text string, secrets []string) string {
	key := memo.Of(append([]string{text}, secrets...)...)
	shown, ok := chatShownTexts.Get(key)
	if !ok {
		shown = RedactContent(app.MaskConversation(text, secrets), secrets)
		chatShownTexts.Put(key, shown, len(shown))
	}
	return shown
}

// nativeChatFrame paints the chat in cols×rows.
func (w *Workspace) nativeChatFrame(th *Theme, cols, rows int) ([]string, int, int, bool) {
	above := w.composerRows(boardVisual{theme: th}, cols, min(12, rows-5))
	live := w.v2LiveChat()
	model := live.Model
	if live.Hosted {
		model, _ = live.runs()
	}
	secrets := w.consoleThreadSecrets()
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	state := w.chat.status
	if state == "live" && model != "" {
		state = model
	}
	w.chat.view.SetHeader(chat.Header{Provider: w.chat.provider, Role: "structured", State: state})
	lines, r, c := w.chat.view.Render(cols, rows-len(above), chatStyle(th, secrets))
	if len(above) > 0 {
		lines, r = slices.Insert(lines, len(lines)-1, above...), r+len(above)
	}
	return lines, r, c, w.chat.view.Focused()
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
	if busy, ok := tr.(interface{ InFlight() bool }); ok && busy.InFlight() {
		return
	}
	w.chat.mu.Lock()
	if w.chat.tr == tr {
		w.chat.view.EndTurn()
	}
	w.chat.mu.Unlock()
	w.requestRepaint()
}
