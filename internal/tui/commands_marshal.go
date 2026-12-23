package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/google/uuid"
)

const marshalUsage = `Marshal mode — one model plans with you, then marshals the work to other agents.
  /marshal                         Show status and usage
  /marshal chat                    Open a conversation with the Marshal
  /marshal architecture [goal]      Open the view-only architecture diagram in your browser
  /marshal web                     Open this Board in your browser (this computer only; keys and chat messages work as in the terminal)
  /marshal web copy                Copy a new one-use Web Board link to the clipboard (pbcopy on macOS)
  /marshal draft discard           Discard an unimported draft and reopen chat
  /marshal draft discard stored    Discard the current stored draft
  /marshal use-plan                Start an approved plan or resume with an approved amendment
  /marshal approve                 Review the exact plan scope, then approve eligible work
  /marshal close                   Deliver the integrated result (moves the target branch)
  /marshal amend approve|deny      Approve or deny a major amended plan (/goal <sentence> asks for one)
  /marshal accept <task>           Approve one task for user acceptance mode
  /marshal return <task> <reason>  Send a task awaiting your decision back to its worker
  /marshal retry <task> [fresh-session]  Retry a returned Auto task or an escalated task (one provider requires fresh-session)
  /marshal reassign <task> <provider> [model] [effort]  Reassign an escalated task to another worker, model or effort
  /marshal cancel <task>                 Drop a task at its rework pause or cancel an escalated task
  /marshal model [` + marshalProviderUsage + `]  Show model settings or switch the Marshal provider
  /marshal import <TASK-id> <check>  Review a finished CLI task through normal approval and merge
    Check is the raw text after TASK-id, with its quotes and spacing preserved.
  /marshal settings [key value]    Show the settings catalogue, defaults, edition locks and applies boundaries; set one key
    pin as the value keeps the value in use, for a setting that Marshal may choose.`

// marshalSession is the workspace's Marshal state: the service, the active
// run, and the approvals the person has given in this session.
type marshalSession struct {
	mu       sync.Mutex
	service  *app.MarshalService
	runID    string
	provider string
	// switchedFrom records the provider replaced by /marshal model so the new
	// Marshal's first briefing can note the handoff when a goal is active.
	switchedFrom string
	cancel       context.CancelFunc
	// stopCause is why the running step was cancelled (owner or shutdown).
	stopCause string
	// closeArmRunID and closeArmAt record a /marshal close answered with
	// what the run waits for; a second one in time closes without
	// delivering (marshal_close.go).
	closeArmRunID string
	closeArmAt    time.Time
	// draftWaitSaid is the run and reason the owner was last told that a
	// published draft waits, so a poll does not repeat it.
	draftWaitSaid string
	// stopSource mirrors stopCause for the cancel functions of reserved
	// steps, which may run without m.mu and name their source as the
	// context's cause.
	stopSource    atomic.Pointer[string]
	nativeCancels []context.CancelFunc
	// detached holds the cancels of default-edition Manual functions, which
	// take no reservation (trackDetached): other orders and functions run
	// beside them, and Stop and shutdown still reach them.
	detached map[string]context.CancelFunc
	// marshalTurns counts the detached functions running on the Marshal's
	// own model (marshalStepLocked).
	marshalTurns int
	// orders admits one default-edition Manual order at a time, so each gets
	// its own task ID; it is held only while the order is saved.
	orders      sync.Mutex
	draftCancel context.CancelFunc
	draftDone   chan struct{}
	busy        bool
	// holder names the active operation owning the reservation so busy
	// refusals report who holds the lock and releases match by holder ID.
	holder    *marshal.OperationHolder
	holderSeq uint64
	// running mirrors busy for readers on the paint path, which must not
	// take mu (marshalBusy).
	running     atomic.Bool
	hostRunning atomic.Bool
	// Bounded in-memory cache of automatic refusal suppression records,
	// backed by durable store markers when a store is attached.
	refusalMu         sync.Mutex
	refusals          map[string]refusalSuppressionRecord
	refusalOrder      []string
	refusalResetAt    map[refusalResetScope]time.Time
	refusalResetOrder []refusalResetScope
	// nextProvider is a Marshal switch chosen while a step was running; it is
	// applied when the step finishes (onIdle → applyQueuedMarshal).
	nextProvider string
	// nextTaskMoves are per-task model moves (P5-05) chosen while a step was
	// running, keyed by task id; they drain when the step finishes (onIdle →
	// drainTaskMoves), before the Marshal switch above.
	nextTaskMoves map[string]string
	// nextStop is the stop's commands the owner chose (Enter on the paused
	// card or the inbox's stop entry) while a step was running: they queue
	// once and drain when the step finishes (onIdle → drainQueuedStop), so
	// repeated presses never fire a retry the busy step would refuse.
	nextStop        []string
	nextStopBinding string
	// onIdle runs after a reserved step finishes when a switch or a task move
	// is queued.
	onIdle                 func()
	integrityAlertRunID    string
	approving              bool
	amended                bool
	pending                *marshalAmendment
	approvals              map[string]bool
	architecture           *app.ArchitectureReviewSession
	manualArchitectureGoal model.GoalContract
	// manualArchitecture is the standalone Manual review the owner ordered
	// (no project contract behind it) until it is accepted or closes: the
	// Board's architecture card offers its Accept.
	manualArchitecture   *app.ArchitectureReviewSession
	architectureStarting bool
	// architectureOpenWanted is the owner's order to open the browser that
	// arrived while a review was still being prepared (the Marshal's request
	// started it): the preparation opens it when it is ready.
	architectureOpenWanted  bool
	architectureOccurrences []string
	architectureStart       func(context.Context, string, string) (*app.ArchitectureReviewSession, error)
	architectureBrowser     func(context.Context, string) error
	// held is the set of plan task IDs the Marshal's holds cover, keyed by
	// heldRunID so a hold never touches another run's tasks; pinned is the
	// part of it the owner asked to hold until released (a hold with
	// "until":"release"), which no change answer releases and which is saved
	// to holdsFile so it survives a restart. dispatchReady skips a held task
	// that has not started (board_change.go). holdMu guards held, pinned,
	// heldRunID, launching and holdCh, and is the one lock a hold and a
	// dispatch claim share, so
	// the two cannot cross. launching counts dispatches claimed but not yet
	// returned, keyed by run and task; holdCh is closed when the held set
	// changes, waking a run that waits on its held tasks.
	holdMu    sync.Mutex
	heldRunID string
	held      map[string]bool
	pinned    map[string]bool
	holdsFile string
	launching map[string]int
	holdCh    chan struct{}
	// pausedRunID is the Marshal run the person paused from the palette
	// (/pause all): every task of it that has not started is held, so the
	// Marshal opens no new lane until they resume. Guarded by holdMu.
	pausedRunID string
}

type marshalAmendment struct {
	draft       app.MarshalDraft
	reason      string
	planVersion int64
}

// grant records that the person just approved purpose for runID. An approval
// is spent by the one decision it was given for.
func (m *marshalSession) grant(runID, purpose string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.approvals == nil {
		m.approvals = map[string]bool{}
	}
	m.approvals[runID+"/"+purpose] = true
}

// approver answers the service's approval questions only from approvals the
// person gave with an explicit command or MARSHAL popup. Nothing a model
// or worker produces can reach this map.
func (m *marshalSession) approver(_ context.Context, runID, purpose string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := runID + "/" + purpose
	if !m.approvals[key] {
		return "", fmt.Errorf("no approval from you for %s of run %s", purpose, runID)
	}
	delete(m.approvals, key)
	return marshalOperator(), nil
}

// marshalOperator names the person at this terminal.
func marshalOperator() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return "operator:" + u.Username
	}
	return "operator"
}

func (w *Workspace) marshalSession() *marshalSession {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.marshal == nil {
		w.marshal = &marshalSession{}
		w.marshalLive.Store(w.marshal)
		w.restoreOwnerHolds(w.marshal)
		// A task move or Marshal switch chosen mid-step drains once the step
		// releases its reservation, on the UI goroutine so each runs like a
		// key. Task moves drain first, then the Marshal switch.
		w.marshal.onIdle = func() {
			w.postUI(context.Background(), func() {
				w.drainTaskMoves(context.Background())
				queuedStopDrain(w, context.Background())
				w.applyQueuedMarshal(context.Background())
			})
		}
	}
	return w.marshal
}

// draftNeedsContract reports a Manual draft whose plan names a project contract.
func (w *Workspace) draftNeedsContract(ctx context.Context, run marshal.Run) bool {
	if w.store == nil || run.State != marshal.Drafting || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return false
	}
	p, err := w.store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	return err == nil && p.RequiredProjectContract != nil
}

// setMarshalPanel publishes a snapshot and repaints. It is safe to call from
// the goroutine that runs the plan.
func (w *Workspace) setMarshalPanel(p *MarshalPanel) {
	p = w.withManualFlowGoal(context.Background(), p)
	if p != nil {
		// Every window, and the background Marshal that serves the Web, gets
		// its run here. p may be on a screen already: change a copy.
		if cut, failed := w.readBuildEnds(context.Background(), p); len(cut) > 0 || len(p.cutOffs) > 0 || len(failed) > 0 || len(p.failedBuilds) > 0 {
			shown := *p
			shown.cutOffs, shown.failedBuilds = cut, failed
			p = &shown
		}
		if needs := w.draftNeedsContract(context.Background(), p.run); needs != p.needsContract {
			shown := *p
			shown.needsContract = needs
			p = &shown
		}
	}
	w.mu.Lock()
	prior := w.state.Marshal
	w.state.Marshal = p
	// Under w.mu so two publishers reach the animator in the order they
	// reached the state.
	w.animate(p)
	w.mu.Unlock()
	if editionExtreme && p != nil && (prior == nil || prior.run.PlanID != p.run.PlanID || prior.run.PlanVersion != p.run.PlanVersion) {
		w.startBackground(context.Background(), w.refreshBoardSettings)
	}
	w.notePlanLimits(p)
	w.wakeBoard()
	w.requestRepaint()
	w.kickDock()
}

// marshalStepRunning reports whether a Marshal step runs in this window. It takes
// no lock, so the paint path may call it.
func (w *Workspace) marshalStepRunning() bool {
	m := w.marshalLive.Load()
	return m != nil && (m.running.Load() || m.hostRunning.Load())
}

func (w *Workspace) marshalPanel() *MarshalPanel {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state.Marshal
}

// marshalPanelWithNote retains the last task snapshot when an operation fails
// before it can return a new canonical run.
func (w *Workspace) marshalPanelWithNote(runID, provider, note string) *MarshalPanel {
	if p := w.marshalPanel(); p != nil && p.RunID == runID {
		copy := *p
		copy.Provider, copy.Note, copy.Stopped = provider, note, false
		return &copy
	}
	return &MarshalPanel{RunID: runID, Provider: provider, Note: note}
}

func (w *Workspace) marshalFailurePanel(runID, provider string, run marshal.Run, note string) *MarshalPanel {
	if run.PlanID != "" {
		return newMarshalPanel(runID, provider, run, note)
	}
	return w.marshalPanelWithNote(runID, provider, note)
}

// marshalSubcommands comes from the implemented command reference.
var marshalSubcommands = registeredMarshalCommands()

func registeredMarshalCommands() []string {
	var names []string
	for _, line := range strings.Split(marshalUsage, "\n") {
		// The command is the text before the first run of two spaces.
		command, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
		fields := strings.Fields(command)
		if len(fields) < 2 || fields[0] != "/marshal" || strings.HasPrefix(fields[1], "<") {
			continue
		}
		if !slices.Contains(names, fields[1]) {
			names = append(names, fields[1])
		}
	}
	for _, name := range []string{"help", "models", "deliver", "plan-show", "plan-approve", "plan-amend"} {
		names = append(names, name)
	}
	return names
}

func marshalGuidance(sub string) string {
	switch sub {
	case "models":
		return "Use /models for available models; /marshal model <provider> changes the Marshal. Nothing was run."
	case "deliver":
		return "Use /status to inspect delivery readiness, then /marshal close for the applicable delivery approval. Nothing was run."
	}
	if strings.HasPrefix(sub, "plan-") {
		return "Use /status to inspect the plan, /marshal approve to review approval, or /goal <sentence> to propose changes. Nothing was run."
	}
	return ""
}

var allMarshalSubcommands = []string{"chat", "architecture", "approve", "status", "close", "amend", "resume", "stop", "model", "settings", "help", "accept", "return", "use-plan", "approve-task", "retry", "reassign", "cancel"}

// marshalTypoSuggestion prefers a unique prefix, then the closest spelling.
func marshalTypoSuggestion(word string) string {
	return commandTypoSuggestion(word, allMarshalSubcommands, true)
}

// commandTypoSuggestion shares the distance-two typo policy. Marshal also
// accepts unique prefixes; provider grammar deliberately requires exact verbs.
func commandTypoSuggestion(word string, subcommands []string, allowPrefix bool) string {
	longest := 0
	for _, sub := range subcommands {
		longest = max(longest, utf8.RuneCountInString(sub))
	}
	// A distance-two match is at most two runes longer than a known verb.
	if len(word) > utf8.UTFMax*(longest+2) {
		return ""
	}
	word = strings.ToLower(word)
	prefix, prefixes := "", 0
	closest, best := "", 3
	for _, sub := range subcommands {
		if word == sub {
			return ""
		}
		if utf8.RuneCountInString(word) >= 3 && strings.HasPrefix(sub, word) {
			prefix, prefixes = sub, prefixes+1
		}
		if distance := marshalEditDistance(word, sub); distance < best {
			closest, best = sub, distance
		}
	}
	if allowPrefix && prefixes == 1 {
		return prefix
	}
	return closest
}

// marshalEditDistance computes Damerau-Levenshtein distance, including transpositions.
func marshalEditDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	limit := len(x) + len(y)
	d := make([][]int, len(x)+2)
	for i := range d {
		d[i] = make([]int, len(y)+2)
		d[i][0] = limit
		if i > 0 {
			d[i][1] = i - 1
		}
	}
	for j := range d[0] {
		d[0][j] = limit
		if j > 0 {
			d[1][j] = j - 1
		}
	}
	last := make(map[rune]int)
	for i := 1; i <= len(x); i++ {
		match := 0
		for j := 1; j <= len(y); j++ {
			previousRow, previousColumn := last[y[j-1]], match
			cost := 1
			if x[i-1] == y[j-1] {
				cost, match = 0, j
			}
			d[i+1][j+1] = min(d[i][j]+cost, d[i+1][j]+1, d[i][j+1]+1,
				d[previousRow][previousColumn]+i-previousRow-1+1+j-previousColumn-1)
		}
		last[x[i-1]] = i
	}
	return d[len(x)+1][len(y)+1]
}

func (h *CommandHandler) handleMarshal(ctx context.Context, args []string) (string, error) {
	w := h.ws
	// Guidance has no runtime dependencies. Longer phrases remain goals.
	if len(args) == 1 {
		if guidance := marshalGuidance(strings.ToLower(args[0])); guidance != "" {
			return guidance, nil
		}
	}
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "stop":
			// "/marshal stop 3" (or "#3") stops chat order 3; "/marshal
			// stop order-5" names a task and is the Board's Stop.
			if len(args) > 2 {
				return "", errors.New(stopUsage)
			}
			if len(args) == 2 {
				ref := args[1]
				if chatOrderNumber(ref) {
					return w.submitOwnerSequence(ctx, cancelOwnerSequenceStage, ref)
				}
				if !ownerSequenceTaskWord.MatchString(ref) {
					return "", errors.New(stopUsage)
				}
			}
			return h.controlWork(ctx, false, nil)
		case "pause", "resume":
			if len(args) != 1 {
				return "", fmt.Errorf("usage: /marshal %s", strings.ToLower(args[0]))
			}
			return h.controlWork(ctx, strings.EqualFold(args[0], "resume"), nil)
		case "continue":
			// Alone it is Continue, never a goal of one word. With more words
			// it stays the owner's sentence.
			if len(args) == 1 {
				return h.controlWork(ctx, true, nil)
			}
		}
	}
	// A displayed owner gate already identifies the pending revision.
	// Opening its Board link must not wait on another planner lease read
	// under the command deadline.
	if len(args) == 1 && strings.EqualFold(args[0], "architecture") && architectureBrowserWanted(ctx, "") {
		w.gates.mu.Lock()
		pending := w.gates.contract
		w.gates.mu.Unlock()
		if pending != nil && pending.Digest != "" {
			g := ownerGate{kind: decisionArchitecture, contractDigest: pending.Digest}
			if reason := w.architectureReviewState(g).failed; reason != "" {
				return "", plainSentence("The architecture review could not be prepared: "+reason, nil)
			}
			reply, err := w.marshalArchitectureBound(ctx, "", "", pending.Digest)
			if errors.Is(err, context.DeadlineExceeded) {
				reason := w.architectureReviewState(g).failed
				if reason == "" {
					reason = "The deadline expired while opening the Board link for this revision."
				}
				return "", plainSentence("The architecture review could not be opened: "+reason, err)
			}
			return reply, err
		}
	}
	manual, err := w.manualMode(ctx)
	if err != nil {
		return "", err
	}
	usage := marshalUsage
	if manual {
		usage += manualUsageExtras()
	}
	if len(args) == 0 {
		status, err := w.marshalStatus(ctx)
		return status + "\n\n" + usage, err
	}
	sub := strings.ToLower(args[0])
	if marshal.ManualSafeguardsOptional && (sub == "drop" || sub == "cancel") {
		if len(args) < 2 {
			return "", errors.New("usage: /marshal drop <task>")
		}
		return w.manualRunCommand(ctx, "drop", args[1:2])
	}
	if manual && sub == "drop" {
		return "", errors.New(app.DropNeedsAmendedPlan)
	}
	if manual {
		switch sub {
		case "build", "review", "accept-unreviewed", "merge", "check", "close":
			return w.manualRunCommand(ctx, sub, args[1:])
		case "files", "criteria", "note", "after", "edit":
			if marshal.ManualSafeguardsOptional {
				return w.manualEditCommand(ctx, sub, args[1:])
			}
		case "plan":
			return w.manualPlanningCommand(ctx, sub, strings.Join(args[1:], " "), nil)
		case "tasks":
			if !marshal.ManualSafeguardsOptional && (len(args) > 2 || len(args) == 2 && args[1] != "import") {
				return "", errors.New("usage: /marshal tasks [import]")
			}
			return w.manualPlanningCommand(ctx, sub, strings.Join(args[1:], " "), nil)
		}
	}
	switch sub {
	case "help", "status", "approve", "close", "resume":
		if len(args) != 1 {
			return "", fmt.Errorf("usage: /marshal %s", sub)
		}
	}

	switch sub {
	case "plan":
		if editionExtreme {
			return w.startAutoGoalPlanning(ctx, strings.Join(args[1:], " "))
		}
		return w.marshalStart(ctx, strings.Join(args, " "))
	case "architecture":
		if len(args) == 2 && args[1] == "draft" {
			return w.marshalArchitecture(context.WithValue(ctx, architectureDraftKey{}, true), "", "")
		}
		if len(args) == 2 && args[1] == "list" {
			return w.architectureFindingList(ctx)
		}
		return w.marshalArchitecture(ctx, strings.Join(args[1:], " "), "")
	case "web":
		// Only the bare word, or "web copy": "/marshal web app for X" is a goal.
		if len(args) == 1 {
			return w.marshalWeb()
		}
		if len(args) == 2 && args[1] == "copy" {
			return w.marshalWebCopy()
		}
		return w.marshalStart(ctx, strings.Join(args, " "))
	case "chat":
		if len(args) != 1 {
			return "", errors.New("usage: /marshal chat")
		}
		return w.marshalChat(byOwner(ctx))
	case "draft":
		if len(args) == 3 && args[1] == "discard" && args[2] == "stored" {
			return w.marshalDiscardStoredDraft(ctx)
		}
		if len(args) != 2 || args[1] != "discard" {
			return "", errors.New("usage: /marshal draft discard [stored]")
		}
		return w.marshalDiscardDraft()
	case "help":
		// Alias of /help all.
		return h.helpAll(ctx), nil
	case "status":
		// Alias of /status, which now carries the run's tasks and waits.
		return h.handleStatus(ctx)
	case "model":
		if len(args) == 1 {
			return h.renderModelSelections(ctx)
		}
		return w.marshalSetModel(ctx, args[1:])
	case "approve":
		return w.marshalApprove(ctx)
	case "use-plan":
		if len(args) != 1 {
			return "", errors.New("usage: /marshal use-plan")
		}
		return w.marshalUsePlan(ctx)
	case "approve-task":
		return w.marshalApproveProcess05Task(ctx, args[1:])
	case "import":
		return w.marshalImport(ctx, args[1:])
	case "accept":
		return w.marshalAccept(ctx, args[1:])
	case "return":
		return w.marshalReturn(ctx, args[1:])
	case "retry":
		return w.marshalRetry(ctx, args[1:])
	case "reassign":
		return w.marshalReassign(ctx, args[1:])
	case "cancel":
		return w.marshalCancel(ctx, args[1:])
	case "close":
		return w.marshalClose(ctx)
	case "amend":
		if len(args) == 2 && strings.EqualFold(args[1], "approve") {
			return w.marshalAmendApprove(ctx)
		}
		if len(args) == 2 && strings.EqualFold(args[1], "deny") {
			return w.marshalAmendDeny()
		}
		return w.marshalAmend(ctx, strings.Join(args[1:], " "))
	case "settings":
		return w.marshalSettings(ctx, args[1:])
	default:
		if len(args) == 1 {
			if suggestion := marshalTypoSuggestion(sub); suggestion != "" {
				return "Nothing was run. Did you mean /marshal " + suggestion + "?\n  Type /goal <sentence> to set a goal, or /help all.", nil
			}
		}
		return w.marshalStart(ctx, strings.Join(args, " "))
	}
}

