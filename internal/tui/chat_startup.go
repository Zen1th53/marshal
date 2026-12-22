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

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
)

const chatStartupDropped = "Any keys typed in the chat pane during startup were discarded."

func chatTrustWords(name string) string {
	return name + " asks whether you trust this folder. In terminal chat (F11 from the Board), choose with the keys shown. " + chatStartupDropped
}

type chatStartupPhase uint8

const (
	chatStartupDone chatStartupPhase = iota
	chatStartupHolding
)

// chatStartupStatus has nothing to say: a chat that Marshal draws takes keys
// from its first frame. The last caller's change removes it.
func (w *Workspace) chatStartupStatus() string { return "" }

// chatStartupBlocksDelivery holds every message back from a chat window of
// an earlier version: Marshal types into no other program's screen. The last
// caller's change removes it.
func (w *Workspace) chatStartupBlocksDelivery(string) bool { return true }

var errOldChatWindow = errors.New("this chat was opened in its own window by an earlier version; close that window, then start the Marshal chat again")

// captureChatStartup does not read an earlier version's chat window. The last
// caller's change removes it.
func (w *Workspace) captureChatStartup(context.Context, any, *string) (string, error) {
	return "", errOldChatWindow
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
	if w.runtime != nil && w.chatCanBeShown() && !w.attachedWindow() {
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
	// not get that far, or there is no chat, the launch does.
	w.continueStoredRunAtStart(ctx)
}

// chatCanBeShown reports a screen on which Marshal can draw the chat.
func (w *Workspace) chatCanBeShown() bool {
	return w.terminal != nil && w.terminal.IsTerminal() || w.isTmuxActive()
}

// ensureMarshalChatAuto starts the Marshal chat unless one is open.
func (w *Workspace) ensureMarshalChatAuto(projectRoot string) {
	w.chatBinding.launchMu.Lock()
	defer w.chatBinding.launchMu.Unlock()
	if w.nativeChatActive() || !w.chatCanBeShown() {
		return
	}
	ctx := w.workers.context()
	if err := w.startMarshalChat(ctx, projectRoot); err != nil && ctx.Err() == nil && !isProviderAuthError(err) {
		w.RecordActivity(err.Error())
		w.reportMarshalStartFailure(err)
	}
}

type launchWorkModeKey struct{}

// launchWorkMode is the saved work mode at the beginning of a chat launch.
type launchWorkMode struct {
	mode     string
	revision int64
}

func (w *Workspace) savedWorkMode(ctx context.Context) (launchWorkMode, bool) {
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if rt == nil {
		return launchWorkMode{}, false
	}
	record, err := rt.Store().GetMarshalSettings(ctx, rt.ProjectID())
	return launchWorkMode{string(record.Value.EffectiveWorkMode()), record.Revision}, err == nil
}

// withLaunchWorkMode notes the saved work mode before a chat launch reads it
// for the briefing, the rights and the conversation to continue.
func (w *Workspace) withLaunchWorkMode(ctx context.Context) context.Context {
	if saved, ok := w.savedWorkMode(ctx); ok {
		return context.WithValue(ctx, launchWorkModeKey{}, saved)
	}
	return ctx
}

// launchedWorkMode is the work mode a prepared launch was made for. It is empty
// when the settings changed on the way: parts of it may be for either mode.
func (w *Workspace) launchedWorkMode(ctx context.Context) string {
	before, noted := ctx.Value(launchWorkModeKey{}).(launchWorkMode)
	if now, ok := w.savedWorkMode(ctx); !noted || !ok || now != before {
		return ""
	}
	return before.mode
}

// startMarshalChat starts the chat for a project whose runtime is not open.
// The caller may hold chatBinding.launchMu.
func (w *Workspace) startMarshalChat(ctx context.Context, projectRoot string) (err error) {
	w.marshalStartWhy.Store(nil)
	if w.nativeChatActive() {
		return nil
	}
	ctx = w.withLaunchWorkMode(ctx)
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
	sessionID, _ := loadChatBinding(projectRoot).plannerSessionFor(provider, projectRoot, home, policy)
	resume := sessionID != ""
	base, err := w.marshalChatEffortArgs(ctx, provider, projectRoot, nil)
	if err != nil {
		return marshalNotStarted(provider, err)
	}
	args, env, dir, err := prepareMarshalLaunchFor(provider, projectRoot, base, w.marshalContinuityBriefing(projectRoot, brief)+chatHandoffBlock(projectRoot, provider, !resume), resume, policy)
	if err == nil {
		env = plannerCodexEnv(append(providerHomeEnv(os.Getenv), env...), home)
		w.noteMarshalWritesFor(provider, policy)
		decision := w.enforceMarshalLaunchConfinementFor(ctx, surfaceMarshalProcess, provider, projectRoot, policy)
		env = append(env, marshalConfinementEnv(decision)...)
	}
	if err == nil {
		args, env, dir, err = w.prepareMarshalChatMCP(ctx, provider, projectRoot, args, env, dir)
		if err != nil {
			err = w.marshalMCPLaunchFailed(ctx, provider, err)
		}
	}
	if err != nil {
		dir.remove()
		return err
	}
	launched := false
	defer func() {
		if !launched {
			dir.remove()
		}
	}()
	if err := w.preflightProviderAuth(ctx, provider, binary, env); err != nil {
		return err
	}
	watch := w.chatHistoryWatch(projectRoot, provider, binary, home)
	if _, err := w.launchNativeChat(ctx, provider, projectRoot, binary, args, env, dir, watch); err != nil {
		return err
	}
	launched = true
	// Notices that could not be delivered while the chat was closed are
	// replayed now; each is admitted once by its event ID.
	w.replayMarshalNotices(ctx)
	m := w.marshalSession()
	m.mu.Lock()
	m.switchedFrom = ""
	m.mu.Unlock()
	return nil
}

// marshalChatHiddenVars are removed from the Marshal's process. With the
// terminal multiplexer's variables, a shell command the Marshal runs could
// type into the owner's windows. The Marshal acts only through its MCP tools
// and proposals.
//
// The rest are the markers of a Claude Code session MARSHAL itself was
// started from. The Marshal chat is a session of its own, not that session's
// child: with CLAUDE_CODE_CHILD_SESSION inherited, Claude Code turns transcript
// saving off, so the chat's conversation ID is never captured and it can bind
// no owner instruction (the browser Accept is refused). The messaging socket
// and token would also let the Marshal reach the launching session.
var marshalChatHiddenVars = []string{"TMUX", "TMUX_PANE",
	"CLAUDECODE", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ID",
	"CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_CHILD_NOTES_DIR",
	"CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN",
	"CLAUDE_CODE_BRIDGE_SESSION_ID", "CLAUDE_PID"}

// noPromptSuggestionVar set to false stops Claude Code's suggested prompts,
// which look like the owner's own text.
const noPromptSuggestionVar = "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION"

// marshalChatCommand is the argv that starts the Marshal's CLI without those
// variables. The last caller's change removes it.
func marshalChatCommand(binary string, args []string) []string {
	cmd := []string{"env"}
	for _, name := range marshalChatHiddenVars {
		cmd = append(cmd, "-u", name)
	}
	cmd = append(cmd, noPromptSuggestionVar+"=false", binary)
	return append(cmd, args...)
}

// restartMarshalChat and respawnMarshalChat never start a second provider in
// or beside an earlier version's chat window. The last callers' changes
// remove them.
func (w *Workspace) restartMarshalChat(context.Context, any, string) error { return errOldChatWindow }

func (w *Workspace) respawnMarshalChat(context.Context, any, string, bool) error {
	return errOldChatWindow
}

// oldChatStillOpen refuses to start the chat while the window an earlier
// version ran it in may still be open: the same conversation would then have
// two writers. The record holds only a process number, so a live one is a
// suspicion; the window is never read, typed into or closed, and the owner
// decides.
func oldChatStillOpen(root string) error {
	saved := loadChatBinding(root)
	if saved.PaneID == "" {
		return nil
	}
	record, err := app.LoadNativeAgentRecord(root, saved.PaneID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	const choice = " Close it and type /view chat closed to continue the conversation here, or type /view chat new to begin a new one."
	if err != nil {
		return &chatRefusal{"an earlier version's chat window could not be checked." + choice}
	}
	pid := record.PanePID
	if pid <= 1 {
		pid = record.Supervisor.PID
	}
	if record.Role != "marshal-chat" || pid <= 1 {
		return nil
	}
	if _, alive, err := processgroup.ReferenceOf(pid); err == nil && !alive {
		return nil
	}
	return &chatRefusal{fmt.Sprintf("an earlier version's %s chat may still be open in its own window (process %d).%s", providerDisplayName(record.Provider), pid, choice)}
}

// forgetOldChatWindow drops the record of an earlier version's chat window
// and keeps the conversation.
func forgetOldChatWindow(root string) error {
	saved := loadChatBinding(root)
	saved.PaneID, saved.TmuxSession, saved.MCPLaunchID = "", "", ""
	return saveChatBinding(root, saved)
}

// forgetChatConversation makes the next chat begin a new conversation. The
// earlier one stays in the provider's own history.
func forgetChatConversation(root string) error {
	saved := loadChatBinding(root)
	if provider := canonicalNeutralProvider(saved.Provider); provider != "" {
		if saved.Sessions == nil {
			saved.Sessions = map[string]chatProviderSession{}
		}
		saved.Sessions[provider] = chatProviderSession{}
	}
	saved.PaneID, saved.TmuxSession, saved.MCPLaunchID = "", "", ""
	saved.SessionID, saved.HistoryPath, saved.HistoryBaseline, saved.Conversation = "", "", nil, ""
	return saveChatBinding(root, saved)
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
					if _, alive := w.nativeChatDecisionTarget(); !alive {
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
					if _, alive := w.nativeChatDecisionTarget(); !alive {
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
	run, err := w.persistNativePlanningDraft(ctx, provider, service, runID, draft, marshal.Budget{})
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
	if saved := loadChatBinding(service.Repository); saved.SessionID != "" {
		saved.RunID = runID
		if err := saveChatBinding(service.Repository, saved); err != nil {
			w.RecordActivity("Marshal chat binding not updated: " + err.Error())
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
		if binding.Project != "" && binding.Project != projectid.PathHash(root) {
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

// saveChatBindingForAgent keeps the saved conversation bound to the current
// run. Nothing of an earlier version's window is saved. The last caller's
// change removes it.
func (w *Workspace) saveChatBindingForAgent(root string, _ any) error {
	m := w.marshalSession()
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	saved := loadChatBinding(root)
	if runID == "" || saved.RunID == runID {
		return nil
	}
	saved.RunID = runID
	return saveChatBinding(root, saved)
}

// drawnChatProvider is the provider of the open chat that watch follows, when
// sessionID is that chat's own conversation.
func (w *Workspace) drawnChatProvider(watch *nativeHistoryWatch, sessionID string) string {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if sessionID == "" || w.chat.watch != watch || w.chat.tr == nil || w.chat.tr.SessionID() != sessionID {
		return ""
	}
	return w.chat.provider
}

// noteChatHistoryPath saves where the provider keeps the open conversation,
// so a later start resumes exactly that file.
func (w *Workspace) noteChatHistoryPath(root, provider, sessionID, path string) error {
	w.chat.mu.Lock()
	changed := path != "" && w.chat.historyPath != path
	if changed {
		w.chat.historyPath = path
	}
	w.chat.mu.Unlock()
	if !changed {
		return nil
	}
	w.requestRepaint()
	saved := loadChatBinding(root)
	if canonicalNeutralProvider(saved.Provider) != canonicalNeutralProvider(provider) || saved.SessionID != sessionID {
		return nil
	}
	saved.HistoryPath = path
	return saveChatBinding(root, saved)
}

// Establish the existing history before launch so another conversation in the
// same directory cannot become this chat's durable resume identity.
//
// After a refused chat start it returns that refusal, so a caller that would
// go on to open the chat elsewhere stops here.
func (w *Workspace) prepareChatHistoryWatch(root string, watch *nativeHistoryWatch, savedID string, recovered ...[]string) ([]string, error) {
	if failed := w.chat.startFailed.Load(); failed != nil {
		return nil, failed.err
	}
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
			id, pathForSession := savedID, boundPath
			w.chat.mu.Lock()
			if w.chat.watch == watch && w.chat.tr != nil {
				if current := w.chat.tr.SessionID(); current != "" && current != id {
					id, pathForSession = current, ""
				}
				if w.chat.historyPath != "" {
					pathForSession = w.chat.historyPath
				}
			}
			w.chat.mu.Unlock()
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
			if provider := w.drawnChatProvider(watch, tr.SessionID); provider != "" {
				return w.noteChatHistoryPath(root, provider, tr.SessionID, candidatePath)
			}
			return nil
		}
	} else if len(recovered) == 0 || recovered[0] == nil {
		watch.observeSession = func(tr importer.SessionTranscript) error { baseline[tr.SessionID] = true; return nil }
		watch.consume = func(tr importer.SessionTranscript) error { baseline[tr.SessionID] = true; return nil }
		if err := watch.sync(); err != nil {
			return nil, err
		}
	}
	watch.consume = func(tr importer.SessionTranscript) error {
		provider := w.drawnChatProvider(watch, tr.SessionID)
		if provider == "" {
			// Earlier or unbound conversations are never imported here.
			return nil
		}
		w.observeMarshalProposalSource(tr, "", "Marshal")
		w.noteMarshalSaid(tr)
		w.noteRequirementsConfirmedInChat(tr)
		w.rememberChatTail(root, provider, tr)
		if historyAuthorized == nil || historyAuthorized(watch.dir) {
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