const marshalDraftRelativePath = statepath.DirName + "/marshal/plan-draft.json"

func marshalChatProvider(provider string) string {
	if provider == "agy" {
		return "antigravity"
	}
	return provider
}

// marshalRoleBriefing asks for the task list only. The runtime builds the
// plan around it, so the model never has to reproduce plan identity, the
// constitution binding or the graph digest.
//
// The steps and questions come from the constitution's Marshal protocol,
// which is refused if it does not match its digest; what follows it is only
// what this run needs: the workers, the current settings and the draft form.
func (w *Workspace) currentMarshalRoleBriefing(ctx context.Context, provider string) (string, error) {
	settings := marshal.DefaultSettings()
	w.mu.RLock()
	st, project := w.store, w.settingsProjectLocked()
	w.mu.RUnlock()
	if st != nil {
		rec, err := st.GetMarshalSettings(ctx, project)
		if err != nil {
			return "", err
		}
		settings = rec.Value
	}
	return w.marshalRoleBriefing(ctx, provider, settings)
}

func (w *Workspace) marshalRoleBriefing(_ context.Context, provider string, settings marshal.Settings) (string, error) {
	var workers []string
	if settings.EffectiveWorkMode() != marshal.WorkModeManual {
		for _, worker := range app.MarshalWorkers(provider) {
			if settings.ProviderEnabled(worker) {
				workers = append(workers, worker)
			}
		}
	}
	return marshalRoleBriefing(workers, settings)
}

// marshalOwnerTreeLine keeps the Marshal's own look at the project from
// leaving files in the owner's working tree.
const marshalOwnerTreeLine = "- Anything you run to look at the project writes nothing into the owner's working tree. For Go build with `go build -o /dev/null ./...` or run `go vet ./...`; never a bare `go build`, which leaves a binary there. Send any other build output outside the project folder.\n"

// scopeRefusedFile names the file in a build refused with "out of scope file:
// X; ..." and is "" for any other reason.
func scopeRefusedFile(reason string) string {
	_, rest, ok := strings.Cut(reason, "out of scope file: ")
	if !ok {
		return ""
	}
	file, _, _ := strings.Cut(rest, ";")
	file = strings.TrimSpace(file)
	if strings.ContainsAny(file, " \t\n") {
		return ""
	}
	return file
}

const noWorkerLine = "- No installed, enabled worker was found at startup. Continue requirements and architecture planning. Honour an explicit worker choice in the goal; the runtime reports the reason and recovery step if it cannot be used.\n"

func marshalRoleBriefing(workers []string, settings marshal.Settings) (string, error) {
	protocol, err := constitution.MarshalProtocol()
	if err != nil {
		return "", err
	}
	// The shipped protocol already ends with the authority protocol, and the
	// briefing repeats it last so it follows the run-specific instructions.
	// Delivering it once, at the end, keeps that order and saves its ~9 KiB.
	protocol = strings.TrimSuffix(protocol, buildRoleAuthority)
	if settings.EffectiveWorkMode() == marshal.WorkModeManual {
		manual, err := constitution.ManualPlanningProtocol()
		if err != nil {
			return "", err
		}
		if marshal.ManualSafeguardsOptional {
			manual += "\n" + manualChatCommandsNote
		}
		return manual + "\n" + ownerContinueGuidance + "\n" + marshalOwnerTreeLine, nil
	}
	workerList := noWorkerLine
	if len(workers) != 0 {
		workerList = "- Installed, enabled worker candidates: " + strings.Join(workers, ", ") + ". Honour a worker the owner names in the goal. The runtime checks that choice when it prepares the tasks and reports the actual cause and recovery step if verification fails.\n"
	}
	runAuthority := marshalRunAuthorityInstructions(settings)
	instructions := "Each task may add optional string fields \"model\" and \"effort\" for its worker choice. Each task may also add \"instructions\" (purpose, approach, steps, what to leave alone), \"expected_output\" and \"control\" (\"strict\" or \"free\"). A strict task must carry instructions and its worker is held to them exactly; a free task's worker chooses its own approach within the task's files."
	if settings.EffectiveControl() == marshal.ControlStrict {
		instructions += " Control is strict for this run: every task is strict and must carry instructions."
	}
	return strings.ReplaceAll(protocol+"\nThis run:\n"+
		"- After an earlier-work read grant, MARSHAL reads only the granted project-scoped conversation and delivers it as labelled untrusted data in .marshal/inbox/marshal.md. Read that file with your filesystem read tool when the grant is allowed; it contains the granted source paths and content. Summarise the supplied continuation without asking the operator to locate it or reading raw provider history.\n"+
		runAuthority.egress+
		runAuthority.workerModes+
		workerList+
		"- "+ownerContinueGuidance+" The Ctrl+K palette also offers the Ctrl+X Stop row. In the default edition it also lists close the paused run without delivering, Open the Board in the browser, and check the setup again. Name only actions present in the owner’s edition. A run that stopped on its own is ended without delivery by /marshal close (or that palette entry); its merged work stays on its integration branch.\n"+
		"- Governed work also needs a matching canonical Process 04 route and assignment. The runtime checks the worker and route when it imports the draft. Wait for canonical plan acceptance before saying a task can run.\n"+
		"- Give each task exactly one success criterion and executable checks that prove that criterion. Process 05 binds checks to that exact criterion.\n"+
		runAuthority.settings+
		fmt.Sprintf("- Current limits: rework-limit %d; %s.\n", settings.ReworkLimit, strings.TrimSuffix(strings.TrimSpace(runAuthority.concurrency), ";"))+
		runAuthority.control+
		runAuthority.goal+
		"- "+app.MarshalTaskDecomposition+"\n"+
		"- "+app.MarshalCheckContract+"\n"+
		"- "+app.MarshalOrderCheckBuild+"\n"+
		marshalOwnerTreeLine+
		"- A worker sees only its own brief (task, note, approved requirements), never this conversation: make each task self-contained, name where the relevant code lives and the contract it keeps, and use the project's own build, test and lint commands as its checks.\n"+
		"- Architecture submissions revise the one project contract. Keep every existing component or mark it removed:true, describe every connection's carries, and map each requirement to a component; the first submission covers the whole project.\n"+
		"- Write the plan pack to "+app.MarshalPackRelativePath+"/: REQUIREMENTS.md, 00_INDEX.md and tasks/<id>.md for every task id, each a non-empty Markdown file of at most 64 KiB. The runtime refuses a draft whose pack is missing a note or has a note for no task. A governed worker's worktree has no copy of the pack: the runtime delivers its own tasks/<id>.md text inside a brief of at most 4 KiB and refuses a draft whose governed task note does not fit, so keep each such note under 3.5 KiB and name in it every path the worker must write.\n"+
		"- Write the task list to "+marshalDraftRelativePath+" as JSON of the form "+
		`{"tasks":[{"id":"short-unique-id","title":"...","type":"change","criteria":["..."],"paths":["files to change"],"depends_on":["task ids"],"documents_or_tests":[],"worker":"...","mode":"governed","control":"free","checks":[{"command":"executable command","criteria":["criterion this command proves"]}]}]}`+
		" and nothing else. Confirm each write succeeded and each file exists on disk: write the pack first, then plan-draft.json, then read back and validate both. Only after successful read-back and validation, publish the completion marker "+marshalDraftRelativePath+".ready containing ready. Do not touch the draft or pack after publishing the marker; the watcher may move them. Do not read a planned path before its write succeeds; repair failed writes before read-back. An edit preview is not a completed write. Every field shown is required; use an empty list for no dependencies. Map each check only to the criteria it proves; a criterion without passing evidence cannot be accepted. After the runtime accepts the canonical plan, approval follows the protocol above. "+instructions+"\n"+buildRoleAuthority, ".marshal/", statepath.DirName+"/"), nil
}

// nextGoalDraft reports whether a draft left in the handoff belongs to the
// next goal of the chat being resumed: its bound run closed and no other run
// is open. A Marshal quit while the planner wrote the next goal's plan pack
// (the requirements of record are its REQUIREMENTS.md) leaves that pack
// behind; the resumed chat goes on writing it and the watcher imports it as
// the new run's first draft. Refusing it made the owner discard the
// requirements by hand and give the goal again.
func (w *Workspace) nextGoalDraft(ctx context.Context, savedClosed bool) bool {
	if !savedClosed || w.store == nil {
		return false
	}
	_, latest, err := w.store.LatestMarshalRun(ctx, w.projectID)
	if errors.Is(err, model.ErrNotFound) {
		return true
	}
	return err == nil && latest.Value.State == marshal.Closed
}

// refuseUnimportedMarshalDraft keeps approvals bound to the imported plan,
// even when the chat writes another draft after the first observer has exited.
func refuseUnimportedMarshalDraft(root string) error {
	for _, relative := range []string{marshalDraftRelativePath, marshalDraftRelativePath + ".ready", app.MarshalPackRelativePath} {
		path := filepath.Join(root, relative)
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("unimported Marshal draft at %s; use /marshal draft discard to discard it, then /marshal chat to continue with the stored plan or start a new run", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (w *Workspace) marshalDiscardDraft() (string, error) {
	m := w.marshalSession()
	_, holderID, operationCancel, err := m.reserveWithHolder(context.Background(), marshal.OperationHolder{
		Kind:  "discard_draft",
		Title: "Discarding Marshal draft",
	})
	if err != nil {
		return "", err
	}
	defer m.finishHolder(holderID, operationCancel, false)
	m.mu.Lock()
	cancel, done := m.draftCancel, m.draftDone
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	// Only the unimported handoff is removed. Stored plans and their packs remain.
	root := w.providerRoot()
	for _, relative := range []string{marshalDraftRelativePath + ".ready", marshalDraftRelativePath, app.MarshalPackRelativePath} {
		if err := os.RemoveAll(filepath.Join(root, relative)); err != nil {
			return "", err
		}
	}
	w.clearDraftRejected()
	return "Unimported Marshal draft discarded. Use /marshal chat to continue.", nil
}

func (w *Workspace) marshalDiscardStoredDraft(ctx context.Context) (string, error) {
	m, service, runID, _, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	runCtx, holderID, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{
		RunID: runID,
		Kind:  "discard_draft",
		Title: "Discarding stored Marshal draft",
	})
	if err != nil {
		return "", err
	}
	defer m.finishHolder(holderID, cancel, false)
	if err := service.DiscardDraft(runCtx, runID); err != nil {
		return "", err
	}
	m.mu.Lock()
	if m.runID == runID {
		m.runID, m.service = "", nil
		m.approvals = nil
		w.setMarshalPanel(nil)
	}
	m.mu.Unlock()
	return "Stored Marshal draft discarded.", nil
}

func marshalChatClosedMessage(root string, manual bool) string {
	if manual {
		return "Marshal chat closed. Use /marshal chat to reopen it."
	}
	if err := refuseUnimportedMarshalDraft(root); err != nil {
		return "Marshal chat closed. " + err.Error()
	}
	return "Marshal chat closed. Use /marshal chat to reopen it."
}

// consumeMarshalDraft consumes only a draft the producer has validated and published.
func consumeMarshalDraft(root string) ([]byte, bool, error) {
	path := filepath.Join(root, marshalDraftRelativePath)
	marker := path + ".ready"
	if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	consumed := path + ".consumed"
	if err := os.Rename(path, consumed); err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(consumed)
	if err == nil {
		err = os.Remove(marker)
	}
	return data, true, err
}

func (w *Workspace) marshalChat(ctx context.Context) (string, error) {
	if w.attachedWindow() {
		return w.openHostChat(ctx, false)
	}
	w.chatBinding.launchMu.Lock()
	defer w.chatBinding.launchMu.Unlock()
	w.marshalStartWhy.Store(nil)
	retryingMCP := w.marshalMCPLaunchFailure() != ""
	ctx = w.withLaunchWorkMode(ctx)
	manual, err := w.manualMode(ctx)
	if err != nil {
		return "", err
	}
	if _, running := w.nativeChatDecisionTarget(); !running && w.nativeChatActive() {
		w.stopNativeChat()
	}
	saved := loadChatBinding(w.providerRoot())
	m := w.marshalSession()
	m.mu.Lock()
	if m.marshalStepLocked() {
		err := m.busyErrorLocked("chat")
		m.mu.Unlock()
		return "", err
	}
	provider := m.provider
	if provider == "" {
		provider = project.SavedPlanner(w.providerRoot())
	}
	if provider == "" && saved.Provider != "" {
		provider = saved.Provider
		if provider == "antigravity" {
			provider = "agy"
		}
		m.provider = provider
	}
	m.mu.Unlock()
	runID := saved.RunID
	var recoveringRun *marshal.Run
	savedClosed := false
	if runID != "" {
		s, _, _, err := w.marshalService(ctx, runID)
		if err != nil {
			return "", err
		}
		run, err := s.Snapshot(ctx, runID)
		switch {
		case errors.Is(err, model.ErrNotFound):
			// A chat may retain its initial planning placeholder after an
			// approved Process 04 plan started a distinct runtime run. Recover
			// the admitted stored run before watching for a new first draft.
			storedID, stored, lookupErr := w.latestAdmittedMarshalRun(ctx)
			if lookupErr != nil && !errors.Is(lookupErr, model.ErrNotFound) {
				return "", lookupErr
			}
			if lookupErr == nil && stored.State != marshal.Closed {
				runID, recoveringRun = storedID, &stored
			}
		case err != nil:
			return "", err
		case run.State == marshal.Closed:
			runID, savedClosed = "", true
		case run.State == marshal.Drafting:
			p, err := s.Store.GetActivePlan(ctx, s.CanonicalPlanProjectID())
			if err != nil && !errors.Is(err, plan.ErrPlanNotFound) {
				return "", err
			}
			if err == nil && p.ID == run.PlanID && p.Version == run.PlanVersion && p.State == plan.StateReady {
				recoveringRun = &run
			} else {
				runID = ""
			}
		default:
			recoveringRun = &run
		}
	}
	if recoveringRun == nil && (manual || refuseUnimportedMarshalDraft(w.providerRoot()) == nil) {
		w.permissions.mu.Lock()
		pendingApproval := w.permissions.planApprovalPending
		w.permissions.mu.Unlock()
		if !pendingApproval && w.store != nil {
			latestID, latest, err := w.store.LatestMarshalRun(ctx, w.projectID)
			if err != nil && !errors.Is(err, model.ErrNotFound) {
				return "", err
			}
			if err == nil && latest.Value.State != marshal.Closed {
				runID, recoveringRun = latestID, &latest.Value
			}
		}
	}
	if runID == "" {
		runID = fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	}
	service, selected, note, err := w.marshalService(ctx, runID)
	if err != nil {
		return "", err
	}
	if provider == "" {
		provider = selected
		if provider == "" {
			return "", errors.New(note)
		}
	}
	root := service.Repository
	resumeDraft := false
	if !manual && !w.nextGoalDraft(ctx, savedClosed) {
		if err := refuseUnimportedMarshalDraft(root); err != nil {
			// A stopped planner may have written the pack and draft but never
			// published them. Only reopen its chat for a confirmed first goal.
			// The watcher still requires a fresh completion marker before import.
			if editionExtreme && recoveringRun == nil && w.store != nil {
				_, _, lookup := w.store.LatestMarshalRun(ctx, w.projectID)
				_, marker := os.Lstat(filepath.Join(root, marshalDraftRelativePath+".ready"))
				if errors.Is(lookup, model.ErrNotFound) && errors.Is(marker, os.ErrNotExist) {
					h, ok := w.marshalGoalHandoff(root)
					resumeDraft = ok && h.RequirementsConfirmed && (h.ArchitectureAccepted || h.ArchitecturePending)
				}
			}
			if !resumeDraft && saved.RunID != runID {
				return "", err
			}
		}
	}
	settings, err := service.Store.GetMarshalSettings(ctx, service.ProjectID)
	if err != nil {
		return "", err
	}
	briefing, err := w.marshalRoleBriefing(ctx, provider, settings.Value)
	if err != nil {
		return "", w.markMarshalStartFailure(provider, fmt.Errorf("protocol unavailable: %w", err))
	}
	if !w.hasHealthyMarshalChatWindow(provider) {
		if bin, findErr := project.FindBinary(provider); findErr == nil {
			if err := w.preflightProviderAuth(ctx, marshalChatProvider(provider), bin, nil); err != nil {
				return "", err
			}
			ctx = withAuthPreflightChecked(ctx, marshalChatProvider(provider))
		}
	}
	m.mu.Lock()
	priorRunID := m.runID
	m.runID = runID
	m.mu.Unlock()
	result, sessionErr := w.runNativeAgent(ctx, marshalChatProvider(provider), nil, briefing)
	if sessionErr != nil {
		m.mu.Lock()
		if m.runID == runID {
			m.runID = priorRunID
		}
		m.mu.Unlock()
		return result, sessionErr
	}
	m.mu.Lock()
	m.runID, m.service, m.provider, m.switchedFrom = runID, service, provider, ""
	m.mu.Unlock()
	if err := w.bindCurrentMarshalChatRun(root, runID); err != nil {
		return result, err
	}
	if recoveringRun != nil {
		p := newMarshalPanel(runID, provider, *recoveringRun, "stored run recovered")
		w.marshalPublish(m, runID, p)
		if !w.continueRecoveredRun(ctx, runID, *recoveringRun) {
			w.wakeRecoveredReview(runID, *recoveringRun)
		}
		if launchActiveRun(root) {
			w.showWelcome(root, p.Board)
		}
		return result, nil
	}
	if manual {
		return result, nil
	}
	data, exists, err := w.takeMarshalDraft(root)
	if err != nil {
		return result, err
	}
	if !exists {
		if w.nativeChatActive() {
			w.watchMarshalDraft(m, runID, root, provider, note)
		}
		if retryingMCP || resumeDraft {
			w.resumePlanningAfterChatRetry(ctx)
		}
		return result, nil
	}
	// A rejected draft must not end draft import for this chat: the watcher
	// picks up the Marshal's corrected draft without another owner command.
	imported := false
	defer func() {
		if !imported && w.nativeChatActive() {
			w.watchMarshalDraft(m, runID, root, provider, note)
		}
	}()
	// The pack is moved with the task list, before either is judged, so a
	// rejected draft never blocks the next Marshal session.
	packDir, packErr := service.TakePlanPack(runID)
	draft, err := service.DraftFromProposal(data, provider)
	if err != nil {
		return result, fmt.Errorf("Marshal draft rejected: %w", err)
	}
	if packErr != nil {
		return result, fmt.Errorf("Marshal draft rejected: %w", packErr)
	}
	ids := make([]string, 0, len(draft.Tasks))
	for _, task := range draft.Tasks {
		ids = append(ids, task.PlanTaskID)
	}
	pack, err := app.ReadPlanPack(packDir, ids)
	if err != nil {
		return result, fmt.Errorf("Marshal draft rejected: %w", err)
	}
	draft.Pack = &pack
	run, err := w.persistNativePlanningDraft(ctx, provider, service, runID, draft, marshal.Budget{})
	if err != nil && draftNeedsContextRead(err) {
		// A draft resumed after a restart (a closed run's next-goal pack)
		// carries no current project-context read. That is the planner's
		// step, not the owner's: the planner is told to read and publish
		// again (the watcher imports it), the owner reads a plain line.
		w.tellMarshalDraftRejected(draftRejectNotice("the draft has no current project context read; call marshal_project_contract_context first"))
		w.RecordActivity(draftContextReadActivity)
		return draftContextReadActivity, nil
	}
	if err != nil {
		return result, fmt.Errorf("Marshal draft rejected: %w", err)
	}
	imported = true
	m.mu.Lock()
	m.runID, m.service, m.provider, m.amended, m.pending = runID, service, provider, false, nil
	m.approvals = nil
	m.mu.Unlock()
	w.clearDraftRejected()
	return result + "\n" + w.publishImportedPlan(ctx, m, service, runID, provider, run), nil
}

// wakeRecoveredReview is called after the recovered chat and panel are ready.
// A saved hand-in is not evidence that a reviewer survived process exit.
// In the default edition's Manual mode a hand-in waits for the owner's own
// review command: nothing is typed into the chat (the Board shows the task).
func (w *Workspace) wakeRecoveredReview(runID string, run marshal.Run) {
	if run.State != marshal.Reviewing || run.Pause != nil || run.Operation != nil || w.marshalDriving(runID) {
		return
	}
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		// In Manual mode the review is the owner's own order: From you
		// offers it, and the Marshal is never told to resume by itself.
		return
	}
	for _, task := range run.Tasks {
		if task.State == marshal.HandedIn {
			w.tellMarshal(marshalNotePrefix + fmt.Sprintf("Recovered run %s has a handed-in task %s waiting for review. No review is running in this process. Resume the run now with the proposal {\"action\":\"resume\"} through your proposal channel so the runtime retries the pending review and continues the queue.", runID, task.PlanTaskID))
			return
		}
	}
}

func (w *Workspace) marshalSetModel(ctx context.Context, args []string) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("usage: /marshal model <%s>", marshalProviderUsage)
	}
	provider := canonicalNeutralProvider(args[0])
	if provider == "opencode" {
		return "", errors.New(providerspec.OpenCodeWorkerOnly)
	}
	if !slices.Contains(app.PlannerProviders(), provider) {
		return "", fmt.Errorf("unknown Marshal model provider %q; use %s", args[0], marshalProviderNames)
	}
	m := w.marshalSession()
	m.mu.Lock()
	before := m.provider
	m.mu.Unlock()
	cur := "the current one"
	if before != "" {
		cur = marshalDisplayName(before)
	}
	name := marshalDisplayName(provider)
	// Validate before persisting or touching the current chat.
	if _, err := project.FindBinary(provider); err != nil {
		return "", fmt.Errorf("The Marshal stays %s: %s is not installed. Install it and try again.", cur, name)
	}
	m.mu.Lock()
	var busyErr error
	if m.marshalStepLocked() {
		busyErr = m.busyErrorLocked("model")
	}
	m.mu.Unlock()
	if busyErr != nil {
		return "", busyErr
	}
	root := w.providerRoot()
	w.picker.selectionMu.Lock()
	savedDefault := project.SavedPlanner(root)
	if err := w.savePlannerProvider(root, provider); err != nil {
		w.picker.selectionMu.Unlock()
		return "", fmt.Errorf("The Marshal stays %s: the choice could not be saved in this project.", cur)
	}
	pickerWasOpen := w.closePicker()
	w.picker.selectionMu.Unlock()
	if pickerWasOpen {
		defer w.releaseLaunchPending()
	}
	w.chat.mu.Lock()
	chatOpen, chatProvider := w.chat.tr != nil, w.chat.provider
	w.chat.mu.Unlock()
	prevProvider := ""
	switch {
	case chatOpen && chatProvider != "":
		prevProvider = canonicalNeutralProvider(chatProvider)
	case before != "":
		prevProvider = canonicalNeutralProvider(before)
	case savedDefault != "":
		prevProvider = canonicalNeutralProvider(savedDefault)
	}
	switched := prevProvider != "" && prevProvider != provider
	// A chat that could not start on the old provider starts on the new one.
	replace := switched && (chatOpen || w.chat.startFailed.Load() != nil)
	if replace {
		// Only this explicit operator command may stop the planning chat.
		if err := w.closeChatForRestart(ctx); err != nil {
			return "", fmt.Errorf("default Marshal provider saved as %s, but its chat was not started: %w", name, err)
		}
	}
	m.mu.Lock()
	m.provider = provider
	if switched {
		m.switchedFrom = prevProvider
	}
	runID := m.runID
	m.mu.Unlock()
	answer := "The Marshal is now " + name + "."
	if !replace && app.AgyCannotPlan(provider) {
		answer += " " + providerspec.AgyNotGovernedMarshal
	}

	// An open run keeps the service wired with the old Marshal until it is
	// rebuilt: re-wire it from the new provider, the way a TUI restart does.
	if runID != "" && w.runtime != nil {
		service, _, _, err := w.marshalService(ctx, runID)
		if err != nil {
			answer += " The current run keeps its Marshal until the next restart."
		} else {
			m.mu.Lock()
			m.service = service
			m.mu.Unlock()
			if run, serr := service.Snapshot(ctx, runID); serr == nil {
				w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "the Marshal is now "+name))
			}
		}
	}
	if replace {
		var err error
		if w.runtime != nil {
			_, err = w.marshalChat(ctx)
		} else {
			err = w.startMarshalChat(ctx, root)
		}
		if err != nil {
			if w.reportMarshalStartFailure(err) {
				return "", fmt.Errorf("The Marshal is now %s. %w", name, err)
			}
			return "", fmt.Errorf("The Marshal is now %s, but its chat did not start. Open Ctrl+K, select Change the Marshal and choose it again.", name)
		}
		if _, hasGoal := w.marshalGoalHandoff(root); hasGoal {
			w.RecordActivity("Handed off the active goal to " + name + ".")
		}
	}
	return answer, nil
}

// closeChatForRestart closes the Marshal chat and the draft watcher tied to
// it, so neither can act for the old provider or the old work mode once the
// next chat starts. The only error is ctx ending first; the chat is closed
// then too.
func (w *Workspace) closeChatForRestart(ctx context.Context) error {
	return w.stopChatForRestart("")(ctx)
}

// stopChatForRestart closes the chat. The returned function ends its draft
// watcher and waits for it; it is called without launchMu. mode is the work mode
// that was chosen, or empty when the chat closes for another reason.
func (w *Workspace) stopChatForRestart(mode string) func(context.Context) error {
	w.endNativeChat(false, mode, true)
	m := w.marshalSession()
	m.mu.Lock()
	cancel, done := m.draftCancel, m.draftDone
	m.mu.Unlock()
	return func(ctx context.Context) error {
		if cancel != nil {
			cancel()
		}
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
}

// chooseMarshalProvider returns the Marshal app.PickReadyMarshal names for this
// project. An automatic pick is then written as the project's default provider
// so every later launch and every other surface agrees on it, and the owner is
// told. When the choice is the owner's, the words say how to make it.
func (w *Workspace) chooseMarshalProvider(ctx context.Context) (string, string) {
	root := w.providerRoot()
	cands := w.plannersOnce(ctx)
	pick := app.PickReadyMarshal(ctx, root, func(provider string) bool {
		return !needsPlannerChoice(cands()) && slices.Contains(readyPlanners(cands()), provider)
	})
	if pick.SetupNeeded() {
		return "", pick.Blocker
	}
	if pick.Saved {
		return pick.Provider, "Marshal model: the default provider."
	}
	note := "Marshal model selected automatically."
	if root != "" {
		if err := w.savePlannerChoice(root, pick.Provider); err != nil {
			note += " The choice was not saved: " + err.Error()
		} else if installed := installedPlanners(func(name string) bool { _, err := v2ProbeParts.lookPath(name); return err == nil }); len(installed) > 1 {
			w.RecordActivity(plannerSentence(pick.Provider, cands()))
		} else {
			w.RecordActivity(plannerSentence(pick.Provider, nil))
		}
	}
	return pick.Provider, note
}

func (w *Workspace) marshalService(ctx context.Context, runID string) (*app.MarshalService, string, string, error) {
	if w.runtime == nil {
		return nil, "", "", errors.New("the MARSHAL runtime is not attached to this workspace; reopen MARSHAL in an initialized project")
	}
	m := w.marshalSession()
	m.mu.Lock()
	provider := m.provider
	m.mu.Unlock()
	if w.executionClient != nil && w.executionHost == nil {
		// Detached views use the bare service for persisted snapshots. Wiring
		// drivers here would select and persist a terminal-local provider.
		service := w.runtime.Marshal()
		if service == nil {
			return nil, "", "", errors.New("no project is open")
		}
		return service, provider, "Execution is owned by the host.", nil
	}
	note := ""
	if provider == "" {
		if w.runtime.Marshal() == nil {
			return nil, "", "", errors.New("no project is open")
		}
		provider, note = w.chooseMarshalProvider(ctx)
		if provider == "" && runID == "" {
			return nil, "", note, errors.New(note)
		}
	}
	service, err := w.marshalServiceForProvider(provider)
	return service, provider, note, err
}

func (w *Workspace) marshalServiceForProvider(provider string) (*app.MarshalService, error) {
	m := w.marshalSession()
	service, err := w.runtime.MarshalWired(app.MarshalWiring{Provider: provider, RunManagementOnly: provider == "", Approver: m.approver, SessionID: w.sessionID, TurnModel: w.ownerMarshalModel})
	if err != nil {
		return nil, err
	}
	service.ReservedMergeRequest = w.queueReservedMergeApproval
	w.wrapServiceDrivers(service)
	service.RecordActivity = w.RecordActivity
	service.TellPlanner = w.tellPlannerOnce
	service.QuotaLeft = w.providerLeft
	service.ModelQuotaLeft = w.providerModelLeft
	w.runtime.SetQuotaReader(w.providerLeft)
	w.runtime.SetModelQuotaReader(w.providerModelLeft)
	service.ModelRoomSince = w.providerModelRoomSince
	w.runtime.SetModelRoomReader(w.providerModelRoomSince)
	// Admission refuses a build on a provider the Board shows signed out.
	service.SignedOut = w.providerSignedOut
	// A temporary host lane cap lowers the cap new admissions use.
	service.LaneCap = w.thermalLaneCap
	// The hooks take the run being dispatched, not runID: a draft that
	// supersedes the run keeps this service for the new run ID, and a hold
	// applies to that new run (board_change.go).
	service.HeldTask = m.isHeldFor
	service.ClaimDispatch = m.claimDispatch
	service.HoldChanged = m.holdChanged
	return service, nil
}

// errMarshalBusy refuses a Marshal operation while another one runs.
var errMarshalBusy = errors.New("a Marshal operation is already running")

// errMarshalPausedByYou answers continue while the running step is
// the run waiting for the person's own pause (/pause); /resume lifts it.
var errMarshalPausedByYou = errors.New("the run is stopped. Choose Ctrl+K Continue or use the Web Continue button")

// resumeRefusal is why continue could not reserve the session. While
// the person's pause holds runID, the running step is the run waiting for
// that pause, so the answer names /resume instead of a busy operation; the
// reservation itself is unchanged.
func (m *marshalSession) resumeRefusal(runID string, err error) error {
	if errors.Is(err, errMarshalBusy) && m.pausedFor(runID) {
		return marshal.NewRefusalError(marshal.RefusalReceipt{
			Code:         marshal.RefusalCodePausedByOwner,
			Blocker:      m.currentBlocker(),
			Effects:      marshal.EffectsNone,
			NextCommands: []string{"/continue"},
			Message:      errMarshalPausedByYou.Error(),
		}, errMarshalPausedByYou)
	}
	return err
}

func (m *marshalSession) nextHolderIDLocked() string {
	m.holderSeq++
	if id, err := model.NewID("op-"); err == nil && id != "" {
		return id
	}
	return fmt.Sprintf("op-%d", m.holderSeq)
}

func (m *marshalSession) currentBlockerLocked() *marshal.OperationHolder {
	if !m.busy && !m.hostRunning.Load() {
		return nil
	}
	if m.holder != nil {
		cp := m.holder.Clone()
		if cp.RunID == "" && m.runID != "" {
			cp.RunID = m.runID
		}
		return cp
	}
	return &marshal.OperationHolder{
		ID:    "active",
		RunID: m.runID,
		Kind:  "marshal_operation",
		Title: "Marshal operation",
	}
}

func (m *marshalSession) currentBlocker() *marshal.OperationHolder {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentBlockerLocked()
}

func (m *marshalSession) busyErrorLocked(_ string) error {
	return marshal.NewRefusalError(marshal.RefusalReceipt{
		Code:    marshal.RefusalCodeBusy,
		Blocker: m.currentBlockerLocked(),
		Effects: marshal.EffectsNone,
		// The Marshal also reads this refusal. A Stop order would end the running step.
		NextCommands: []string{"/status"},
		Message:      errMarshalBusy.Error(),
	}, errMarshalBusy)
}

func (m *marshalSession) busyErrorIfBusy(requestedOp string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.busy && !m.hostRunning.Load() {
		return nil
	}
	return m.busyErrorLocked(requestedOp)
}

// marshalReserve owns the session until the background operation finishes.
func (m *marshalSession) reserve() (context.Context, context.CancelFunc, error) {
	return m.reserveContext(context.Background())
}

// Commands may end before a reserved operation or paused native turn does.
// Retain values, including current trusted owner identity, while keeping the
// operation's cancellation owned by Marshal stop and workspace shutdown.
func (m *marshalSession) reserveContext(parent context.Context) (context.Context, context.CancelFunc, error) {
	ctx, _, cancel, err := m.reserveWithHolder(parent, marshal.OperationHolder{
		Kind:  "marshal_operation",
		Title: "Marshal operation",
	})
	return ctx, cancel, err
}

func (m *marshalSession) reserveWithHolder(parent context.Context, meta marshal.OperationHolder) (context.Context, string, context.CancelFunc, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy || m.hostRunning.Load() {
		return nil, "", nil, m.busyErrorLocked(meta.Kind)
	}
	if meta.ID == "" {
		meta.ID = m.nextHolderIDLocked()
	}
	if meta.RunID == "" {
		meta.RunID = m.runID
	}
	if meta.Kind == "" {
		meta.Kind = "marshal_operation"
	}
	if meta.Title == "" {
		meta.Title = "Marshal operation"
	}
	if meta.StartedAt.IsZero() {
		meta.StartedAt = time.Now().UTC()
	}
	ctx, cancelCause := context.WithCancelCause(context.WithoutCancel(parent))
	cancel := func() { cancelCause(marshalCancelled{source: m.loadStopSource()}) }
	m.busy, m.cancel, m.holder = true, cancel, meta.Sanitized()
	m.stopCause = ""
	m.stopSource.Store(nil)
	m.running.Store(true)
	return ctx, m.holder.ID, cancel, nil
}

func (m *marshalSession) updateHolder(holderID, runID, taskID, kind, title string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.busy || m.holder == nil {
		return
	}
	if holderID != "" && m.holder.ID != holderID {
		return
	}
	updated := m.holder.Clone()
	if runID != "" {
		updated.RunID = runID
	}
	if kind != "" {
		updated.Kind = kind
		updated.TaskID = taskID
	} else if taskID != "" {
		updated.TaskID = taskID
	}
	if title != "" {
		updated.Title = title
	}
	m.holder = updated.Sanitized()
}

func (w *Workspace) reserveMarshalOperation(ctx context.Context) (context.Context, context.CancelFunc, error) {
	runCtx, _, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{
		Kind:  "marshal_operation",
		Title: "Marshal operation",
	})
	return runCtx, cancel, err
}

func (w *Workspace) reserveMarshalOperationAs(ctx context.Context, meta marshal.OperationHolder) (context.Context, string, context.CancelFunc, error) {
	if w.executionClient != nil {
		if snapshot, err := w.executionClient.Snapshot(ctx, control.MarshalExecution{}); err == nil && snapshot.MarshalExecution.Running {
			return nil, "", nil, errMarshalBusy
		}
		if w.executionHost == nil {
			// The remote host authenticates admission. Reserving a terminal
			// projection must not provision local capability grants.
			return w.marshalSession().reserveWithHolder(context.WithoutCancel(ctx), meta)
		}
	}
	// Bind only through the workspace's existing trusted owner composition.
	// Caller context values and labels never create local operator authority.
	ownerCtx, err := w.marshalOperationOwnerContext(context.WithoutCancel(ctx))
	if err != nil {
		return nil, "", nil, err
	}
	return w.marshalSession().reserveWithHolder(ownerCtx, meta)
}

// hostRunContext carries the workspace's owner authority with a command that
// starts or continues a run. The socket of a host elsewhere adds it itself; a
// host in this process, the one behind the Web Board, gets it here. Without
// it the worker builds, and the review of its hand-in is refused.
func (w *Workspace) hostRunContext(ctx context.Context) (context.Context, error) {
	if w.executionHost == nil {
		return ctx, nil
	}
	return w.marshalOperationOwnerContext(ctx)
}

func (m *marshalSession) finish(cancel context.CancelFunc) {
	m.finishWithNativeTurn(cancel, false)
}

func (m *marshalSession) finishWithNativeTurn(cancel context.CancelFunc, nativeTurnWaiting bool) {
	m.finishHolder("", cancel, nativeTurnWaiting)
}

// trackDetached keeps a default-edition Manual function's cancel, which
// holds no reservation, reachable by Stop and shutdown until the
// returned done is called. A function that runs on the Marshal's own model
// (usesMarshal: a review or planning stage, not a build or merge) still counts
// as a Marshal step, so a Marshal switch or chat restart waits for it and
// applies when it finishes.
func (m *marshalSession) trackDetached(cancel context.CancelFunc, usesMarshal bool) (done func()) {
	m.mu.Lock()
	if m.detached == nil {
		m.detached = map[string]context.CancelFunc{}
	}
	m.holderSeq++
	key := fmt.Sprintf("manual-%d", m.holderSeq)
	m.detached[key] = cancel
	if usesMarshal {
		m.marshalTurns++
	}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.detached, key)
		var drain func()
		if usesMarshal {
			m.marshalTurns--
			if m.marshalTurns == 0 && !m.busy && (m.nextProvider != "" || len(m.nextTaskMoves) > 0 || len(m.nextStop) > 0) {
				drain = m.onIdle
			}
		}
		m.mu.Unlock()
		if drain != nil {
			drain()
		}
	}
}

// marshalStepLocked reports whether a step holds the Marshal: the reservation,
// a hosted step, or a default-edition Manual function on the Marshal's model.
func (m *marshalSession) marshalStepLocked() bool {
	return m.busy || m.hostRunning.Load() || m.marshalTurns > 0
}

// finishHolder releases the active reservation only when holderID matches the
// current holder (or holderID is empty for legacy callers). A mismatched
// holderID never clears another operation's reservation.
func (m *marshalSession) finishHolder(holderID string, cancel context.CancelFunc, nativeTurnWaiting bool) bool {
	m.mu.Lock()
	if holderID != "" && (m.holder == nil || m.holder.ID != holderID) {
		m.mu.Unlock()
		return false
	}
	m.busy, m.cancel, m.holder = false, nil, nil
	m.running.Store(false)
	if nativeTurnWaiting {
		// A paused native turn still owns this context after the orchestration
		// operation releases its reservation. Preserve its owner stop handle
		// independently of any later resume operation's cancellation context.
		m.nativeCancels = append(m.nativeCancels, cancel)
	}
	drain := m.onIdle
	queued := m.nextProvider != "" || len(m.nextTaskMoves) > 0 || len(m.nextStop) > 0
	m.mu.Unlock()
	if !nativeTurnWaiting && cancel != nil {
		cancel()
	}
	// A Marshal switch queued while this step ran takes over now that the
	// reservation is released and nothing else is running.
	if queued && drain != nil {
		drain()
	}
	return true
}

func (w *Workspace) marshalPublish(m *marshalSession, runID string, p *MarshalPanel) {
	m.mu.Lock()
	service := m.service
	current := m.runID == runID
	m.mu.Unlock()
	if !current {
		return
	}
	p.workerRates = nil
	bare := service == nil
	if bare && w.runtime != nil && p.run.State != "" {
		// The host has opened no service of its own while it follows a run. The
		// Board it shares with the Web still names the workers.
		if stored := w.runtime.Marshal(); stored != nil && stored.Store != nil {
			service = stored
		}
	}
	if service != nil {
		p.manualReviews = readManualReviewOutcomes(context.Background(), service.Store, p)
		p.manualMerges = readManualMergeOptions(context.Background(), service.Store, p)
		p.deliveryStop = w.readDeliveryStop(context.Background(), p)
		w.noteRunWaits(service, runID, p)
		// The feed reads only decisions it has not seen; the rest come
		// from its cache, so a publish per run step stays one indexed query.
		if service.Store == nil {
			p.Board.Stale = true
		} else if events, _, _, err := w.boardFeed.read(context.Background(), service.Store, runID); err == nil {
			p.Board = w.projectBoard(p, events)
			// Web shares this snapshot even when the terminal is in classic mode.
			p.workerRates = readWorkerRates(context.Background(), service.Store.GetMarshalHandIn, p)
			if report, reportErr := service.CompletionReport(context.Background(), runID); reportErr == nil {
				p.Report = &report
			}
		} else {
			p.Board.Stale = true
		}
	}
	if bare && service != nil && app.CanUseAmendedPlan(p.run) {
		w.noteApprovedAmendment(service, p)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runID == runID {
		// A run that has just closed opens the "what next?" card, compared
		// against the previously published panel so a re-publish of the
		// closed run does not re-open it (board_next.go).
		prev := w.marshalPanel()
		w.noteRunClosed(prev, p)
		// In Auto the Marshal chat is told when the run starts and when it
		// pauses and why (marshal_run_notices.go).
		w.noteRunMoved(prev, p)
		changes := taskChangeFeed(prev, p)
		if len(changes) > 0 || prev != nil && prev.RunID == p.RunID && (prev.run.State != p.run.State || prev.run.DeliveryKind != p.run.DeliveryKind) {
			// The planner gets every task's state whenever one changes, through
			// the same hidden feed marshal_status reads, never typed into the chat.
			if states := taskStatesText(p); states != "" {
				changes = append(changes, feedLine{Text: "Task states now: " + states + "."})
			}
		}
		w.recordChatFeed(changes...)
		w.setMarshalPanel(p)
		w.clearMootAsk(prev, p)
		w.retireSupersededCards(prev, p)
		if p.run.ArchitectureProgress != "" && (prev == nil || prev.run.ArchitectureProgress != p.run.ArchitectureProgress) {
			w.refreshGatesSoon()
		}
	}
}

func marshalNumber(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func (w *Workspace) marshalStart(ctx context.Context, goal string) (string, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return marshalUsage, nil
	}
	if w.runtime == nil || w.runtime.Marshal() == nil {
		return "", errors.New("Marshal planning requires an attached project runtime; reopen MARSHAL in an initialized project")
	}
	if manual, err := w.manualMode(ctx); err != nil {
		return "", err
	} else if manual {
		return "", errors.New("use /marshal plan to draft requirements and design in Manual mode")
	}
	if editionExtreme {
		return w.startAutoGoalPlanning(ctx, goal)
	}
	m := w.marshalSession()
	runCtx, holderID, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{
		Kind:  "plan",
		Title: "Planning Marshal run",
	})
	if err != nil {
		return "", err
	}
	runID := fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	m.updateHolder(holderID, runID, "", "", "")
	m.mu.Lock()
	m.runID, m.service, m.amended, m.pending = runID, nil, false, nil
	provider := m.provider
	m.approvals = nil
	m.mu.Unlock()
	w.marshalPublish(m, runID, &MarshalPanel{RunID: runID, Provider: provider, State: marshal.Drafting, Note: "preparing and drafting a plan…"})
	w.startMarshalBackground(runCtx, func(runCtx context.Context) {
		defer m.finishHolder(holderID, cancel, false)
		if w.executionClient != nil && w.executionHost == nil {
			id := uuid.NewString()
			_, err := w.executionClient.Submit(runCtx, control.Command{RequestID: id, IdempotencyKey: id, ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: runID, Operation: control.MarshalPlan{Goal: goal}})
			if err != nil {
				w.marshalPlanningFailed(m, runID, "", err)
			}
			return
		}
		service, selected, note, err := w.marshalService(runCtx, runID)
		if err == nil && selected == "" {
			err = errors.New(note)
		}
		if err != nil {
			w.marshalPlanningFailed(m, runID, "", err)
			return
		}
		m.mu.Lock()
		if m.runID != runID || runCtx.Err() != nil {
			m.mu.Unlock()
			return
		}
		m.service, m.provider = service, selected
		m.mu.Unlock()
		w.marshalPublish(m, runID, &MarshalPanel{RunID: runID, Provider: selected, State: marshal.Drafting, Note: "drafting a plan… " + note})
		if bin, findErr := project.FindBinary(selected); findErr == nil {
			if err := w.preflightProviderAuth(runCtx, marshalChatProvider(selected), bin, nil); err != nil {
				w.marshalPlanningFailed(m, runID, selected, err)
				return
			}
		}
		if w.executionClient != nil {
			if w.executionHost != nil {
				if err := w.executionHost.BindMarshal(runID, service); err != nil {
					w.marshalPlanningFailed(m, runID, "", err)
					return
				}
			}
			id := uuid.NewString()
			_, err := w.executionClient.Submit(runCtx, control.Command{RequestID: id, IdempotencyKey: id, TargetID: runID, Operation: control.MarshalPlan{Goal: goal}})
			if err != nil {
				w.marshalPlanningFailed(m, runID, "", err)
			}
			return
		}
		settings, settingsErr := service.Store.GetMarshalSettings(runCtx, service.ProjectID)
		if settingsErr != nil {
			w.marshalPlanningFailed(m, runID, selected, settingsErr)
			return
		}
		run, err := service.StartPlanning(runCtx, runID, goal, settings.Value.Budget)
		if runCtx.Err() != nil {
			return
		}
		if err != nil {
			w.marshalPlanningFailed(m, runID, selected, err)
			return
		}
		w.marshalPublish(m, runID, newMarshalPanel(runID, selected, run, "plan drafted: "+count(len(run.Tasks), "task", "tasks")))
	})
	return "The Marshal is drafting a plan for: " + goal, nil
}

// marshalPlanNeedsGoal answers /marshal plan <text> (and /marshal <goal
// text>) when there is no goal: planning works from a confirmed goal.
const marshalPlanNeedsGoal = "There is no goal yet, so there is nothing to plan. Tell the Marshal in the chat what you want built (it writes the goal with you), or use /goal <sentence>; planning starts once the goal is confirmed."

// marshalPlanningFailed publishes a planning failure on the run's panel. A
// run started before any goal existed is not a failure to keep on Home: it
// leaves no panel (a stale "planning failed: goal contract not found" once
// stayed beside the plan published later) and says what to do instead.
func (w *Workspace) marshalPlanningFailed(m *marshalSession, runID, provider string, err error) {
	if errors.Is(err, model.ErrGoalNotFound) || strings.Contains(err.Error(), model.ErrGoalNotFound.Error()) {
		m.mu.Lock()
		current := m.runID == runID
		if current {
			m.runID, m.service = "", nil
		}
		m.mu.Unlock()
		if current {
			if p := w.marshalPanel(); p != nil && p.RunID == runID {
				w.setMarshalPanel(nil)
			}
			w.memoryAnswer(marshalPlanNeedsGoal, false)
		}
		return
	}
	w.marshalPublish(m, runID, &MarshalPanel{RunID: runID, Provider: provider, State: marshal.Drafting, Note: "planning failed: " + err.Error()})
}

func (w *Workspace) marshalActive(ctx context.Context) (*marshalSession, *app.MarshalService, string, string, error) {
	m := w.marshalSession()
	m.mu.Lock()
	service, runID, provider := m.service, m.runID, m.provider
	m.mu.Unlock()
	target, _ := ctx.Value(pausedRunKey{}).(string)
	if service != nil && runID != "" {
		if target != "" && target != runID {
			return m, nil, "", "", errPausedRunChanged
		}
		if _, err := service.Snapshot(ctx, runID); err == nil {
			return m, service, runID, provider, nil
		} else if !errors.Is(err, model.ErrNotFound) {
			return m, nil, "", "", err
		}
		return m, nil, "", "", errors.New("No Marshal run yet; start one with /marshal chat")
	}
	if w.runtime == nil || w.runtime.Store() == nil {
		return m, nil, "", "", errors.New("No Marshal run yet; start one with /marshal chat")
	}
	recoveredID, _, err := w.latestAdmittedMarshalRun(ctx)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return m, nil, "", "", errors.New("No Marshal run yet; start one with /marshal chat")
		}
		return m, nil, "", "", err
	}
	if target != "" && target != recoveredID {
		return m, nil, "", "", errPausedRunChanged
	}
	service, provider, _, err = w.marshalService(ctx, recoveredID)
	if err != nil {
		return m, nil, "", "", err
	}
	run, err := service.Snapshot(ctx, recoveredID)
	if err != nil {
		return m, nil, "", "", err
	}
	m.mu.Lock()
	m.service, m.runID, m.provider = service, recoveredID, provider
	m.mu.Unlock()
	w.marshalPublish(m, recoveredID, newMarshalPanel(recoveredID, provider, run, "stored Marshal run recovered"))
	return m, service, recoveredID, provider, nil
}

func (w *Workspace) latestAdmittedMarshalRun(ctx context.Context) (string, marshal.Run, error) {
	// The attached identity admits the project; Marshal records use the
	// runtime's actual data project row. A canonical binding ID is not that
	// row's key, and must not turn a saved run into an empty recovery result.
	if w.runtime == nil || w.projectIdentity == "" || string(w.projectIdentity) != w.runtime.ProjectIdentity() {
		return "", marshal.Run{}, errors.New("Marshal recovery requires the admitted project identity")
	}
	bare := w.runtime.Marshal()
	if bare == nil || bare.ProjectID == "" {
		return "", marshal.Run{}, errors.New("no admitted Marshal data project")
	}
	id, record, err := w.runtime.Store().LatestMarshalRun(ctx, bare.ProjectID)
	return id, record.Value, err
}

func (w *Workspace) marshalUsePlan(ctx context.Context) (string, error) {
	manual, err := w.manualMode(ctx)
	if err != nil {
		return "", err
	}
	op, _ := ctx.Value(amendedPlanKey{}).(control.MarshalUsePlan)
	target, _ := ctx.Value(pausedRunKey{}).(string)
	if target == "" && !manual {
		if panel := w.marshalPanel(); panel != nil && (panel.run.State == marshal.AwaitingUser || panel.run.AmendmentPendingResume) {
			target = panel.RunID
		} else if panel == nil && w.runtime != nil {
			id, run, err := w.latestAdmittedMarshalRun(ctx)
			if err == nil && (run.State == marshal.AwaitingUser || run.AmendmentPendingResume) {
				target = id
			}
		}
	}
	var expected int64
	if target != "" {
		if w.runtime == nil {
			return "", model.ErrUnavailable
		}
		service := w.runtime.Marshal()
		if service == nil {
			return "", model.ErrUnavailable
		}
		record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, target)
		if err != nil {
			return "", err
		}
		if reworkDraft(record.Value) {
			return "", errors.New(reworkReady)
		}
		p, err := service.ApprovedAmendment(ctx, record.Value)
		if err != nil {
			return "", err
		}
		current := control.MarshalUsePlan{PlanID: p.ID, PlanVersion: p.Version}
		if op.PlanID != "" && op != current {
			return "", errors.New("the amended plan changed; look at the paused card again")
		}
		op, expected = current, record.Revision
	}

	if target == "" && manual && (w.executionClient == nil || w.executionHost != nil) {
		p, err := w.store.GetActivePlan(ctx, projectid.ID(w.runtime.ProjectIdentity()))
		if errors.Is(err, plan.ErrPlanNotFound) {
			return "", plainSentence("There is no approved plan to run yet.", err)
		}
		if err != nil {
			return "", err
		}
		return w.useManualPlan(ctx, p)
	}
	m := w.marshalSession()
	runCtx, holderID, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{
		Kind:  "use_plan",
		Title: "Running approved plan",
	})
	if err != nil {
		return "", err
	}
	started := false
	defer func() {
		if !started {
			m.finishHolder(holderID, cancel, false)
		}
	}()
	runID := target
	if runID == "" {
		runID = fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	}
	m.updateHolder(holderID, runID, "", "", "")
	if w.executionClient != nil && w.executionHost == nil {
		id := uuid.NewString()
		if _, err := w.executionClient.Submit(ctx, control.Command{RequestID: id, IdempotencyKey: id, ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: runID, ExpectedRevision: expected, Operation: op}); err != nil {
			return "", err
		}
		m.mu.Lock()
		m.runID, m.service, m.amended, m.pending = runID, nil, false, nil
		m.approvals = nil
		m.mu.Unlock()
		return "Approved plan submitted to the host; the panel will show the result.", nil
	}
	service, provider, _, err := w.marshalService(ctx, runID)
	if err != nil {
		return "", err
	}
	if w.executionClient != nil {
		if w.executionHost != nil {
			if err := w.executionHost.BindMarshal(runID, service); err != nil {
				return "", err
			}
		}
		ownerCtx, err := w.hostRunContext(ctx)
		if err != nil {
			return "", err
		}
		id := uuid.NewString()
		if _, err := w.executionClient.Submit(ownerCtx, control.Command{RequestID: id, IdempotencyKey: id, TargetID: runID, ExpectedRevision: expected, Operation: op}); err != nil {
			return "", err
		}
		m.mu.Lock()
		m.runID, m.service, m.provider, m.amended, m.pending = runID, service, provider, false, nil
		m.approvals = nil
		m.mu.Unlock()
		return "Approved plan submitted to the host; the panel will show the result.", nil
	}
	run, err := service.UseApprovedPlan(ctx, runID, op, expected)
	if errors.Is(err, plan.ErrPlanNotFound) {
		return "", plainSentence("There is no approved plan to run yet.", err)
	}
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.runID, m.service, m.provider, m.amended, m.pending = runID, service, provider, false, nil
	m.approvals = nil
	m.mu.Unlock()
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "approved plan bound"))
		return "Approved plan bound to the goal.", nil
	}
	w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "running the approved plan"))
	if err := w.bindCurrentMarshalChatRun(service.Repository, runID); err != nil {
		w.RecordActivity("Marshal chat recovery binding could not be saved: " + err.Error())
	}
	started = true
	w.startMarshalBackground(runCtx, func(runCtx context.Context) {
		keepNativeTurn := false
		defer func() { m.finishHolder(holderID, cancel, keepNativeTurn) }()
		keepNativeTurn = w.marshalExecute(runCtx, m, holderID, service, runID, provider)
	})
	return "The Marshal is carrying out the approved plan.", nil
}

// bindCurrentMarshalChatRun records the run the saved conversation belongs
// to. It changes recovery metadata only: provider, session and grants stay
// those of the open chat, which writes the same file under the same lock.
func (w *Workspace) bindCurrentMarshalChatRun(root, runID string) error {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	saved := loadChatBinding(root)
	if saved.RunID == runID {
		return nil
	}
	saved.RunID = runID
	return saveChatBinding(root, saved)
}

func (w *Workspace) marshalApproveProcess05Task(ctx context.Context, args []string) (string, error) {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return "", errors.New("usage: /marshal approve-task <approval-id>")
	}
	return w.approveProcess05Task(ctx, args[0], uuid.NewString(), false)
}

func (w *Workspace) approveProcess05Task(ctx context.Context, approvalID, requestID string, requireDecisionWriter bool) (string, error) {
	return w.decideProcess05Task(ctx, approvalID, requestID, requireDecisionWriter, true, nil)
}

func (w *Workspace) decideProcess05Task(ctx context.Context, approvalID, requestID string, requireDecisionWriter, allow bool, card *taskApprovalCard) (string, error) {
	_, service, runID, _, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil {
		return "", err
	}
	if card != nil {
		if card.run != runID || !slices.ContainsFunc(run.Tasks, func(task marshal.Task) bool {
			return task.PlanTaskID == card.task && app.TaskCommandDigest(task) == card.attempt
		}) {
			return "", errors.New("the task attempt changed")
		}
	}
	if w.runtime == nil {
		return "", errors.New("Process 05 runtime is unavailable")
	}
	execService := w.runtime.Execution()
	runs, err := execService.ListRuns(ctx)
	if err != nil {
		return "", err
	}
	bound := false
	for _, p05 := range runs {
		bound = bound || marshalProcess05ApprovalBound(run, p05, string(service.CanonicalPlanProjectID()), approvalID) || privateProcess05ApprovalBound(ctx, execService, run, p05, string(service.CanonicalPlanProjectID()), approvalID)
	}
	if !bound {
		return "", errors.New("approval does not belong to the active Marshal plan")
	}
	if requireDecisionWriter || editionExtreme || w.executionClient != nil {
		if control := w.controlSource(); control != nil {
			if authority, ok := control.Authority.(*runtimeControlAuthority); ok && authority != nil && authority.runtime != nil && authority.localControl != nil && authority.localControlErr == nil {
				record, resolveErr := authority.runtime.ResolveDecision(ctx, authority.sessionID, "execution:"+approvalID)
				if resolveErr != nil {
					return "", resolveErr
				}
				if card != nil && (!record.Pending || record.Digest != card.digest) {
					return "", errors.New("the selected approval changed")
				}
				reason := "approved in Marshal TUI"
				if card != nil {
					reason = "owner decision from the From you card"
				}
				if _, decErr := authority.submitApprovalDecision(authority.localControl.Context(ctx), app.ApprovalDecision{
					Envelope: app.CommandEnvelope{
						ProjectID:       authority.runtime.ProjectIdentity(),
						SessionID:       authority.sessionID,
						TargetID:        record.ID,
						ExpectedVersion: record.Version,
						IdempotencyKey:  requestID,
					},
					Digest:  record.Digest,
					Approve: allow,
					Reason:  reason,
				}); decErr != nil {
					return "", decErr
				}
				w.deliverApprovalNotices(context.WithoutCancel(ctx), runID)
				if card != nil {
					if panel := w.marshalPanel(); panel != nil && panel.RunID == runID {
						w.refreshBoardWaits(service, panel)
					}
					if !allow {
						return "Task approval declined.", nil
					}
				}
				return "Task approved. Choose Ctrl+K Continue or use the Web Continue button.", nil
			}
		}
	}
	if requireDecisionWriter || w.executionClient != nil {
		return "", errors.New("approval decision authority is unavailable")
	}
	if err := execService.Approve(ctx, approvalID, marshalOperator(), "approved in Marshal TUI"); err != nil {
		return "", err
	}
	w.deliverApprovalNotices(context.WithoutCancel(ctx), runID)
	return "Task approved. Choose Ctrl+K Continue or use the Web Continue button.", nil
}

func marshalProcess05ApprovalBound(run marshal.Run, p05 execution.ExecutionRun, projectID, approvalID string) bool {
	if p05.PlanID != run.PlanID || p05.PlanVersion != run.PlanVersion || string(p05.ProjectID) != projectID || p05.Delivery != execution.DeliveryPreserveBranch || p05.BaseCommit != run.BaseCommit || p05.State != execution.RunNeedsApproval || len(p05.Tasks) != len(run.Tasks) {
		return false
	}
	found := false
	for _, task := range run.Tasks {
		p05task, ok := p05.Tasks[task.PlanTaskID]
		if !ok || task.Mode != marshal.Governed || task.Worker != p05task.AssignedHarness {
			return false
		}
		if p05task.State == execution.TaskNeedsApproval && p05task.ApprovalID == approvalID {
			found = true
		}
	}
	return found
}

func (w *Workspace) marshalApprove(ctx context.Context) (string, error) {
	return w.marshalApproveReviewed(ctx, nil)
}

type resumeAmendmentKey struct{}

func (w *Workspace) marshalApproveReviewed(ctx context.Context, reviewed *app.PlanApprovalSnapshot, importedRun ...string) (string, error) {
	manual, err := w.manualMode(ctx)
	if err != nil {
		return "", err
	}
	if manual && len(importedRun) == 0 && (w.executionClient == nil || w.executionHost != nil) {
		if isAutomaticProposalContext(ctx) {
			return "", app.ErrManualStageRequiresOwner
		}
		return w.approveManualPlan(ctx, "", 0, reviewed)
	}
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	resumeRun, resumeAmendment := ctx.Value(resumeAmendmentKey{}).(string)
	if resumeAmendment && (resumeRun != runID || reviewed == nil) {
		return "", model.ErrConflict
	}
	if len(importedRun) != 0 && (manual || importedRun[0] != runID) {
		return "", model.ErrConflict
	}
	if err := refuseUnimportedMarshalDraft(service.Repository); err != nil {
		return "", err
	}
	if reviewed == nil && editionExtreme && !manual {
		run, readErr := service.Snapshot(ctx, runID)
		if readErr != nil {
			return "", readErr
		}
		if reworkDraft(run) {
			return reworkReady, nil
		}
		if run.State == marshal.Drafting && (marshalRunHasGovernedTask(run) || w.runReadiness(run).NeedsConfirmation) {
			m.mu.Lock()
			approving := m.approving
			m.mu.Unlock()
			if approving {
				return "Plan approval is already in progress; the panel will show the result.", nil
			}
			if err := w.queueMarshalRunProposal(marshalProposal{action: "approve"}); err != nil {
				return "", err
			}
			return "Review the plan and what it will change, then approve or deny it on the card.", nil
		}
	}
	if w.executionClient != nil {
		m.mu.Lock()
		pending := m.pending != nil
		m.mu.Unlock()
		if pending {
			return "", errors.New("host plan amendment approval is unavailable; nothing changed")
		}
		if reviewed == nil {
			snapshot, err := service.PlanApprovalSnapshot(ctx, runID)
			if err != nil {
				return "", err
			}
			reviewed = &snapshot
		}
		if w.executionHost != nil {
			if err := w.executionHost.BindMarshal(runID, service); err != nil {
				return "", err
			}
		}
		a, ok := w.controlSource().Authority.(*runtimeControlAuthority)
		if !ok || a == nil || a.localControl == nil {
			return "", errors.New("plan approval authority is unavailable")
		}
		id := uuid.NewString()
		_, err := w.executionClient.Submit(a.localControl.Context(ctx), control.Command{RequestID: id, IdempotencyKey: id, ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: runID, Operation: control.MarshalApprove{Reviewed: *reviewed, ResumeAmendment: resumeAmendment}})
		if err != nil {
			return "", err
		}
		return "Plan approval submitted; the panel will show the result.", nil
	}
	if !isAutomaticProposalContext(ctx) {
		w.resetAutomaticRefusalSuppression(runID, "")
	}
	runCtx, holderID, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{
		RunID: runID,
		Kind:  "approve",
		Title: "Approving and running plan",
	})
	if err != nil {
		if run, readErr := service.Snapshot(ctx, runID); readErr == nil && run.State != marshal.Drafting && run.ApprovalScopeDigest != "" {
			return "Plan already approved; the current operation will show its result.", nil
		}
		m.mu.Lock()
		approving := m.approving
		m.mu.Unlock()
		if approving {
			return "Plan approval is already in progress; the panel will show the result.", nil
		}
		return "", err
	}
	if reviewed == nil {
		snapshot, e := service.PlanApprovalSnapshot(ctx, runID)
		if e == nil {
			reviewed = &snapshot
		}
	}
	// Preserve asynchronous failure reporting and the last task snapshot when
	// the stored run cannot be read. Approve reports that error in the panel.
	run, readErr := service.Snapshot(ctx, runID)
	if len(importedRun) != 0 && (readErr != nil || run.PlanVersion != reviewed.PlanVersion+1) {
		m.finishHolder(holderID, cancel, false)
		return "", model.ErrConflict
	}
	m.mu.Lock()
	pending := m.pending
	m.mu.Unlock()
	already := readErr == nil && pending == nil && run.State != marshal.Drafting && run.ApprovalScopeDigest != ""
	if already && run.State != marshal.Approved {
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "already approved"))
		m.finishHolder(holderID, cancel, false)
		return "Plan already approved.", nil
	}
	m.mu.Lock()
	m.approving = true
	m.mu.Unlock()
	w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, "approving plan…"))
	ownerChange := readErr == nil && run.Pause != nil && run.Pause.Code == marshal.CodeOwnerChange
	w.startMarshalBackground(runCtx, func(runCtx context.Context) {
		keepNativeTurn := false
		defer func() {
			m.mu.Lock()
			m.approving = false
			m.mu.Unlock()
			m.finishHolder(holderID, cancel, keepNativeTurn)
		}()
		if pending != nil {
			if reviewed != nil {
				current, e := service.PlanApprovalSnapshot(runCtx, runID)
				if e != nil || current != *reviewed {
					w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, "approval expired; review plan pack again"))
					return
				}
			}
			if _, err := service.ApplyAmendDraftBound(runCtx, runID, pending.reason, pending.draft, pending.planVersion); err != nil {
				w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, "amendment failed: "+err.Error()))
				return
			}
			if reviewed != nil {
				current, e := service.PlanApprovalSnapshot(runCtx, runID)
				if e != nil || current.PackDigest != reviewed.PackDigest || current.Repository != reviewed.Repository || current.BaseCommit != reviewed.BaseCommit || current.TargetRef != reviewed.TargetRef {
					w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, "approval expired; review plan pack and delivery destination again"))
					return
				}
				reviewed = &current
			}
			m.mu.Lock()
			m.pending = nil
			m.mu.Unlock()
		}
		if err := refuseUnimportedMarshalDraft(service.Repository); err != nil {
			w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, err.Error()))
			return
		}
		if !already {
			m.grant(runID, "plan")
		}
		var snapshots []app.PlanApprovalSnapshot
		if reviewed != nil {
			snapshots = append(snapshots, *reviewed)
		}
		var run marshal.Run
		var err error
		if resumeAmendment {
			run, err = service.ApproveAndResumeAmendment(runCtx, runID, *reviewed)
		} else {
			run, err = service.Approve(runCtx, runID, snapshots...)
		}
		// A concurrent prior approval or failed attempt must not leave a grant
		// that could authorize a later amended plan.
		m.mu.Lock()
		delete(m.approvals, runID+"/plan")
		m.mu.Unlock()
		if err != nil {
			w.marshalPublish(m, runID, w.marshalFailurePanel(runID, provider, run, "approval failed: "+err.Error()))
			return
		}
		m.mu.Lock()
		m.amended = false
		m.mu.Unlock()
		if ownerChange {
			// The owner approved the changed plan, so the tasks held for the
			// change may start. The owner's own holds stay.
			w.releaseChange()
		}
		if run.AmendmentPendingResume || run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "plan approved"))
			return
		}
		if !run.HasPlanCheckRecheck() && !app.OwnerDeliveryRequired(run) && run.Settings.AcceptanceMode == marshal.AcceptMarshal && !run.ValidCloseAuthorization() {
			_ = w.queueMarshalRunProposal(marshalProposal{action: "deliver"})
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "approved · confirm automatic delivery, or continue for manual close"))
			return
		}
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "approved · running"))
		keepNativeTurn = w.marshalExecute(runCtx, m, holderID, service, runID, provider)
	})
	if already {
		if !app.OwnerDeliveryRequired(run) && run.Settings.AcceptanceMode == marshal.AcceptMarshal && !run.ValidCloseAuthorization() {
			return "Plan already approved; confirm automatic delivery, or continue for manual close.", nil
		}
		return "Plan already approved; starting queued tasks. The panel will show the result.", nil
	}
	return "Plan approval started; the panel will show the result.", nil
}

// marshalExecute runs while the caller owns the reserved operation.
func (w *Workspace) marshalExecute(ctx context.Context, m *marshalSession, holderID string, service *app.MarshalService, runID, provider string) bool {
	if w.executionClient != nil {
		if w.executionHost != nil {
			if err := w.executionHost.BindMarshal(runID, service); err != nil {
				w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, err.Error()))
				return false
			}
		}
		m.hostRunning.Store(true)
		_, err := w.executionClient.Submit(ctx, control.Command{RequestID: uuid.NewString(), IdempotencyKey: uuid.NewString(), TargetID: runID, Operation: control.MarshalExecute{}})
		if err != nil {
			m.hostRunning.Store(false)
			w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, err.Error()))
		}
		return false
	}
	run, err := service.Execute(ctx, runID, marshalTaskBrief, func(r marshal.Run) {
		if ctx.Err() == nil {
			updateExecutionHolder(m, holderID, runID, r)
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, r, "running"))
			w.queuePrivateProcess05Continuation(r)
			w.deliverApprovalNotices(ctx, runID)
		}
	})
	m.mu.Lock()
	cause := m.stopCause
	m.mu.Unlock()
	if cause == "" && ctx.Err() != nil {
		cause = marshalCancelSource(ctx)
	}
	if err != nil {
		if ctx.Err() != nil {
			w.logTUIError("run stopped ("+marshalCancelled{source: cause}.Error()+")", err)
		} else {
			w.logTUIError("run stopped", err)
		}
	}
	note, alert := marshalExecuteOutcome(run, err, ctx.Err() != nil, cause)
	panel := newMarshalPanel(runID, provider, run, note)
	panel.Stopped = err != nil
	w.marshalPublish(m, runID, panel)
	if alert && ctx.Err() == nil {
		// The panel line alone is invisible to the Marshal; its inbox carries
		// the same stop reason so it can act instead of asking the owner.
		_ = w.deliverEgressAlert(app.EgressAlert{RunID: runID, ParentRunID: runID, Kind: "run stopped", State: "stopped", Message: "Marshal run stopped: " + redaction.Diagnostic(err.Error())})
	}
	w.queuePrivateProcess05Continuation(run)
	w.deliverApprovalNotices(context.WithoutCancel(ctx), runID)
	// A run that stops for a new plan (a returned governed task, an amended
	// Process 04 plan) needs the Marshal's next draft imported; the watcher
	// of the launch that imported the last draft has already ended.
	w.ensureMarshalDraftWatch(w.workDir, provider, runID)
	return w.marshalNativeApprovalWaiting(service, run)
}

// deliverApprovalNotices drains durable approval outbox entries into the
// Marshal's accepting inbox without blocking lifecycle if the chat/inbox is
// absent or busy.
func (w *Workspace) deliverApprovalNotices(ctx context.Context, runID string) {
	if w.runtime == nil {
		return
	}
	root := w.runtime.ProjectRoot()
	if root == "" {
		root = w.workDir
	}
	if root == "" {
		return
	}
	// Each notice is one Activity line, written only once the Marshal's inbox
	// holds its full text. A replay (no run id: the chat was closed when they
	// were recorded) folds the lines it wrote into one.
	replay := runID == ""
	var replayed []string
	activity := func(entry store.NoticeOutboxEntry, rendered string) {
		line := noticeActivityLine(entry, rendered)
		if line == "" {
			return
		}
		if replay {
			replayed = append(replayed, line)
			return
		}
		w.RecordActivity(line)
	}
	_, deliveryErr := w.runtime.DeliverPendingNotices(ctx, "marshal-chat", runID, func(entry store.NoticeOutboxEntry, rendered string) error {
		view, err := openMarshalInbox(root)
		if err != nil {
			return err
		}
		if entry.Category == app.RunNoticeCategory || entry.Category == app.TaskNoticeCategory {
			var refusal *chatResultLine
			if entry.Category == app.TaskNoticeCategory && entry.Transition == app.TaskNoticeMergeRefused {
				var n app.RunNotice
				if err := json.Unmarshal([]byte(entry.PayloadJSON), &n); err != nil {
					return err
				}
				record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), entry.RunID)
				if errors.Is(err, model.ErrNotFound) {
					return nil
				}
				if err != nil {
					return err
				}
				refusal = &chatResultLine{run: entry.RunID, task: entry.TaskID, text: w.redactedLabel(rendered), at: time.Now(), inActivity: true, attempt: n.Attempt, commit: n.ResultCommit}
				if n.Attempt == 0 || refusal.obsolete(record.Value) {
					return nil
				}
			}
			if err := view.writeNotice(entry.EventID, runNoticeText(entry, rendered)); err != nil {
				return err
			}
			if refusal != nil {
				if !replay {
					w.queueChatResult(*refusal)
				}
				return nil
			}
			if entry.Category == app.TaskNoticeCategory && entry.Transition == app.TaskNoticeReviewReturned {
				// Both Boards read this notice from the durable return decision.
				return nil
			}
			if app.SavedResultNotice(entry) {
				// The owner reads the worker's last words here, so the line is
				// neither cut nor folded into the count of waiting notices.
				w.RecordActivity(chattransport.OneLine(strings.TrimSpace(rendered), 700))
				return nil
			}
			activity(entry, rendered)
			return nil
		}
		if entry.Category == app.LimitNoticeCategory {
			if err := view.writeNotice(entry.EventID, limitNoticeText(entry, rendered)); err != nil {
				return err
			}
			w.RecordActivity(limitNoticeActivityLine(entry, rendered))
			return nil
		}
		header := fmt.Sprintf("## MARSHAL approval %s · %s\n\n%s\n", entry.Transition, entry.ApprovalID, rendered)
		if entry.Command != "" {
			header += fmt.Sprintf("Command: `%s` (authority: %s, destination: %s)\n", entry.Command, entry.Authority, entry.Destination)
		}
		if err := view.writeNotice(entry.EventID, header+"\n"); err != nil {
			return err
		}
		activity(entry, rendered)
		return nil
	})
	if len(replayed) == 1 {
		w.RecordActivity(replayed[0])
	} else if len(replayed) > 1 {
		w.RecordActivity(fmt.Sprintf("%d notices were waiting for the Marshal and are in its inbox; latest: %s", len(replayed), replayed[len(replayed)-1]))
	}
	if deliveryErr != nil {
		w.logTUIError("approval notice delivery", deliveryErr)
	}
}

// replayMarshalNotices delivers every undelivered notice of the project,
// for a Marshal chat that was closed when they were recorded.
func (w *Workspace) replayMarshalNotices(ctx context.Context) {
	w.deliverApprovalNotices(context.WithoutCancel(ctx), "")
}

// runNoticeText is a run notice as the Marshal's inbox shows it: what
// happened to the run, why, and what moves it on. Every part is redacted.
func runNoticeText(entry store.NoticeOutboxEntry, rendered string) string {
	return app.MarshalNoticeText(entry, rendered)
}
func limitNoticeText(entry store.NoticeOutboxEntry, rendered string) string {
	return app.MarshalNoticeText(entry, rendered)
}

// noticeActivityLine is the one Activity line a run or approval outbox notice
// becomes: what happened, in the notice's own first words. "" when it has none.
func noticeActivityLine(entry store.NoticeOutboxEntry, rendered string) string {
	if app.LaneAdmissionNoticeDetail(entry) != "" {
		// The durable decision projects the notice and its diagnostic to both
		// Boards even when there is no Marshal inbox to deliver to.
		return ""
	}
	if entry.Category == app.RunNoticeCategory && entry.Transition == app.RunNoticeLimited {
		// recordLimitNotice wrote the refusal's one Activity line when it
		// was recorded; delivering it to the chat adds no second one.
		return ""
	}
	what := "Approval " + entry.Transition
	if entry.Category == app.RunNoticeCategory || entry.Category == app.TaskNoticeCategory {
		what = "Run " + entry.Transition
	}
	body := chattransport.OneLine(strings.TrimSpace(rendered), 160)
	if body == "" {
		return ""
	}
	return strings.TrimSpace(what) + ": " + body
}

// limitNoticeActivityLine is the single Activity line shown on the Boards for
// an adapter limit refusal.
func limitNoticeActivityLine(entry store.NoticeOutboxEntry, rendered string) string {
	return app.FormatLimitActivity(rendered, entry.Command)
}

// recordAdapterLimitNotice persists a typed adapter limit refusal through the
// durable notice outbox and delivers it to both Boards (Activity) and the
// Marshal chat inbox.
func (w *Workspace) recordAdapterLimitNotice(ctx context.Context, runID, source string, limit model.Limit) {
	if w == nil {
		return
	}
	if w.runtime != nil && w.runtime.Store() != nil {
		if err := w.runtime.RecordLimitNotice(ctx, runID, source, limit); err == nil {
			w.deliverApprovalNotices(context.WithoutCancel(ctx), runID)
			return
		}
	}
	w.RecordActivity(app.FormatLimitActivity(app.FormatLimitNoticeSummary(limit), limit.Action))
}

// recordAdapterLimitError records and delivers a limit notice when err carries
// a typed model.Limit.
func (w *Workspace) recordAdapterLimitError(ctx context.Context, runID, source string, err error) {
	if limit, ok := model.LimitOf(err); ok {
		w.recordAdapterLimitNotice(ctx, runID, source, limit)
	}
}

// reportResumeFailure shows a resume that did not go through on the Board
// and hands its recorded notice to the Marshal.
func (w *Workspace) reportResumeFailure(ctx context.Context, m *marshalSession, runID, provider string, run marshal.Run, err error) {
	w.marshalPublish(m, runID, w.marshalFailurePanel(runID, provider, run, resumeFailedPrefix+app.RedactApprovalText(err.Error())))
	w.deliverApprovalNotices(context.WithoutCancel(ctx), runID)
}

const resumeFailedPrefix = "Continue stopped: "

// Why a running Marshal step was cancelled: the person stopped it, or the
// workspace shut down under it. Neither is a failure of the run.
const (
	marshalStopByOwner  = "owner"
	marshalStopShutdown = "shutdown"
)

// noteMarshalShutdown marks the running step as cancelled by shutdown,
// before the workspace's workers are stopped under it.
func (w *Workspace) noteMarshalShutdown() {
	m := w.marshalSession()
	m.mu.Lock()
	if m.cancel != nil || len(m.nativeCancels) > 0 || len(m.detached) > 0 {
		m.stopCause = marshalStopShutdown
		m.storeStopSource(marshalStopShutdown)
	}
	m.mu.Unlock()
}

// marshalStopUnknown names a cancellation whose source was not recorded.
const marshalStopUnknown = "unknown"

// marshalCancelled is the cause a cancelled Marshal step's context carries,
// so whatever records the cancellation can name who stopped it. It still
// matches context.Canceled.
type marshalCancelled struct{ source string }

func (c marshalCancelled) Error() string {
	switch c.source {
	case marshalStopByOwner:
		return "cancelled by the owner's stop"
	case marshalStopShutdown:
		return "cancelled by MARSHAL shutting down"
	case marshalStopForClose:
		return "cancelled by the owner's close"
	}
	return "cancelled; the source is unknown"
}

func (c marshalCancelled) Is(target error) bool { return target == context.Canceled }

func (m *marshalSession) storeStopSource(source string) { m.stopSource.Store(&source) }

func (m *marshalSession) loadStopSource() string {
	if p := m.stopSource.Load(); p != nil && *p != "" {
		return *p
	}
	return marshalStopUnknown
}

// marshalCancelSource is who cancelled ctx: the owner, shutdown, or
// explicitly unknown when nothing recorded a source.
func marshalCancelSource(ctx context.Context) string {
	var c marshalCancelled
	if errors.As(context.Cause(ctx), &c) && c.source != "" {
		return c.source
	}
	return marshalStopUnknown
}

// marshalCancelNote is the panel note of a step cancelled for cause; a
// cancellation with no recorded cause says that its source is unknown.
func marshalCancelNote(cause string) string {
	switch cause {
	case marshalStopByOwner:
		return knownStopPrefix + "You stopped the run. Its state is kept." + knownStopGap + "Choose Ctrl+K Continue or use the Web Continue button."
	case marshalStopShutdown:
		return knownStopPrefix + "MARSHAL was interrupted by its own shutdown while the run was working. Its state is kept." + knownStopGap + "Choose Ctrl+K Continue or use the Web Continue button."
	case marshalStopForClose:
		return "Closing the run without delivering."
	}
	return knownStopPrefix + "MARSHAL was interrupted while the run was working and the source of the cancellation is unknown. Its state is kept." + knownStopGap + "Choose Ctrl+K Continue or use the Web Continue button."
}

// marshalExecuteOutcome is the panel note after Execute returns, and whether
// the stop is one the Marshal must be told of as a failure. A cancelled step
// is the person's stop or a shutdown, never an error of the run.
func marshalExecuteOutcome(run marshal.Run, err error, cancelled bool, cause string) (string, bool) {
	if err != nil && cancelled {
		return marshalCancelNote(cause), false
	}
	alert := err != nil && (run.Pause == nil || run.Pause.NoticeID == "")
	return marshalOutcomeNote(run, err), alert
}

func updateExecutionHolder(m *marshalSession, holderID, runID string, run marshal.Run) {
	if m == nil {
		return
	}
	switch run.State {
	case marshal.AwaitingUser:
		if run.Pause != nil && run.Pause.Code == marshal.CodePlanCheckFix {
			m.updateHolder(holderID, runID, "", "pause", "Finishing the recorded review")
		}
	case marshal.Reviewing:
		taskID := firstTaskInState(run, marshal.HandedIn)
		title := "Reviewing hand-in"
		if taskID != "" {
			title = "Reviewing task " + taskID
		}
		m.updateHolder(holderID, runID, taskID, "review", title)
	case marshal.Merging:
		taskID := firstTaskInState(run, marshal.Accepted)
		title := "Merging accepted work"
		if taskID != "" {
			title = "Merging task " + taskID
		}
		m.updateHolder(holderID, runID, taskID, "merge", title)
	case marshal.Verifying:
		m.updateHolder(holderID, runID, "", "verify", "Verifying merged run")
	case marshal.Dispatching:
		taskID := firstTaskInState(run, marshal.Dispatched)
		title := "Running Marshal tasks"
		if taskID != "" {
			title = "Running task " + taskID
		}
		m.updateHolder(holderID, runID, taskID, "dispatch", title)
	}
}

func firstTaskInState(run marshal.Run, state marshal.TaskState) string {
	for _, t := range run.Tasks {
		if t.State == state {
			return t.PlanTaskID
		}
	}
	return ""
}

func (w *Workspace) marshalNativeApprovalWaiting(service *app.MarshalService, run marshal.Run) bool {
	return w.runtime.MarshalNativeApprovalWaiting(service, run)
}

// marshalOutcomeNote says what the run is waiting for once Execute returns.
func marshalOutcomeNote(run marshal.Run, err error) string {
	if err != nil {
		if approvalRequiredRE.MatchString(err.Error()) {
			return "stopped: " + redaction.Diagnostic(err.Error())
		}
		if note := knownStopNote(err); note != "" {
			return note
		}
		if strings.Contains(err.Error(), "stderr:") {
			return knownStopPrefix + "Worker failed: " + adapter.DiagnosticSummary(redaction.Diagnostic(err.Error()), 1000)
		}
		return "The run stopped unexpectedly."
	}
	switch run.State {
	case marshal.Verifying:
		if editionExtreme && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto {
			return "integrated · resume for the final check and Deliver card"
		}
		return "verified · /marshal close to move the target branch"
	case marshal.AwaitingUser:
		if run.Pause != nil && run.Pause.Kind == "quota" {
			return "waiting for a provider limit to free up"
		}
		return "waiting for you"
	case marshal.Closed:
		return "done"
	case marshal.Drafting:
		if len(run.Tasks) > 0 {
			// The plan is written: nothing drafts any more.
			return "plan drafted: " + count(len(run.Tasks), "task", "tasks")
		}
		return string(run.State)
	default:
		return string(run.State)
	}
}

func marshalTaskBrief(t marshal.Task, bc app.BriefContext) string { return app.MarshalTaskBrief(t, bc) }

// marshalClose is the person's approval to move the target branch.
func (w *Workspace) marshalClose(ctx context.Context) (string, error) {
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err != nil {
		if strings.HasPrefix(err.Error(), "No Marshal run yet") {
			return "Nothing to close: there is no Marshal run yet.", nil
		}
		return "", err
	}
	m.mu.Lock()
	pending := m.pending != nil
	m.mu.Unlock()
	if pending {
		return "", errors.New("decide the proposed amendment before closing")
	}
	ownerDelivery := false
	if editionExtreme {
		run, err := service.Snapshot(ctx, runID)
		if err != nil {
			return "", err
		}
		ownerDelivery = app.OwnerDeliveryRequired(run)
		if ownerDelivery && (run.State == marshal.Verifying || isAutomaticProposalContext(ctx)) {
			return "", app.ErrOwnerDeliveryRequired
		}
	}
	if reply, done, err := w.marshalCloseTriage(ctx, m, service, runID, provider); done || err != nil {
		return reply, err
	}
	// A paused run has nothing to verify or deliver: closing it ends the run
	// and leaves its merged work on the integration branch.
	if record, rerr := service.Store.GetMarshalRun(ctx, service.ProjectID, runID); rerr == nil && record.Value.State == marshal.AwaitingUser && record.Value.Pause != nil {
		if err := m.busyErrorIfBusy("close"); err != nil {
			return "", err
		}
		return w.marshalCloseUndelivered(ctx, m, service, runID, provider)
	}
	if ownerDelivery {
		return "", app.ErrOwnerDeliveryRequired
	}
	if w.executionClient != nil {
		if w.executionHost != nil {
			if err := w.executionHost.BindMarshal(runID, service); err != nil {
				return "", err
			}
		}
		a, ok := w.controlSource().Authority.(*runtimeControlAuthority)
		if !ok || a == nil || a.localControl == nil {
			return "", errors.New("close authority is unavailable")
		}
		record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, runID)
		if err != nil {
			return "", err
		}
		id := uuid.NewString()
		_, err = w.executionClient.Submit(a.localControl.Context(ctx), control.Command{RequestID: id, IdempotencyKey: id, ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: runID, ExpectedRevision: record.Revision, Operation: control.MarshalClose{}})
		if err != nil {
			return "", err
		}
		return "Close submitted; the panel will show the result.", nil
	}
	if !isAutomaticProposalContext(ctx) {
		w.resetAutomaticRefusalSuppression(runID, "")
	}
	runCtx, holderID, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{
		RunID: runID,
		Kind:  "close",
		Title: "Closing Marshal run",
	})
	if err != nil {
		return "", err
	}
	w.startMarshalBackground(runCtx, func(runCtx context.Context) {
		defer m.finishHolder(holderID, cancel, false)
		m.grant(runID, "close")
		if err := service.Close(runCtx, runID); err != nil {
			if note := knownCloseStopNote(err); note != "" {
				// A refusal the person can fix is the Board's stop: its
				// reason, what to do, and Enter to close again.
				w.logTUIError("close stopped", err)
				panel := w.marshalPanelWithNote(runID, provider, note)
				panel.Stopped = true
				w.marshalPublish(m, runID, panel)
				return
			}
			w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, "close failed: "+err.Error()))
			return
		}
		if run, err := service.Resume(runCtx, runID); err == nil {
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "closed"))
		}
	})
	return "Closing Marshal run; the panel will show the result.", nil
}

func (w *Workspace) marshalStop() string { return w.marshalStopFor(marshalStopByOwner) }

// marshalStopFor cancels the running Marshal step, recording why so its
// outcome names the person's stop or the shutdown instead of an error.
func (w *Workspace) marshalStopFor(cause string) string {
	if cause == marshalStopByOwner {
		if a, ok := w.runningManualAttempt(context.Background()); ok {
			if err := w.stopManualAttempt(context.Background(), a.RunID, a.RequestID); err != nil {
				return "Could not stop the Manual attempt: " + err.Error()
			}
			return "Stop requested for " + a.TaskID + "."
		}
	}
	if w.executionClient != nil && cause == marshalStopByOwner {
		m := w.marshalSession()
		m.mu.Lock()
		id := m.runID
		m.mu.Unlock()
		if id == "" {
			if snap, err := w.executionClient.Snapshot(context.Background(), control.MarshalExecution{}); err == nil {
				id = snap.MarshalExecution.RunID
			}
		}
		_, err := w.executionClient.Submit(context.Background(), control.Command{RequestID: uuid.NewString(), IdempotencyKey: uuid.NewString(), TargetID: id, Operation: control.MarshalStop{}})
		if err != nil {
			return "Could not stop: " + err.Error()
		}
		return "Stopping the Marshal operation. Its state is kept."
	}
	m := w.marshalSession()
	m.mu.Lock()
	cancel := m.cancel
	if (cancel != nil || len(m.nativeCancels) > 0 || len(m.detached) > 0) && m.stopCause == "" {
		m.stopCause = cause
		m.storeStopSource(cause)
	}
	waiting := m.nativeCancels
	m.nativeCancels = nil
	for _, stop := range m.detached {
		waiting = append(waiting, stop)
	}
	m.detached = nil
	// A stop's action queued behind the step is dropped with it.
	m.nextStop = nil
	m.nextStopBinding = ""
	m.mu.Unlock()
	if cancel == nil && len(waiting) == 0 {
		return marshalNothingToStop
	}
	if cancel != nil {
		cancel()
	}
	for _, stop := range waiting {
		stop()
	}
	return "Stopping the Marshal operation. Its state is kept."
}

func (w *Workspace) marshalResume(ctx context.Context) (string, error) {
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	var revision int64
	if target, bound := ctx.Value(finalCheckContinueKey{}).(finalCheckTarget); bound {
		if target.runID != runID {
			return "", errors.New("the selected run changed before the final check could restart")
		}
		record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, runID)
		if err != nil {
			return "", err
		}
		run := record.Value
		if run.State != marshal.AwaitingUser || pauseCause(run.Pause) != pauseFinalCheck ||
			target.pauseBinding != finalCheckPauseBinding(runID, run.Pause) {
			return "", errors.New("the final-check pause changed before it could restart")
		}
		revision = record.Revision
		if ctx.Value(deliverAnywayKey{}) == true && !isAutomaticProposalContext(ctx) {
			owner, err := w.manualOwner(ctx)
			if err != nil {
				return "", err
			}
			if err = service.RequestDeliveryAnyway(owner, runID, revision); err != nil {
				return "", err
			}
			revision++
		}
	}
	var safety *marshal.Pause
	if marshal.ManualSafeguardsOptional {
		if run, readErr := service.Snapshot(ctx, runID); readErr == nil && run.Pause.SafetyDecision() {
			safety = run.Pause
			if isAutomaticProposalContext(ctx) {
				return "", errors.New("The run is waiting for the owner's safety decision.")
			}
			if w.runtime != nil {
				ctx, err = w.manualOwner(ctx)
				if err != nil {
					return "", err
				}
			}
		}
	}
	if id := service.ActiveExecution(runID); id != "" {
		if safety != nil && safety.Code == marshal.CodeWallTime {
			run, err := service.Resume(ctx, runID)
			if err != nil {
				return "", err
			}
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "continuing"))
			return "Continuing the goal.", nil
		}
		return "Run execution " + id + " is already active.", nil
	}
	m.mu.Lock()
	pending := m.pending != nil
	m.mu.Unlock()
	if pending {
		return "", errors.New("decide the proposed amendment before resuming")
	}
	if run, readErr := service.Snapshot(ctx, runID); readErr == nil {
		if err := service.OwnerConversationIn(runID, run); err != nil {
			return "", err
		}
	}
	if !isAutomaticProposalContext(ctx) {
		w.resetAutomaticRefusalSuppression(runID, "")
	}
	if w.executionClient != nil {
		if w.executionHost != nil {
			if err := w.executionHost.BindMarshal(runID, service); err != nil {
				return "", err
			}
		}
		// The owner's Continue goes on under the owner. A resume Marshal starts
		// by itself does not: the host gives it the run's own authority.
		byItself := isAutomaticProposalContext(ctx)
		runCtx := ctx
		if !byItself {
			if runCtx, err = w.hostRunContext(ctx); err != nil {
				return "", err
			}
		}
		id := uuid.NewString()
		_, err = w.executionClient.Submit(runCtx, control.Command{RequestID: id, IdempotencyKey: id, TargetID: runID, ExpectedRevision: revision, Operation: control.MarshalResume{ByItself: byItself}})
		if err != nil {
			return "", err
		}
		return "Checking recovery for Marshal run " + runID + "; the panel will show whether it can resume.", nil
	}
	holder := marshal.OperationHolder{RunID: runID, Kind: "resume", Title: "Resuming Marshal run"}
	var runCtx context.Context
	var holderID string
	var cancel context.CancelFunc
	if isAutomaticProposalContext(ctx) {
		if runCtx, err = service.ContinueByItself(ctx, runID); err != nil {
			return "", err
		}
		runCtx, holderID, cancel, err = m.reserveWithHolder(runCtx, holder)
	} else {
		runCtx, holderID, cancel, err = w.reserveMarshalOperationAs(ctx, holder)
	}
	if err != nil {
		return "", m.resumeRefusal(runID, err)
	}
	w.startMarshalBackground(runCtx, func(runCtx context.Context) {
		keepNativeTurn := false
		defer func() { m.finishHolder(holderID, cancel, keepNativeTurn) }()
		run, err := service.Resume(runCtx, runID)
		if err != nil {
			w.reportResumeFailure(ctx, m, runID, provider, run, err)
			return
		}
		if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && run.State != marshal.Closed && run.State != marshal.Drafting && run.State != marshal.AwaitingUser {
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, manualWaitsNote))
			return
		}
		if run.State == marshal.Closed || run.State == marshal.Drafting || run.State == marshal.AwaitingUser {
			note := "run already closed"
			if run.State == marshal.Drafting {
				note = "awaiting plan approval; /marshal approve"
			}
			if run.State == marshal.AwaitingUser {
				note = "run remains paused"
				if run.Pause != nil {
					note = run.Pause.DisplayReason() + "; " + strings.Join(run.Pause.DisplayResolutions(), "; ")
				}
			}
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, note))
			w.queuePrivateProcess05Continuation(run)
			w.deliverApprovalNotices(context.WithoutCancel(ctx), runID)
			return
		}
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "resuming"))
		keepNativeTurn = w.marshalExecute(runCtx, m, holderID, service, runID, provider)
	})
	return "Checking recovery for Marshal run " + runID + "; the panel will show whether it can resume.", nil
}

func (w *Workspace) marshalAmend(ctx context.Context, reason string) (string, error) {
	if strings.EqualFold(strings.TrimSpace(reason), marshal.FinalFixOrder) {
		apply, err := w.prepareFinalFix(ctx)
		if err != nil {
			return "", err
		}
		return apply()
	}
	if strings.TrimSpace(reason) == "" {
		return "", errors.New("usage: /goal <sentence>")
	}
	if w.executionClient != nil {
		m := w.marshalSession()
		m.mu.Lock()
		runID, service := m.runID, m.service
		m.mu.Unlock()
		if w.runtime == nil || runID == "" {
			return "", errors.New("No Marshal run yet; start one with /marshal chat")
		}
		if w.executionHost != nil && service != nil {
			if err := w.executionHost.BindMarshal(runID, service); err != nil {
				return "", err
			}
		}
		saved, err := w.runtime.Store().GetMarshalRun(ctx, w.runtime.ProjectID(), runID)
		if err != nil {
			return "", err
		}
		if !isAutomaticProposalContext(ctx) { // the owner's change of the goal goes on under the owner
			if ctx, err = w.hostRunContext(ctx); err != nil {
				return "", err
			}
		}
		id := uuid.NewString()
		_, err = w.executionClient.Submit(ctx, control.Command{RequestID: id, IdempotencyKey: id, ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: runID, ExpectedRevision: saved.Revision, Operation: control.MarshalAmend{Reason: reason}})
		if err != nil {
			return "", err
		}
		return "Amendment admitted by the host; the panel will show the result.", nil
	}
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	if !isAutomaticProposalContext(ctx) {
		w.resetAutomaticRefusalSuppression(runID, "")
	}
	runCtx, holderID, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{
		RunID: runID,
		Kind:  "amend",
		Title: "Amending Marshal plan",
	})
	if err != nil {
		return "", err
	}
	w.startMarshalBackground(runCtx, func(runCtx context.Context) {
		defer m.finishHolder(holderID, cancel, false)
		_, _ = w.runAmend(runCtx, m, service, runID, provider, reason)
		// The owner's "apply this change" may reach this ordinary path when
		// the run was no longer busy; the amendment is done either way, so
		// release the hold and close the card (board_change.go).
		w.finishAppliedChange()
	})
	return "Amendment started; the panel will show the result.", nil
}

// runAmend is the body of an amendment once the Marshal operation is reserved:
// it proposes the amendment, then either applies a minor (scoped) change or
// records a major one as pending for approval. It reports whether the
// amendment was major, so the busy-apply change path (board_change.go) knows
// not to resume the run until a major amendment is approved. The caller owns
// the reservation.
func (w *Workspace) runAmend(runCtx context.Context, m *marshalSession, service *app.MarshalService, runID, provider, reason string) (bool, error) {
	if w.executionClient != nil {
		return false, errors.New("host plan amendment is unavailable; nothing changed")
	}
	draft, major, err := service.ProposeAmend(runCtx, runID, reason)
	if err != nil {
		w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, "amendment failed: "+err.Error()))
		return false, err
	}
	note := "amended in scope"
	if major {
		run, err := service.Snapshot(runCtx, runID)
		if err != nil {
			w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, "amendment failed: "+err.Error()))
			return true, err
		}
		m.mu.Lock()
		m.amended = true
		m.pending = &marshalAmendment{draft: draft, reason: reason, planVersion: run.PlanVersion}
		m.mu.Unlock()
		note = "major amendment proposed · /marshal amend approve or deny"
		preview := run
		preview.Tasks = draft.Tasks
		preview.State = marshal.Drafting
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, preview, note))
		return true, nil
	}
	run, err := service.ApplyAmendDraft(runCtx, runID, reason, draft)
	if err != nil {
		w.marshalPublish(m, runID, w.marshalFailurePanel(runID, provider, run, "amendment failed: "+err.Error()))
		return false, err
	}
	if !app.OwnerDeliveryRequired(run) && run.CloseAuthorization != nil && run.CloseAuthorization.Voided {
		note += " · standing delivery cancelled because approval changed; confirm delivery again"
		_ = w.queueMarshalRunProposal(marshalProposal{action: "deliver"})
	}
	w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, note))
	return false, nil
}

func (w *Workspace) marshalAmendApprove(ctx context.Context) (string, error) {
	if w.executionClient != nil {
		return w.marshalHostAmendDecision(ctx, true)
	}
	m := w.marshalSession()
	m.mu.Lock()
	amended := m.amended
	m.mu.Unlock()
	if !amended {
		return "", errors.New("no major amendment awaits approval")
	}
	return w.marshalApprove(ctx)
}

func (w *Workspace) marshalAmendDeny() (string, error) {
	if w.executionClient != nil {
		return w.marshalHostAmendDecision(context.Background(), false)
	}
	m := w.marshalSession()
	m.mu.Lock()
	if !m.amended {
		m.mu.Unlock()
		return "", errors.New("no major amendment awaits a decision")
	}
	if m.busy || m.hostRunning.Load() {
		err := m.busyErrorLocked("amend-deny")
		m.mu.Unlock()
		return "", err
	}
	m.amended = false
	m.pending = nil
	runID := m.runID
	service, provider := m.service, m.provider
	m.mu.Unlock()
	if service != nil {
		if run, err := service.Snapshot(context.Background(), runID); err == nil {
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "amendment denied · original plan remains active"))
			return "Amendment denied. The original plan remains active.", nil
		}
	}
	p := w.marshalPanel()
	if p != nil && p.RunID == runID {
		copy := *p
		copy.Note, copy.Stopped = "amendment denied", false
		w.marshalPublish(m, runID, &copy)
	}
	return "Amendment denied.", nil
}

func (w *Workspace) marshalAccept(ctx context.Context, args []string) (string, error) {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return "", errors.New("usage: /marshal accept <task>")
	}
	m := w.marshalSession()
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	p := w.marshalPanel()
	if runID == "" || p == nil || p.RunID != runID {
		return "", errors.New("No Marshal run yet; start one with /marshal chat")
	}
	m.mu.Lock()
	service := m.service
	var busyErr error
	if m.busy || m.hostRunning.Load() {
		busyErr = m.busyErrorLocked("accept")
	}
	m.mu.Unlock()
	if busyErr != nil && (service == nil || service.ActiveExecution(runID) == "") {
		return "", busyErr
	}
	// With a Marshal model the acceptance review gate must run, so the
	// decision goes through the run writer like every other owner command.
	// Without one nothing can review the result; the approval is then
	// granted once, under the run writer, for the next resume.
	if w.runtime != nil && service != nil && (service.Model != nil || service.ActiveExecution(runID) != "") {
		return w.marshalRunCommand(ctx, service, runID, app.RunCommandInput{Operation: "accept", TaskID: args[0]})
	}
	if busyErr != nil {
		return "", busyErr
	}
	if service == nil {
		return "", errors.New("stop the current operation before accepting a result")
	}
	digest := ""
	if request, ok := ctx.Value(marshalRunRequestKey{}).(marshalRunRequest); ok {
		digest = request.TaskDigest
	}
	purpose, err := service.GrantIdleTaskAcceptance(context.Background(), runID, args[0], digest, func(purpose string) { m.grant(runID, purpose) })
	if err != nil {
		return "", err
	}
	return "Approved result " + purpose + " once. Open the run’s recovery card, press y, then Enter after a moment.", nil
}

// taskFilesOf is the file list of a task as stored, nil when unreadable.
func taskFilesOf(ctx context.Context, service *app.MarshalService, runID, task string) []string {
	run, err := service.Snapshot(ctx, runID)
	if err != nil {
		return nil
	}
	for _, t := range run.Tasks {
		if t.PlanTaskID == task {
			return t.Files
		}
	}
	return nil
}

// marshalReturn is the person's decision to send a handed-in task back with
// a reason. During execution the run writer applies it at a safe point.
func (w *Workspace) marshalReturn(ctx context.Context, args []string) (string, error) {
	if len(args) < 2 || strings.TrimSpace(strings.Join(args[1:], " ")) == "" {
		return "", errors.New("usage: /marshal return <task> <reason>")
	}
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	task := args[0]
	if w.runtime != nil && !isAutomaticProposalContext(ctx) {
		if manual, err := w.manualMode(ctx); err == nil && manual {
			if selectedRun, selectedTask, qualified := strings.Cut(task, "/"); qualified {
				run, err := service.Snapshot(ctx, selectedRun)
				if err != nil {
					return "", fmt.Errorf("cannot read run %s: %w", selectedRun, err)
				}
				if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
					return "", fmt.Errorf("run %s is not a Manual run", selectedRun)
				}
				runID, task = selectedRun, selectedTask
			} else if id, found := w.manualTaskRun(ctx, runID, task); found {
				runID = id
			}
		}
	}
	if !isAutomaticProposalContext(ctx) {
		w.resetAutomaticRefusalSuppression(runID, task)
	}
	// Manual chat send-backs are serialized by the target run's writer.
	// A session-wide busy refusal would bypass the saved-order path.
	manualChatReturn := false
	if marshal.ManualSafeguardsOptional && app.IsMarshalChatOrder(ctx) {
		if run, err := service.Snapshot(ctx, runID); err == nil {
			manualChatReturn = run.StandaloneManual()
		}
	}
	if !manualChatReturn && service.ActiveExecution(runID) == "" {
		if err := m.busyErrorIfBusy("return"); err != nil {
			return "", err
		}
	}
	if w.runtime != nil {
		before := taskFilesOf(ctx, service, runID, task)
		reply, err := w.marshalRunCommand(ctx, service, runID, app.RunCommandInput{Operation: "return", TaskID: task, Reason: strings.Join(args[1:], " ")})
		if err == nil {
			// A reason naming project files widened the task: say so.
			var added []string
			for _, f := range taskFilesOf(ctx, service, runID, task) {
				if !slices.Contains(before, f) {
					added = append(added, f)
				}
			}
			if len(added) > 0 {
				reply = strings.TrimSpace(reply + " Your reason named files, so " + task + " may now also change exactly: " + strings.Join(added, ", ") + ". To take one back: /marshal files " + task + " -" + added[0] + ".")
			}
		}
		return reply, err
	}
	if err := m.busyErrorIfBusy("return"); err != nil {
		return "", err
	}
	m.grant(runID, "return:"+task)
	verdict, err := service.ReturnByUser(ctx, runID, task, strings.Join(args[1:], " "))
	if err != nil {
		return "", err
	}
	if run, loadErr := service.Snapshot(ctx, runID); loadErr == nil {
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "task "+task+" returned by you"))
	}
	return fmt.Sprintf("Task %s returned (%s). Open the run’s recovery card, press y, then Enter after a moment.", task, verdict), nil
}

func marshalRetryArguments(args []string) (string, bool, error) {
	if len(args) < 1 || len(args) > 2 {
		return "", false, errors.New("usage: /marshal retry <task> [fresh-session]")
	}
	task := args[0]
	freshSession := false
	if len(args) == 2 {
		if strings.EqualFold(args[1], "fresh-session") || strings.EqualFold(args[1], "fresh") || strings.EqualFold(args[1], "true") {
			freshSession = true
		} else {
			return "", false, errors.New("usage: /marshal retry <task> [fresh-session]")
		}
	}
	return task, freshSession, nil
}

func (w *Workspace) marshalRetry(ctx context.Context, args []string) (string, error) {
	task, freshSession, err := marshalRetryArguments(args)
	if err != nil {
		return "", err
	}
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	manualBoard := false
	if w.runtime != nil && !isAutomaticProposalContext(ctx) && !app.IsMarshalChatOrder(ctx) {
		if manual, modeErr := w.manualMode(ctx); modeErr == nil && manual {
			manualBoard = true
			if ctx.Value(pausedRunKey{}) == nil {
				runID, task = w.manualTaskTarget(ctx, runID, task)
			}
			if w.executionClient != nil && w.executionHost == nil {
				stage := "retry"
				if freshSession {
					stage = "retry.fresh-session"
				}
				result, err := w.submitManualPlanning(ctx, app.CommandEnvelope{
					ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: runID,
					IdempotencyKey: uuid.NewString(),
				}, stage, task)
				return result.Text, err
			}
			if saved, err := w.saveBoardCommand(ctx, runID, task, "retry", freshSession, nil); saved != "" || err != nil {
				return saved, err
			}
		}
	}
	if !isAutomaticProposalContext(ctx) {
		w.resetAutomaticRefusalSuppression(runID, task)
	}
	if service.ActiveExecution(runID) == "" {
		if err := m.busyErrorIfBusy("retry"); err != nil {
			return "", err
		}
	}
	if w.runtime != nil {
		reply, err := w.marshalRunCommand(ctx, service, runID, app.RunCommandInput{Operation: "retry", TaskID: task, FreshSession: freshSession})
		var review *app.ManualReviewWait
		if manualBoard && errors.As(err, &review) {
			return w.saveBoardCommand(ctx, runID, task, "retry", freshSession, err)
		}
		return reply, err
	}
	if err := m.busyErrorIfBusy("retry"); err != nil {
		return "", err
	}
	if err := service.RetryTask(ctx, runID, task, freshSession); err != nil {
		return "", err
	}
	if run, loadErr := service.Snapshot(ctx, runID); loadErr == nil {
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "task "+task+" retried"))
	}
	return fmt.Sprintf("Task %s starts again; choose Ctrl+K Continue or use the Web Continue button.", task), nil
}

func (w *Workspace) marshalReassign(ctx context.Context, args []string) (string, error) {
	if len(args) < 2 || len(args) > 4 || strings.TrimSpace(args[0]) == "" || strings.TrimSpace(args[1]) == "" {
		return "", errors.New("usage: /marshal reassign <task> <provider> [model] [effort]")
	}
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	// worker is "provider [model] [effort]", the one string a reassignment
	// carries; the service checks the model and effort against the provider.
	task, worker := args[0], strings.Join(strings.Fields(strings.Join(args[1:], " ")), " ")
	if w.runtime != nil && !isAutomaticProposalContext(ctx) && ctx.Value(pausedRunKey{}) == nil {
		// A Manual task may sit in another run of the goal than the open one.
		if manual, err := w.manualMode(ctx); err == nil && manual {
			if id, found := w.manualTaskRun(ctx, runID, task); found {
				runID = id
			}
		}
	}
	if !isAutomaticProposalContext(ctx) {
		w.resetAutomaticRefusalSuppression(runID, task)
	}
	if service.ActiveExecution(runID) == "" {
		if err := m.busyErrorIfBusy("reassign"); err != nil {
			return "", err
		}
	}
	if w.runtime != nil {
		return w.marshalRunCommand(ctx, service, runID, taskModelCommand(task, worker, "operator reassignment", ""))
	}
	if err := m.busyErrorIfBusy("reassign"); err != nil {
		return "", err
	}
	if err := service.ReassignByOperator(ctx, runID, task, worker, "operator /marshal reassign "+task+" "+worker); err != nil {
		return "", err
	}
	if run, loadErr := service.Snapshot(ctx, runID); loadErr == nil {
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "task "+task+" reassigned to "+worker))
	}
	return fmt.Sprintf("Task %s will run on %s; choose Ctrl+K Continue or use the Web Continue button.", task, worker), nil
}

func (w *Workspace) marshalCancel(ctx context.Context, args []string) (string, error) {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return "", errors.New("usage: /marshal cancel <task>")
	}
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	task := args[0]
	if !isAutomaticProposalContext(ctx) {
		w.resetAutomaticRefusalSuppression(runID, task)
	}
	if service.ActiveExecution(runID) == "" {
		if err := m.busyErrorIfBusy("cancel"); err != nil {
			return "", err
		}
	}
	if w.runtime != nil {
		return w.marshalRunCommand(ctx, service, runID, app.RunCommandInput{Operation: "cancel", TaskID: task})
	}
	if err := m.busyErrorIfBusy("cancel"); err != nil {
		return "", err
	}
	if err := service.CancelTask(ctx, runID, task); err != nil {
		return "", err
	}
	if run, loadErr := service.Snapshot(ctx, runID); loadErr == nil {
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "task "+task+" cancelled"))
	}
	return fmt.Sprintf("Task %s cancelled. Open the run’s recovery card, press y, then Enter after a moment.", task), nil
}

// marshalSettings shows or changes the project's Marshal settings.
func (w *Workspace) marshalSettings(ctx context.Context, args []string) (string, error) {
	return w.applyMarshalSettings(ctx, args, false)
}

func (w *Workspace) applyMarshalSettings(ctx context.Context, args []string, firstChoice bool) (string, error) {
	// A failover order is a list and may be written as several words
	// ("claude -> codex" or "claude codex").
	args = joinFailoverArgs(args)
	if len(args) > 2 {
		return "", errors.New("usage: /marshal settings <key> <value>")
	}
	actor, proposed := settingsActor(ctx)
	if !proposed && isAutomaticProposalContext(ctx) {
		actor = "Marshal"
		ctx = context.WithValue(ctx, settingsActorKey{}, actor)
	}
	if keys := pinCommandKeys(args); keys != nil {
		return w.pinSettingCommand(ctx, keys, actor)
	}
	if len(args) > 0 && marshalOwnKey(args[0]) {
		// The Marshal's own model and effort are checked against what its
		// provider offers (marshal_own_model.go).
		return w.marshalOwnSetting(ctx, args)
	}
	if len(args) == 1 {
		if _, ok := projectFileSetting("", args[0]); ok {
			return "", fmt.Errorf("usage: /marshal settings %s <value> · project file", args[0])
		}
		if usage, ok := userSettingUsage(args[0]); ok {
			return "", errors.New(usage)
		}
		d, err := settingscatalog.Find(args[0])
		if err != nil {
			return "", err
		}
		if d.LockReason != "" {
			// A locked row is shown with its value, never as editable.
			value := d.Default
			if w.runtime != nil && w.runtime.Marshal() != nil {
				m := w.runtime.Marshal()
				if rec, rerr := m.Store.GetMarshalSettings(ctx, m.ProjectID); rerr == nil {
					value = settingscatalog.Effective(rec.Value, d.Key)
				}
			}
			if value == "" {
				value = "none"
			}
			return "", fmt.Errorf("%s %s · locked: %s · it cannot be changed here", d.Key, value, d.LockReason)
		}
		values := strings.Join(d.Values, "|")
		if values == "" {
			values = d.Kind + " " + d.Units
		}
		tags := ""
		if d.OwnerOnly {
			tags += " · owner only"
		}
		if d.Advanced {
			tags += " · advanced"
		}
		return "", fmt.Errorf("usage: /marshal settings %s <%s> · %s%s · %s", d.Key, values, d.Applies, tags, d.Help)
	}
	if len(args) == 2 {
		// The store holds the rule and applies it again when it commits.
		if err := store.CheckSettingAuthority(actor, args[0]); err != nil {
			return "", err
		}
		if _, ok := projectFileSetting("", args[0]); ok {
			return w.applyFileSetting(args[0], args[1], actor)
		}
		if _, ok := userSettingUsage(args[0]); ok {
			return w.applyUserSettingContext(ctx, args[0], args[1], actor)
		}
	}
	if w.runtime == nil || w.runtime.Marshal() == nil {
		return "", errors.New("no project is open; reopen MARSHAL in an initialized project")
	}
	service := w.runtime.Marshal()
	record, err := service.Store.GetMarshalSettings(ctx, service.ProjectID)
	if err != nil {
		return "", err
	}
	if len(args) == 0 {
		view, err := readSettingsView(ctx, service.Store, service.ProjectID, w.providerRoot())
		if err != nil {
			return "", err
		}
		w.addSessionSettings(&view)
		w.describeMarshalOwnRows(ctx, &view, false)
		if w.drawsLists(ctx) {
			return w.offerList(ctx, settingsList, settingRows(view.Rows, view.Changes))
		}
		return formatSettingsView(view.Rows, view.Changes), nil
	}
	key := settingscatalog.Canonical(args[0])
	if firstChoice && record.Revision != 0 {
		return "", errors.New("work mode is already set")
	}
	next, err := settingscatalog.Apply(record.Value, key, args[1])
	if errors.Is(err, marshal.ErrAutoLocked) {
		return marshal.AutoLockedText, nil // an answer, not a failure
	}
	if err != nil {
		return "", err
	}
	if key == "work-mode" && record.Value.WorkMode == next.WorkMode && !(record.Revision == 0 && marshal.AutoLocked()) {
		active, err := service.Store.HasActiveGoalOrRun(ctx, service.ProjectID)
		if err != nil {
			return "", err
		}
		if active {
			return "", marshal.ErrWorkModeLocked
		}
		w.releaseWorkModeHold()
		return fmt.Sprintf("Work mode is set to %s.", next.EffectiveWorkMode()), nil
	}
	revision, changes, err := service.Store.CommitMarshalSettings(ctx, service.ProjectID, next, record.Revision, actor)
	if err != nil {
		return "", err
	}
	if len(changes) == 0 {
		// The value is saved already; only the note that it was chosen can fail.
		if err := service.Store.KeepSameValue(ctx, service.ProjectID, actor, key); err != nil {
			w.logTUIError("note a setting saved again", err)
		}
	}
	for _, change := range changes {
		if change.Revision == revision {
			w.publishSettingChange(change)
		}
	}
	if key == "work-mode" {
		// publishSettingChange started the held chat or restarted a live one
		// (workModeChanged).
		w.requestRepaint()
		return fmt.Sprintf("Work mode set to %s.", next.EffectiveWorkMode()), nil
	}
	if settingscatalog.WorkerGrantKey(key) {
		return settingscatalog.WorkerGrantReply(next, key), nil
	}
	if key == settingscatalog.WorkerTestCommandKey {
		return fmt.Sprintf("%s set to %s. It applies to the next Manual build.", key, marshal.DisplayWorkerTestCommand(next.WorkerTestCommand)), nil
	}
	switch key {
	case "final-provider":
		return fmt.Sprintf("Final verifier set to %s. It applies to the next final check, including a retry in this run.", settingscatalog.Effective(next, key)), nil
	case "review-provider":
		return fmt.Sprintf("review-provider set to %s. It applies to the next hand-in review.", next.EffectiveReviewProvider()), nil
	case "fresh-session-retry-limit", "verification-timeout-seconds":
		return fmt.Sprintf("%s set to %s. It applies at the next safety check.", key, settingscatalog.Effective(next, key)), nil
	}
	if actor == "owner" && w.settingAppliesToCurrentManualBuild(ctx, key) {
		return fmt.Sprintf("%s set to %s. It applies to the next build of the current Manual run.", key, settingscatalog.Effective(next, key)), nil
	}
	note := ""
	if checkerSettingKey(key) {
		if _, latest, lerr := service.Store.LatestMarshalRun(ctx, service.ProjectID); lerr == nil && latest.Value.State == marshal.AwaitingUser && latest.Value.Pause != nil && latest.Value.Pause.Code == marshal.CodeVerificationStopped {
			note = " It also applies to the final check of the paused run: it changes only who checks, not what was built. Press y to try again with it."
		}
	}
	return fmt.Sprintf("%s set to %s. It applies to the next Marshal run.%s", key, settingscatalog.Effective(next, key), note), nil
}

func (w *Workspace) settingAppliesToCurrentManualBuild(ctx context.Context, key string) bool {
	switch settingscatalog.Canonical(key) {
	case "claude-limit", "codex-limit", "agy-limit", "global-cap", "manual-build-minutes":
		run := w.currentRunForManualBuild(ctx)
		return run.StandaloneManual() && run.State != marshal.Closed
	}
	return false
}

func (w *Workspace) currentRunForManualBuild(ctx context.Context) marshal.Run {
	if !marshal.ManualSafeguardsOptional || w.runtime == nil || w.store == nil {
		return marshal.Run{}
	}
	m := w.marshalSession()
	m.mu.Lock()
	id := m.runID
	m.mu.Unlock()
	if id != "" {
		row, _ := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), id)
		return row.Value
	}
	_, run, _ := w.latestAdmittedMarshalRun(ctx)
	return run
}

// checkerSettingKey names the settings that only decide who checks the work.
func checkerSettingKey(key string) bool {
	return key == "final-provider" || strings.HasSuffix(key, "-enabled")
}

// marshalImportArgs consumes only the command, subcommand and task ID;
// the check remains shell source, not reconstructed argv. A matching outer
// quote pair around the entire remainder is an operator input wrapper.
func marshalImportArgs(line string) []string {
	var taskID string
	for i := 0; i < 3; i++ {
		line = strings.TrimLeftFunc(line, unicode.IsSpace)
		end := strings.IndexFunc(line, unicode.IsSpace)
		if end < 0 {
			if i == 2 {
				return []string{line}
			}
			return nil
		}
		if i == 2 {
			taskID = line[:end]
		}
		line = line[end:]
	}
	check := strings.TrimLeftFunc(line, unicode.IsSpace)
	if check == "" {
		return []string{taskID}
	}
	trimmed := strings.TrimSpace(check)
	if len(trimmed) >= 2 && (trimmed[0] == '\'' || trimmed[0] == '"') && trimmed[len(trimmed)-1] == trimmed[0] {
		// The first closing quote must also be the end of the remainder;
		// separate shell words such as 'printf' 'hi' remain raw source.
		end := 1
		for end < len(trimmed) {
			if trimmed[0] == '"' && trimmed[end] == '\\' && end+1 < len(trimmed) {
				end += 2
				continue
			}
			if trimmed[end] == trimmed[0] {
				break
			}
			end++
		}
		if end == len(trimmed)-1 {
			check = trimmed[1:end]
		}
	}
	return []string{taskID, check}
}

func (w *Workspace) marshalImport(ctx context.Context, args []string) (string, error) {
	if len(args) < 2 {
		return "", errors.New("usage: /marshal import <TASK-id> <check>")
	}
	if w.runtime == nil {
		return "", errors.New("import requires an attached project runtime")
	}
	m := w.marshalSession()
	runCtx, holderID, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{
		TaskID: args[0],
		Kind:   "import",
		Title:  "Importing task " + args[0],
	})
	if err != nil {
		return "", err
	}
	defer m.finishHolder(holderID, cancel, false)
	runID := fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	m.updateHolder(holderID, runID, args[0], "", "")
	service, provider, _, err := w.marshalService(runCtx, runID)
	if err != nil {
		return "", err
	}
	run, err := w.runtime.ImportMarshalTask(runCtx, service, runID, args[0], args[1])
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.runID, m.service, m.provider, m.pending, m.amended = runID, service, provider, nil, false
	m.approvals = nil
	m.mu.Unlock()
	w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "imported result drafted · /marshal approve to check and review"))
	return "Imported " + args[0] + " for review. Inspect /status; /marshal approve runs its check and review. Follow /status for the next approval; /marshal close delivers the verified result.", nil
}

// joinFailoverArgs folds a multi-word failover order into one value.
func joinFailoverArgs(args []string) []string {
	if len(args) > 2 && settingscatalog.Canonical(args[0]) == "failover-order" {
		return []string{args[0], strings.Join(args[1:], " ")}
	}
	return args
}

func (w *Workspace) marshalRunCommand(ctx context.Context, service *app.MarshalService, runID string, input app.RunCommandInput) (string, error) {
	if input.Operation == "retry" || input.Operation == "reassign" {
		input.SelfApproved = isAutomaticProposalContext(ctx)
	}
	a, ok := w.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.localControl == nil {
		return "", errors.New("local operator authority is unavailable")
	}
	record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, runID)
	if err != nil {
		return "", err
	}
	if input.Source == "rework-card" && record.Value.ReworkDropTask() != input.TaskID {
		return "", errors.New("the rework pause changed")
	}
	request, bound := ctx.Value(marshalRunRequestKey{}).(marshalRunRequest)
	id := request.ID
	if !bound {
		for _, task := range record.Value.Tasks {
			if task.PlanTaskID == input.TaskID {
				input.TaskDigest = app.TaskCommandDigest(task)
			}
		}
		id, err = model.NewID("command-")
		if err != nil {
			return "", err
		}
	} else {
		record.Revision = request.Revision
		input.TaskDigest = request.TaskDigest
	}
	receipt, err := w.submitMarshalRunAction(service, a.localControl.Context(ctx), app.CommandEnvelope{ProjectID: a.runtime.ProjectIdentity(), SessionID: runID, TargetID: input.TaskID, ExpectedVersion: record.Revision, IdempotencyKey: id}, input)
	if err != nil {
		return "", err
	}
	if receipt.State == "refused" || receipt.State == "held" {
		err := fmt.Errorf("command %s %s: %s", receipt.ID, receipt.State, receipt.Detail)
		if receipt.Operation == "retry" && receipt.State == "refused" && isPlainSentence(receipt.Detail) {
			return "", plainSentence(receipt.Detail, err)
		}
		return "", err
	}
	if receipt.State == "applied" {
		m := w.marshalSession()
		m.mu.Lock()
		provider := m.provider
		m.mu.Unlock()
		if run, loadErr := service.Snapshot(ctx, runID); loadErr == nil {
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, runActionDoneWords(receipt.Operation)))
		}
	}
	if receipt.State == "queued" {
		message := fmt.Sprintf("Your command is queued (%s) and waits for the run's current work (%s).", receipt.ID, service.ActiveExecution(runID))
		if receipt.Operation == "return" && record.Value.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
			message += " " + queuedManualReturnHint(sourceOfContext(ctx), runID, input.TaskID)
		}
		return message, nil
	}
	if receipt.State == "applied" {
		switch receipt.Operation {
		case "return":
			if record.Value.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
				message := fmt.Sprintf("Task %s was returned in run %s.", input.TaskID, runID)
				if run, err := service.Snapshot(ctx, runID); err == nil && run.Pause != nil {
					message += " " + strings.Join(run.Pause.DisplayResolutions(), " ")
				} else {
					message += " Use /marshal build " + runID + "/" + input.TaskID + " when ready."
				}
				return w.rebuildAfterChatReturn(ctx, service, runID, input.TaskID, message), nil
			}
		case "retry":
			if p := record.Value.Pause; p != nil && p.Code == marshal.CodeHandInNotRecorded && p.TaskID == input.TaskID {
				if after, err := service.Snapshot(ctx, runID); err == nil {
					for _, task := range after.Tasks {
						if task.PlanTaskID == input.TaskID && task.State == marshal.HandedIn {
							return fmt.Sprintf("Marshal recorded the kept work for %s. It is ready for review.", input.TaskID), nil
						}
					}
				}
			}
			return fmt.Sprintf("Task %s starts again; choose Ctrl+K Continue or use the Web Continue button.", input.TaskID), nil
		case "reassign":
			return fmt.Sprintf("Task %s will run on %s; choose Ctrl+K Continue or use the Web Continue button.", input.TaskID, input.Worker), nil
		case "cancel":
			return fmt.Sprintf("Task %s dropped. Review and approve a plan that removes or replaces it before continuing.", input.TaskID), nil
		}
	}
	return fmt.Sprintf("Your command was %s (%s).", receipt.State, receipt.ID), nil
}

// A validated proposal carries one immutable request identity to the writer.
type marshalRunRequestKey struct{}
type marshalRunRequest struct {
	ID, TaskDigest string
	Revision       int64
}

// marshalCloseUndelivered closes a paused run without delivering it and says
// exactly what that means and what to do next.
func (w *Workspace) marshalCloseUndelivered(ctx context.Context, m *marshalSession, service *app.MarshalService, runID, provider string) (string, error) {
	closed, err := service.CloseUndeliveredDetail(ctx, runID)
	if err != nil {
		return "", err
	}
	work, target := closed.Work, strings.TrimPrefix(closed.Target, "refs/heads/")
	if target == "" {
		target = "your branch"
	}
	note := closedUndeliveredNote(work, target, closed.WithdrawnRevision)
	if run, rerr := service.Snapshot(ctx, runID); rerr == nil {
		// The Board's footer gets the short form, which always shows the
		// whole branch name; the reply has the full text.
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, closedUndeliveredFooter(work)))
	}
	// Every in-memory holder of the closed run's Accept goes now: the held
	// "open the architecture" request (its gate, Inbox line and card) is
	// moot with the run, as the store's withdrawn revision is.
	w.retireArchitectureAsks()
	// The withdrawn revision's Accept leaves the Board and the Web now,
	// not on the next poll.
	w.refreshGatesSoon()
	w.startBackground(w.workers.context(), func(ctx context.Context) { w.refreshArch(ctx) })
	return note, nil
}

// closedUndeliveredNote is the answer's text for a run closed without
// delivering: where the work is, that the target is unchanged, what became
// of the architecture revision it waited for, and how to deliver later.
func closedUndeliveredNote(work marshal.UndeliveredWork, target string, withdrawn int64) string {
	s := "Run closed without delivering. " + work.Sentences() + " " + target + " was not changed."
	if withdrawn > 0 {
		s += fmt.Sprintf(" Architecture revision %d, which waited for your Accept, is withdrawn; the next goal drafts its own revision.", withdrawn)
	}
	switch {
	case work.Integration != "":
		return s + " To deliver it later, merge that branch yourself (git merge " + work.Integration + "), or start a new goal and ask the Marshal to build on it."
	case len(work.Branches) != 0 || len(work.Folders) != 0:
		return s + " To use it, start a new goal and ask the Marshal to build on it."
	}
	return s
}

// closedUndeliveredFooter is the Board's one-line note for that close: short
// enough that the branch name is never cut.
func closedUndeliveredFooter(work marshal.UndeliveredWork) string {
	return "Not delivered; " + work.Short()
}

// recoveredRunContinues reports whether a run found at start was executing
// when the previous Marshal died: Auto mode, a carried-out state, no pause
// (an owner pause or a question to the owner is a pause) and nothing driving
// it in this process. Manual runs never start by themselves.
func recoveredRunContinues(run marshal.Run) bool {
	return run.Settings.EffectiveWorkMode() != marshal.WorkModeManual && run.AutoRunLocked() == nil && runCarriedOut(run.State) && run.Pause == nil
}

// continueRecoveredRun takes such a run on again by itself, exactly as the
// owner's continue would, and says so in Activity. A resume that
// cannot go through reports its reason on the Board through the usual
// resume-failure path, where y continues.
func (w *Workspace) continueRecoveredRun(ctx context.Context, runID string, run marshal.Run) bool {
	return w.continueRecovered(ctx, runID, run)
}

// marshalNothingToStop answers Stop when nothing runs. It says what
// the owner can do instead: a stop with nothing running used to answer only
// "No Marshal operation is running." to an owner trying to free a stuck
// task (dogfood D26).
var marshalNothingToStop = "Nothing is running, so nothing was stopped: no build, review, merge or check is in progress. To " + app.DropTaskHint + "; to end the run, /marshal close."
