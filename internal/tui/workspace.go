package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/collaboration"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/harness"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tui/board/anim"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

// Workspace encapsulates the live Terminal TUI Control Plane over canonical runtime state.
type Workspace struct {
	manualDisplay       manualDisplayCache
	boardRevision       atomic.Uint64
	workspaceNotice     string
	providerHomes       providerHomeControl
	remoteProviderHomes centreproc.HomeRestartState
	executionHost       *app.ExecutionHost
	checkCheckoutNotice sync.Once
	hostTaskObserver    sync.Once
	workerList          workerList
	live                liveWorkers
	// deferredResume runs the start-up drain of saved chat orders once;
	// deferredRecover settles what a stopped process left claimed, once,
	// before any order is claimed.
	deferredResume   sync.Once
	deferredRecover  sync.Once
	executionClient  control.Client
	hostCodexAccount codexAccountClient
	// A window attached to a host (client_state.go), and the host's side of it.
	hostClientOnce  sync.Once
	hostClient      control.Ref
	attached        attachedState
	hostCommands    hostCommands
	hostWriter      *hostViewWriter
	hostCodexMu     sync.Mutex
	hostCodexNotice string

	settingNotices map[string]bool
	// marshalLive is marshal once it exists, for lock-free readers.
	marshalLive        atomic.Pointer[marshalSession]
	taskDiff           taskDiffOverlay
	attn               attentionState
	usage              usageState
	quotaCard          quotaCard
	proposalMCP        proposalMCPState
	chat               nativeChatState
	hand               handState
	chatLine           composerState
	lineFiles          composerState // the files named after "@" in the Board's own line
	workers            workerLifecycle
	permissions        permissionState
	inboxView          inbox.View
	governedDispatches map[string]context.CancelFunc
	governedDispatchWG sync.WaitGroup
	// browserContract holds the owner instruction binding recorded inside the
	// browser Accept for the pending project contract; the acceptance inbox
	// message hands it to the Marshal.
	browserContractMu sync.Mutex
	browserContract   *app.OperatorInstructionBinding

	// architectureRequests are owner requests from the architecture page
	// waiting for the Marshal chat's answer.
	architectureRequests architectureRequestBox

	egressGate ioGate
	mu         sync.RWMutex
	store      *store.Store
	coord      *collaboration.Coordinator
	router     *harness.ULTRARouter
	// lastRoute records an advisory result for the goal revision it used.
	lastRoute  *routeRecord
	mode       string
	projectID  string
	sessionID  string
	workDir    string
	state      UIState
	cmd        *CommandHandler
	theme      *Theme
	composer   *Composer
	completer  *Completer
	palette    *CommandPalette
	diffViewer *DiffViewer

	webAuthority uint64 // Invalidates settings actions when the runtime target changes.

	// runtime is the canonical mutation authority Control submits through.
	// It is nil in a store-only workspace, in which case every Control action
	// refuses with that reason rather than writing anything locally.
	runtime *app.Runtime
	// polling is the app-owned observation source used in host-execution
	// compositions. Nil keeps the legacy workspace-owned pollers.
	polling *app.PollingService
	// projectIdentity is the canonical project id the plan and execution
	// services are keyed by.
	projectIdentity projectid.ID
	controlOverride *ControlSource
	terminal        *Terminal
	out             io.Writer

	// marshal holds the active Marshal run and the approvals the person gave
	// for it in this session. Guarded by mu for creation.
	marshal *marshalSession
	// welcomeShown guards the one "Welcome back" notice a resumed run shows, so
	// a chat pane the dock relaunches never prints a second opening cue.
	welcomeShown atomic.Bool
	// goalCancelAsked is the cancellation /goal cancel <reason> prepared and
	// /goal cancel confirm may submit once; nil when nothing is pending.
	goalCancelAsked *pendingGoalCancel
	// screen owns in-place frame painting. Without it every redraw appended to
	// scrollback, so each keystroke left another prompt banner behind.
	screen *Screen

	// Completion popup state. Tab is completion only: it opens or cycles this
	// list and never submits, so it can never execute a partially typed command.
	completionOpen     bool
	completionActions  []PaletteAction // the rows are these actions: only "/" is typed
	completionSelected bool
	completionText     string
	// mouseOn tracks whether mouse reporting is currently held, so the mode is
	// only written to the terminal when it actually changes.
	mouseOn         bool
	completions     []string
	completionIndex int
	completionFirst int
	// completionCycled records that Tab has already put a candidate on the
	// line, so the first press takes the highlighted one instead of the next.
	completionCycled bool
	completionStem   string

	// interruptArmed records that a Ctrl+C arrived with nothing left to
	// interrupt. A second consecutive press then exits; any other key disarms
	// it, so a stray interrupt never closes the workspace on its own.
	interruptArmed bool
	exitRequested  bool
	// typing is what the Board knows of recent keys, so typed text never
	// runs as Board keys (board_typing.go); the input loop alone uses it.
	typing boardTyping
	// paletteStop is a stop chosen in the palette that waits for its
	// confirming Enter (board_typing.go); the input loop alone uses it.
	paletteStop paletteStop
	// quitAsk is the open quit question (quit_ask.go) and quitAskHold what
	// it was opened for; guarded by mu.
	quitAsk     quitAskKind
	quitAskHold quitHold
	quitArm     keyArm
	// otherTerminals asks the host how many more are open (client_presence.go).
	otherTerminals        atomic.Pointer[func(context.Context) int]
	nativeOnStart         *[]string
	nativeStartupProvider string
	// nativeProvider records which agent a session last opened. It is an
	// observation of what happened, not a routing decision: nothing is dispatched
	// to "the last provider", because launching an agent is always something the
	// operator asked for by name.
	nativeProvider string

	// Scroll and activity unread tracking
	uiEvents    chan func()
	promptMu    sync.Mutex // composer and completer, which piped input reads without an input loop
	repaint     chan struct{}
	animator    atomic.Pointer[anim.Animator] // set while runRawTerminal owns the screen
	commandBusy atomic.Bool
	// webActing is true while the input loop runs a Web Board action, so a
	// command it starts is recorded as given on the Web Board.
	webActing             atomic.Bool
	commandWG             sync.WaitGroup
	commandCancelMu       sync.Mutex
	commandCancel         context.CancelCauseFunc
	commandQueueMu        sync.Mutex      // guards commandQueue and the hand-off of commandBusy
	commandQueue          []queuedCommand // owner commands waiting for the ordinary lane
	completionProbeBusy   atomic.Bool
	completionProbeTime   time.Time
	completionSkillsReady bool
	commandNames          []string

	scrollOffset int
	// lastCommandError is the output of the last command that failed. While
	// that error is still on screen, a later alert shows below it instead of
	// replacing it; any other output ends it.
	lastCommandError string
	unreadNew        int

	// boardUI is the Board's focus, selection and open inspector. Like
	// inboxView it belongs to the loop that reads keys and paints.
	boardUI      boardUI
	consoleMount *consoleStatus // last Console attachment painted on the terminal loop
	// boardFeed caches the run's decisions so the Board reads only new ones.
	boardFeed boardFeed
	// beatSource, when set, lists a run's governed workers in place of the
	// runtime's heartbeats (tests).
	beatSource func(runID string) []app.WorkerBeat
	// beatRuntime is runtime, kept for the Board's worker heartbeats, which
	// are read from paths that may already hold mu.
	beatRuntime atomic.Pointer[app.Runtime]
	// boardWake tells the Board follower that the panel or the view changed.
	boardWake chan struct{}
	// laneNudge tells the Board follower that a figure of a worker changed.
	laneNudge chan struct{}
	// boardHits is where the last Board paint put what a click can reach.
	boardHits boardHitMap
	// boardClassic is set by /view classic: a run is then shown on the
	// classic screen instead of the Board. Guarded by mu.
	boardClassic bool
	// homeBoard makes the Board the screen with no run open: the raw
	// terminal sets it, so a fresh project opens on the Board's first-use
	// card rather than the classic screen. Guarded by mu.
	homeBoard bool
	// firstUse is the empty Board's own state.
	firstUse firstUseState
	// commandRunning is the label of the owner command on the lane now.
	commandRunning atomic.Pointer[string]
	// manualBuild is the Manual build this process started last and that
	// still runs, nil for none; manualBuilds holds every running one (the
	// tasks of a default-edition Manual run build at the same time).
	manualBuild    atomic.Pointer[manualBuildMark]
	manualBuildsMu sync.Mutex
	manualBuilds   map[*manualBuildMark]struct{}
	// manualMerging counts the merges of each run this process runs now (under
	// manualBuildsMu): the owner's turn waits while one runs.
	manualMerging map[string]int
	// startingBuilds are background Manual builds from their start to their
	// end, so a stop reaches one whose attempt is not recorded yet.
	startingBuilds map[*startingBuild]struct{}
	// manualStage is the Manual planning stage this process runs now, nil
	// for none; a second press of the same command is refused meanwhile.
	manualStage atomic.Pointer[manualStageMark]
	// manualRefused is the last Manual build that did not start, nil for
	// none: the Board names its reason until the task builds.
	manualRefused atomic.Pointer[manualRefusal]
	// workModeHold keeps the chat's first start until a new project's work
	// mode is chosen (board_home.go).
	workModeHold workModeHold
	// Board settings are observed off the paint path.
	boardSettings  boardSettings
	manualModeSeen atomic.Bool
	// reviewRecoveryAt paces the interrupted architecture review recovery
	// (board_gates_extreme.go), in Unix nanoseconds.
	reviewRecoveryAt atomic.Int64
	// reviewRecoveryOwed is set when a look for an interrupted review came too
	// soon after the last one, so that it is made up for.
	reviewRecoveryOwed atomic.Bool
	// v2m is the Board v2 Marshal collector's cache of off-paint probes.
	v2m v2MarshalState
	// adapterStatus is the last reading of the installed ACP adapters.
	adapterStatus adapterStatusCache
	// crashAsk is the one-time automatic crash report question
	// (crash_reports.go).
	crashAsk crashAskState
	// say carries what the operator types to the Marshal from the Board's
	// composer into the chat.
	say sayState
	// stopAskShift records whether Shift+X or Ctrl+X asked to stop work.
	// stopAskArm is when the question was asked and stopAskSeq the footer
	// that showed it: the second press counts only a moment after the
	// first, while the question is still on screen (ctrlXConfirms). The
	// input loop alone reads and writes the two.
	stopAsk      atomic.Bool
	stopAskShift bool
	stopAskArm   keyArm
	stopAskSeq   uint64
	// notes is what happened in the background (re-deliveries, alerts,
	// verify results) as the Board's Activity shows it.
	notes              boardNotes
	chatFeed           chatFeedWriter
	credentialActivity atomic.Pointer[credentialActivitySnapshot]
	// gates is the owner gates the Board's inbox shows (board_gates.go);
	// gateContractSource replaces the store's pending contract in tests.
	gates              gateState
	gateContractSource gateSource
	// ask is the one open question the Marshal asked the owner, shown as a
	// card in the Board's inbox (board_ask.go).
	ask struct {
		mu   sync.Mutex
		card *askCard
	}
	// req is the open requirements card the Marshal filled from the code
	// and memory, shown after the ask card in the inbox (board_requirements.go).
	req struct {
		mu   sync.Mutex
		card *reqCard
		// confirmed is the text of each line the owner last confirmed,
		// nil before any confirmation: the same card sent again is
		// recorded, not shown, so it can never take a later Enter.
		confirmed *[8]string
		// restored is set once the card saved before a restart was read.
		restored atomic.Bool
	}
	// change is the owner's open mid-run change card: the Marshal held the
	// affected tasks and the owner chooses to apply the change or keep the
	// current goal (board_change.go). seams replace the stop/busy/amend/resume
	// steps of the busy-apply sequence in tests.
	change struct {
		mu       sync.Mutex
		card     *changeCard
		stopFn   func() string
		busyFn   func() bool
		amendFn  func(ctx context.Context, reason string) (bool, error)
		resumeFn func(ctx context.Context) (string, error)
		poll     time.Duration
		timeout  time.Duration
		// inFlight is set while the busy-apply sequence runs, so a second
		// amend proposal cannot start another one.
		inFlight bool
	}
	// next is the "what next?" card shown when a run closes (board_next.go);
	// shownFor is the run id it was shown for, so a later Closed publish does
	// not re-open it; toldFor is the run the Marshal chat was told closed.
	next struct {
		mu       sync.Mutex
		card     *nextCard
		shownFor string
		toldFor  string
	}
	// chatResults is which tasks the owner ordered in the chat and the result
	// lines waiting for a free chat input (chat_result_line.go).
	chatResults chatResultState
	heldOrders  heldOrders
	// runTold is what the Marshal chat was told about the run's progress
	// (marshal_run_notices.go): the run it was told started, and the pause
	// it was told of last, so a re-published panel says nothing twice; and
	// how many times in a row the run paused for the same cause.
	runTold struct {
		mu        sync.Mutex
		started   string
		pausedRun string
		paused    marshal.Pause
		ranSince  bool
		cause     string
		times     int
		// archWait is the run and Accept wait the chat was told of last.
		archWait string
		// moved holds the reviewer and final-check moves already told.
		moved map[string]bool
	}
	// recovered holds the runs this process already took on again after an
	// unexpected stop, so the continuation and its Activity line happen once
	// whichever startup path reaches the run first (marshal_recovered_run.go).
	recovered sync.Map
	// guard is the plan-only guard's baseline and alert (board_guard.go);
	// guardSource replaces git status and guardTell the delivery to the
	// Marshal chat in tests.
	guard       guardState
	guardSource guardSource
	guardTell   func(text string)
	// draftReject is the Marshal draft the runtime refused last and not yet
	// replaced by an imported one (marshal_draft_reject.go); draftTell
	// replaces its delivery to the Marshal chat in tests.
	draftReject draftRejectState
	draftTell   func(text string)
	drafts      draftCount // marshal_note_turns.go
	// stall times a run on the Board that does not move
	// (marshal_plan_stall.go).
	stall stallWatch
	// answer is the last answer to the operator's command, key or click.
	// Background messages leave it alone. Guarded by mu and numbered by
	// outputSeq.
	answer              string
	answerIsError       bool
	plannerToSay        string // sayPlanner's sentence, until the next paint
	plannerSaid         string // the same once shown, until the next command answer
	plannerSaidAt       time.Time
	lastRefusal         *marshal.RefusalReceipt
	commandFailure      commandFailure                       // guarded by mu
	commandFailureAck   uint64                               // output sequence dismissed with the failure, guarded by mu
	hostFailure         *hostBoardFailure                    // configured before startup, guarded by mu
	hostFailureReceipts map[string]app.CommandFailureReceipt // guarded by mu
	// unsent is the paste of ours the chat has not taken yet and the status
	// shown for it (chat_unsent.go).
	unsentMu sync.Mutex
	unsent   *unsentPaste
	// chatBinding is the Marshal chat's restarts, rebinds and the requests
	// the Board sent it (chat_binding.go).
	chatBinding chatBindingState
	// dock keeps the Marshal chat joined beside the Board.
	dock marshalDock
	// hostWatch samples the host for as long as the screen runs; nil
	// before then. Set once, before its goroutine starts.
	hostWatch   atomic.Pointer[hostWatcher]
	vitalsDirty atomic.Bool
	// mcpFault is why MCP last failed (mcp_fault.go); nil while it works.
	mcpFault atomic.Pointer[mcpFault]
	// signInExpired is the last alert about an expired sign-in (sign_in_expired.go).
	signInExpired atomic.Pointer[app.EgressAlert]
	// marshalStartWhy is the plain reason the Marshal chat last failed to
	// start (native_briefing.go); nil until it failed, cleared on a new start.
	marshalStartWhy atomic.Pointer[string]
	// marshalSaid is the bound Marshal chat's last turn to the owner, for
	// the Web Board (marshal_says.go); nil until it said something.
	marshalSaid atomic.Pointer[marshalSaid]
	// planning is set from the owner's architecture Accept until the run
	// it plans exists: the Board says the Marshal is planning instead of
	// NO RUN YET (board_planning.go).
	planning atomic.Bool
	// closedGoal is the goal (its original request) the latest stored run
	// delivered and closed; nil when none. A stored architecture Accept for
	// that goal is not planning.
	closedGoal atomic.Pointer[string]
	// lastRun is a finished result for display only, never a resumable session.
	lastRun atomic.Pointer[finishedRun]
	// nextGoal marks the owner's new goal given after a run closed: from
	// then on that run is history, not the Board's context (board_next_goal.go).
	nextGoal         atomic.Pointer[nextGoalMark]
	nextGoalRead     atomic.Bool // the saved mark was read from disk
	manualRunHistory atomic.Pointer[[]finishedRun]
	// sessionRunBase is each stored run's revision when this process first read
	// the history: a run absent from it started in this session; one in it
	// started before this process did.
	sessionRunBase atomic.Pointer[map[string]int64]
	// milestone is where the Marshal's planning stands before a run exists,
	// read on the architecture follower's beat (board_planning.go); nil when
	// no goal is being planned.
	milestone atomic.Pointer[planningMark]
	// marshalSteps are the Marshal's recent tool calls through the proposal
	// broker, for the Board v2 steps pane (boardv2_steps.go).
	marshalSteps marshalSteps
	// hostView is set while the Host view is painted in the Board's body.
	hostView atomic.Bool
	// memView is set while the Memory view is painted in the Board's body;
	// mem is its data and selection, memWake wakes its follower, and
	// memSource replaces the store as its source in tests.
	memView   atomic.Bool
	mem       memoryViewState
	memWake   chan struct{}
	memSource memorySource
	// provView is set while the Providers view is painted in the Board's
	// body; prov is its data and selection, provWake wakes its follower,
	// and provSource replaces the store as its source in tests.
	provView   atomic.Bool
	prov       providerViewState
	provWake   chan struct{}
	webTeam    webTeamState
	provSource providerViewSource
	// verView is set while the Verify view is painted in the Board's body;
	// ver is its data and selection, verWake wakes its follower, and
	// verSource replaces the store as its source in tests.
	verView   atomic.Bool
	ver       verifyViewState
	verWake   chan struct{}
	verSource verifyViewSource
	// secView is set while the Security view is painted in the Board's
	// body; sec is its data and selection, secWake wakes its follower, and
	// secSource replaces the store and the inbox as its source in tests.
	secView   atomic.Bool
	sec       securityViewState
	secWake   chan struct{}
	secSource securityViewSource
	// planView is set while the Plan view is painted in the Board's body;
	// plan is its data and selection, planWake wakes its follower, and
	// planSource replaces the store as its source in tests.
	planView   atomic.Bool
	plan       planViewState
	planWake   chan struct{}
	planSource planViewSource
	// archView is set while the Architecture view is painted in the
	// Board's body; arch is its data, archWake wakes its follower, and
	// archSource replaces the store and the browser in tests.
	archView   atomic.Bool
	arch       archViewState
	archWake   chan struct{}
	archSource archViewSource
	// deliveryStatus replaces the runtime's verified delivery in tests.
	deliveryStatus func(runID string) (permission.Request, bool)
	// archCardLink keeps the card's one-use link across paints.
	archCardLink architectureCardLinkState
	// boardHelp is set while the help overlay (?) is open over the Board.
	boardHelp atomic.Bool
	// runPausable and runResumable count this session's runs that /pause
	// and /resume can take now (runControllable), noted by noteRunControl
	// where the runs are read already, so the palette's rows read memory.
	runPausable, runResumable atomic.Int32
	// outputSeq counts command answers and status outputs, so the Board
	// can tell an answer that arrived with a run note from an older one.
	outputSeq atomic.Uint64
	// commandTurns counts the commands given; answeredTurn is the latest one
	// whose answer was shown, and belongs to the UI loop.
	commandTurns atomic.Uint64
	answeredTurn uint64
	// launch is the per-start project check: the doctor runs at every start,
	// safe fixes apply, and the Marshal chat waits until it is ready.
	launch launchState
	// opening is the first-paint wordmark animation (P2-03), shown on the
	// Board home with no active run while motion is allowed.
	opening openingState
	// picker is the Marshal-provider picker shown at launch when the saved
	// provider is missing or out of limit (board_picker.go).
	picker pickerState
	// marshalPicker is the mid-run Marshal picker opened with m
	// (board_marshal_picker.go): an overlay for changing the Marshal.
	marshalPicker marshalPickerState
}

func (w *Workspace) settingsProjectLocked() string {
	// Read the runtime once: a background refresh can run while the
	// workspace is closing, and the field may be cleared between two reads.
	if rt := w.runtime; rt != nil {
		if m := rt.Marshal(); m != nil {
			return m.ProjectID
		}
	}
	return w.projectID
}

type pendingGoalCancel struct {
	manualSession string
	target        Target
	reason        string
	key           string
}

func (w *Workspace) askGoalCancel(p *pendingGoalCancel) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.goalCancelAsked = p
}

// takeGoalCancel returns the pending cancellation and withdraws it, so one
// question allows one confirmation.
func (w *Workspace) takeGoalCancel() *pendingGoalCancel {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.goalCancelAsked
	w.goalCancelAsked = nil
	return p
}

// NewWorkspace instantiates a dynamic terminal workspace connected to the canonical store.
func NewWorkspace(st *store.Store, projectID, sessionID string) *Workspace {
	if sessionID == "" {
		sessionID = fmt.Sprintf("tui-session-%d", time.Now().UnixNano())
	}
	if projectID == "" {
		projectID = "marshal"
	}

	cwd, _ := os.Getwd()
	th := NewTheme(ThemeDefault, true, true)

	participants := DiscoverTeamParticipants(nil)
	agentIDs := make([]string, 0, len(participants))
	for _, p := range participants {
		agentIDs = append(agentIDs, p.AgentID)
	}
	hasCodex := false
	for _, id := range agentIDs {
		if id == "codex" {
			hasCodex = true
			break
		}
	}
	if !hasCodex {
		agentIDs = append(agentIDs, "codex")
	}

	compCtx := CompletionContext{
		Commands: []string{
			"/status", "/goal", "/agents", "/claims", "/evidence", "/inspect", "/approve", "/reject",
			"/route", "/why", "/msg", "/handoff",
			"/checkpoint", "/task", "/export", "/rollback", "/doctor",
			"/policy", "/memory", "/provider", "/providers", "/harness", "/model", "/models",
			"/effort", "/marshal", "/backup", "/store",
			"/alignment", "/verification", "/diff", "/review",
			"/codex", "/claude", "/opencode", "/agy", "/antigravity", "/mcp", "/plugin", "/plugins", "/apply", "/fork",
			"/permission", "/continue", "/egress", "/roster", "/say", "/approval", "/update", "/report", "/?", "/exit",
			"/search", "/features", "/skill", "/skills", "/login", "/logout", "/help", "/quit",
			"/view", "/focus", "/takeover", "/take-over", "/stop", "/task-model",
		},
		Agents:      agentIDs,
		Subcommands: make(map[string][]string),
	}
	compCtx.Subcommands["/view chat"] = []string{"new", "closed", "pending", "resolve"}
	compCtx.Subcommands["/view"] = []string{"board", "classic", "chat", "show", "hide", "takeover", "console"}
	compCtx.Subcommands["/view show"] = []string{"codex", "claude", "opencode", "agy", "marshal"}
	compCtx.Subcommands["/report"] = []string{"--terminal", "--id", "g", "c", "f", "e", "--security"}
	compCtx.Subcommands["/store"] = []string{"check", "counts"}
	compCtx.Subcommands["/store check"] = []string{"quick", "full"}
	compCtx.Subcommands["/goal"] = []string{"create", "edit", "add-constraint", "rm-constraint", "cancel", "constraints", "version", "diff", "criteria", "donotdo", "progress"}
	compCtx.Subcommands["/goal cancel"] = []string{"confirm"}
	compCtx.Subcommands["/checkpoint"] = []string{"create"}
	compCtx.Subcommands["/task"] = []string{"create", "assign", "pause", "resume", "cancel", "retry"}

	compCtx.Subcommands["/inspect"] = []string{"claim", "evidence", "checkpoint", "task", "handoff", "approval", "agent"}
	compCtx.Subcommands["/diff"] = []string{"staged", "unstaged", "untracked", "branch", "turn"}
	compCtx.Subcommands["/memory"] = operatorMemoryReviewSubcommands([]string{"list", "search", "provenance", "inject", "peers", "review", "request", "allow", "deny"})
	// Second level: the agents a channel line can name, plus the keywords.
	// Offer both the short agent command and the canonical provider name.
	compCtx.Subcommands["/memory peers"] = []string{"participants", "claude", "codex", "opencode", "agy", "antigravity"}
	compCtx.Subcommands["/memory inject"] = []string{"auto", "system-prompt", "project-doc", "prompt", "off", "preview", "clear"}
	compCtx.Subcommands["/memory inject preview"] = []string{"claude", "codex", "opencode", "agy", "antigravity"}
	compCtx.Subcommands["/harness"] = []string{"probe", "status", "verify"}
	compCtx.Subcommands["/provider"] = []string{"status", "use", "check", "config"}
	compCtx.Subcommands["/providers"] = compCtx.Subcommands["/provider"]
	compCtx.Subcommands["/alignment"] = []string{"scope", "violations", "blast", "deletions", "resolve", "status"}
	compCtx.Subcommands["/codex"] = providerSubcommands["codex"]
	compCtx.Subcommands["/mcp"] = []string{"list", "add", "get", "remove", "rm", "delete"}
	compCtx.Subcommands["/claude"] = providerSubcommands["claude"]
	compCtx.Subcommands["/opencode"] = providerSubcommands["opencode"]
	compCtx.Subcommands["/agy"] = providerSubcommands["agy"]
	compCtx.Subcommands["/antigravity"] = compCtx.Subcommands["/agy"]
	compCtx.Subcommands["/marshal"] = marshalSubcommands
	compCtx.Subcommands["/marshal model"] = app.PlannerProviders()
	compCtx.Subcommands["/marshal amend"] = []string{"approve", "deny"}
	configureSettingsCompletion(&compCtx)
	compCtx.Subcommands["/marshal draft"] = []string{"discard"}

	for _, reader := range []string{"participants", "claude", "codex", "opencode", "agy", "antigravity"} {
		compCtx.Subcommands["/memory peers "+reader] = []string{"all", "none", "claude", "codex", "opencode", "agy", "antigravity"}
		if reader == "participants" {
			compCtx.Subcommands["/memory peers "+reader] = []string{"all", "claude", "codex", "opencode", "agy", "antigravity"}
		}
	}
	compCtx.Subcommands["/plugin"] = []string{"list", "add", "install", "remove", "rm", "uninstall", "marketplace"}
	compCtx.Subcommands["/plugins"] = []string{"list", "add", "install", "remove", "rm", "uninstall", "marketplace"}
	compCtx.Subcommands["/codex mcp"] = compCtx.Subcommands["/mcp"]
	compCtx.Subcommands["/codex plugin"] = compCtx.Subcommands["/plugin"]
	compCtx.Subcommands["/codex plugins"] = compCtx.Subcommands["/plugin"]
	compCtx.Subcommands["/skill"] = []string{"install"}
	compCtx.Subcommands["/codex skill"] = compCtx.Subcommands["/skill"]
	compCtx.Subcommands["/codex features"] = []string{"list", "enable", "disable"}
	compCtx.Subcommands["/backup"] = []string{"create", "restore"}
	compCtx.Subcommands["/model"] = []string{"show", "list", "select", "effort"}
	compCtx.Subcommands["/provider use"] = []string{"codex", "claude", "opencode", "agy"}
	compCtx.Subcommands["/models"] = compCtx.Subcommands["/provider use"]
	compCtx.Subcommands["/effort"] = []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra", "default"}
	compCtx.Subcommands["/features"] = []string{"list", "enable", "disable"}
	compCtx.Subcommands["/doctor"] = []string{"--verbose", "codex", "provider"}
	compCtx.Subcommands["/search"] = []string{"on", "off", "enable", "disable", "true", "false"}
	compCtx.Subcommands["/fork"] = []string{"--last"}
	compCtx.Subcommands["/codex resume"] = []string{"--last"}
	compCtx.Subcommands["/codex fork"] = compCtx.Subcommands["/fork"]
	compCtx.Subcommands["/codex sandbox"] = []string{"read-only", "workspace-write"}
	compCtx.Subcommands["/codex approval"] = []string{"on-request", "never"}
	compCtx.Subcommands["/codex search"] = compCtx.Subcommands["/search"]

	qualifyProviderCompletions(context.Background(), &compCtx, false)
	completer := NewCompleter(compCtx)
	composer := NewComposer(th)
	composer.SetPrompt(ComposerPromptInfo{
		Project: projectID,
		State:   "NO_GOAL",
		Agent:   "",
	})

	// The Board's keys and views lead the palette; the registry follows.
	paletteActions := append(boardPaletteActions(nil), paletteRegistryActions()...)
	palette := NewCommandPalette(th, paletteActions)
	diffViewer := NewDiffViewer(th, cwd)

	ws := &Workspace{
		commandNames: append([]string(nil), compCtx.Commands...),
		repaint:      make(chan struct{}, 1),
		boardWake:    make(chan struct{}, 1),
		laneNudge:    make(chan struct{}, 1),
		memWake:      make(chan struct{}, 1),
		provWake:     make(chan struct{}, 1),
		verWake:      make(chan struct{}, 1),
		secWake:      make(chan struct{}, 1),
		planWake:     make(chan struct{}, 1),
		archWake:     make(chan struct{}, 1),
		store:        st,
		coord:        collaboration.NewCoordinator(st, nil),
		router:       harness.NewULTRARouter(nil),
		mode:         "manual",
		projectID:    projectID,
		sessionID:    sessionID,
		workDir:      cwd,
		theme:        th,
		composer:     composer,
		completer:    completer,
		palette:      palette,
		diffViewer:   diffViewer,
		terminal:     NewTerminal(os.Stdin, os.Stdout),
		state: UIState{
			ProjectID:          projectID,
			SessionID:          sessionID,
			SessionMode:        "MANUAL",
			UnderstandingState: model.GoalNeedsInput,
			GitStatus:          ProbeGitStatus(cwd),
			Participants:       participants,
		},
	}
	ws.live.byID = make(map[string]*runningWorker)
	ws.workers.crashed = ws.terminal.handBack
	ws.completer.ctx.InstallableSkills = ws.readInstallableSkills
	ws.cmd = NewCommandHandler(ws)
	// The palette ranks by the Board's focus and selection as it opens, and
	// rebuilds its rows then so each one's availability is current.
	ws.palette.context = ws.paletteContext
	ws.palette.refresh = func() []PaletteAction {
		return ws.allActions()
	}
	ws.recoverOpenAsk()
	return ws
}

// registryPaletteActions is paletteRegistryRows for a live workspace's
// refresh closure: each row's availability is the workspace's now.
func (w *Workspace) registryPaletteActions() []PaletteAction {
	return paletteRegistryRows(w)
}

// SetTheme configures the active theme mode and animation setting. NO_COLOR
// and the locale are honoured through ResolveTheme.
func (w *Workspace) SetTheme(mode ThemeMode, animation bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	mode, unicode := ResolveTheme(mode)
	w.theme = NewTheme(mode, unicode, animation)
	w.composer.theme = w.theme
	w.palette.theme = w.theme
	w.diffViewer.theme = w.theme
}

// SetCoordinator sets an explicit coordinator.
func (w *Workspace) SetCoordinator(c *collaboration.Coordinator) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.coord = c
}

// SetRouter sets an explicit ULTRARouter.
func (w *Workspace) SetRouter(r *harness.ULTRARouter) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.router = r
}

// RefreshState pulls current ground truth from canonical SQLite tables and live probes.
func (w *Workspace) RefreshState(ctx context.Context) error {
	return w.refreshState(ctx, true)
}

func (w *Workspace) refreshState(ctx context.Context, probe bool) error {
	w.mu.RLock()
	state := w.state
	state.Participants = append([]model.Participant(nil), state.Participants...)
	previousMessages := len(state.RecentMessages)
	st, workDir := w.store, w.workDir
	w.mu.RUnlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.state.GitStatus = state.GitStatus
		w.state.Participants = state.Participants
		w.state.Goal = state.Goal
		w.state.Claims = state.Claims
		w.state.UnderstandingState = state.UnderstandingState
		w.state.TerminationState = state.TerminationState
		w.state.ActiveTurn = state.ActiveTurn
		w.state.RecentMessages = state.RecentMessages
		w.state.PendingApprovals = state.PendingApprovals
	}()

	w.refreshBoardSettings(ctx)

	// 1. Live Git status
	if probe {
		state.GitStatus = ProbeGitStatus(workDir)
	}
	w.noteRunControl(ctx)

	// 2. Reconcile participants with real live probes (honest state)
	if probe {
		state.Participants = DiscoverTeamParticipants(state.Participants)
	}

	if st == nil {
		return nil
	}

	// 3. Recover active GoalContract for this session
	goal, err := st.GetActiveGoalContract(ctx, w.sessionID)
	if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
		return fmt.Errorf("read active goal: %w; reopen the TUI and check /store", err)
	}
	if err == nil {
		state.Goal = goal
		state.UnderstandingState = goal.UnderstandingState

		// 4. Recover Claims for this goal
		claims, err := st.ListClaimsByGoal(ctx, goal.ID, goal.Revision)
		if err == nil {
			state.Claims = claims
		}

		// 6. Recover Termination status if any
		term, err := st.GetGoalTermination(ctx, w.sessionID, goal.ID, goal.Revision)
		if err == nil && term != nil {
			state.TerminationState = term.State
		} else if errors.Is(err, model.ErrNotFound) {
			state.TerminationState = ""
		}
	}

	// 7. Recover Collaborative Session if existing
	sess, err := st.GetTeamSession(ctx, w.sessionID)
	if err == nil && sess != nil {
		state.Participants = DiscoverTeamParticipants(sess.Participants)
		state.ActiveTurn = sess.ActiveTurn
	}

	// Re-apply any recorded provider auth-unavailable state after the live
	// participant probe resets activity, so text surfaces such as /agents keep
	// an unsigned-in provider marked UNAVAILABLE rather than IDLE.
	state, _ = applyAuthUnavailableToState(state, workDir)

	// 8. Recover recent messages
	msgs, err := st.ListAgentMessages(ctx, w.sessionID, 30)
	if err == nil {
		state.RecentMessages = msgs
	}

	// 8b. Recover pending approvals
	pending, err := st.ListPendingApprovals(ctx, state.ProjectID)
	if err == nil {
		state.PendingApprovals = pending
	}

	// 9. Update autocomplete context with live objects
	var claimIDs []string
	var evidenceIDs []string
	for _, c := range state.Claims {
		claimIDs = append(claimIDs, c.ID)
		for _, ev := range append(append([]model.EvidenceRef{}, c.SupportingEvidence...), c.ContradictingEvidence...) {
			evidenceIDs = append(evidenceIDs, ev.EvidenceID)
		}
	}
	var agentIDs []string
	for _, p := range state.Participants {
		agentIDs = append(agentIDs, p.AgentID)
	}

	tasks, _ := st.ListTasks(ctx)
	var taskIDs []string
	for _, t := range tasks {
		taskIDs = append(taskIDs, t.ID)
	}

	var cpIDs []string
	if st != nil {
		checkpoints, _ := st.ListHandoffCheckpoints(ctx, "task-interactive")
		for _, cp := range checkpoints {
			cpIDs = append(cpIDs, cp.ID)
		}
	}

	w.postUI(ctx, func() {
		w.promptMu.Lock()
		defer w.promptMu.Unlock()
		if w.scrollOffset > 0 && len(state.RecentMessages) > previousMessages {
			w.unreadNew += len(state.RecentMessages) - previousMessages
		}
		compCtx := w.completer.ctx
		compCtx.Claims, compCtx.Evidence, compCtx.Agents = claimIDs, evidenceIDs, agentIDs
		compCtx.Tasks, compCtx.Checkpoints = taskIDs, cpIDs
		w.completer.UpdateContext(compCtx)
		w.composer.SetPrompt(ComposerPromptInfo{Project: w.projectID, State: string(state.UnderstandingState)})
	})

	return nil
}

// GetUIState returns a snapshot copy of current UI state.
func (w *Workspace) GetUIState() UIState {
	w.mu.RLock()
	state := w.state
	w.mu.RUnlock()
	readiness, _ := w.executionReadiness()
	state.ReadinessBlocker = startup.NoProviderBlockerFor(readiness.Blocker, startup.NoProviderAfterBoard)
	return state
}

// SetPollingService attaches the in-process app observation source. Ownership
// and shutdown remain with the composition root.
func (w *Workspace) SetPollingService(service *app.PollingService) {
	w.polling = service
}

// ExecuteCommand executes an interactive slash command.
func (w *Workspace) ExecuteCommand(ctx context.Context, line string) (string, error) {
	res, err := w.cmd.Handle(ctx, line)
	if err != nil {
		return res, err
	}
	_ = w.RefreshState(ctx)
	w.replayWorkerAlerts(ctx)
	return res, nil
}

// Run starts the interactive terminal loop.
// Supports full raw mode line editing, Tab autocomplete, Ctrl+K palette, diff viewer,
// or clean fallback to buffered scanner if non-terminal.
func (w *Workspace) Run(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if w.hostCodexAccount != nil {
		w.startBackground(ctx, w.observeHostCodexAccount)
	} else if w.polling == nil {
		w.startUsage(ctx)
	} else {
		w.startBackground(ctx, w.observePolling)
	}
	if w.providerHomes.local != nil || w.providerHomes.read != nil {
		w.startBackground(ctx, w.refreshProviderHomes)
	}
	w.startBackground(ctx, w.observeInboxApprovals)
	w.startBackground(ctx, w.followLimitLow)
	defer w.Close()
	w.out = out
	if w.terminal != nil && w.terminal.IsTerminal() && in == os.Stdin && out == os.Stdout {
		w.uiEvents = make(chan func(), 64)
	}
	_ = w.RefreshState(ctx)
	w.replayWorkerAlerts(ctx)

	// The check is a read of a public feed and installs nothing. It runs off
	// this path so a slow or unreachable feed cannot delay the workspace.
	w.checkForUpdateInBackground(ctx)
	// The project knowledge index is never built at start: a function that
	// needs it starts it on demand. The Board only listens, so that build's
	// progress line shows here without the start reading the folder.
	w.watchProjectKnowledgeIndex()

	// Check if running in a real interactive terminal
	if w.terminal != nil && w.terminal.IsTerminal() && in == os.Stdin && out == os.Stdout {
		if err := w.runRawTerminal(ctx); err != nil {
			return err
		}
		return nil
	}

	w.startAttention(ctx)
	// Fallback for piped or non-terminal environments
	if w.nativeOnStart != nil {
		return fmt.Errorf("native agent requires an interactive terminal; for one-shot, non-interactive work use %s", nativeOneShotHint(w.nativeStartupProvider))
	}
	return w.runLineScanner(ctx, in, out)
}

// nativeOneShotHint names the provider's own one-shot CLI form so a native
// launch without a terminal can tell the operator exactly what to run instead
// of only refusing.
func nativeOneShotHint(provider string) string {
	switch provider {
	case "codex":
		return `marshal codex exec "<prompt>"`
	case "opencode":
		return `marshal opencode run "<prompt>"`
	case "claude":
		return `marshal claude -p "<prompt>"`
	case "antigravity":
		return `marshal agy -p "<prompt>"`
	}
	return "marshal tui"
}

func (w *Workspace) runRawTerminal(ctx context.Context) error {
	releaseOutput, err := w.terminal.boundOutput()
	if err != nil {
		return err
	}
	defer releaseOutput()
	if w.out == nil {
		w.out = os.Stdout
	}
	if err := w.terminal.MakeRaw(); err != nil {
		return w.runLineScanner(ctx, os.Stdin, os.Stdout)
	}

	w.out = w.terminal.out

	// Run on the alternate screen so the workspace never disturbs the shell's
	// scrollback, and unwind it in reverse on every exit path, including a
	// panic, so a crash cannot strand the terminal in raw mode.
	w.terminal.EnterAltScreen()
	w.terminal.EnableBracketedPaste()
	w.syncMouseMode()
	w.screen = NewScreen(w.terminal)
	w.mu.Lock()
	// The Board is the screen from the start, a run or not. The test
	// seam keeps the classic screen for the classic composer's PTY tests.
	w.homeBoard = os.Getenv("MARSHAL_TEST_CLASSIC_SCREEN") != "1"
	w.mu.Unlock()
	leaving := ""
	defer func() {
		w.terminal.DisableMouse()
		w.terminal.DisableBracketedPaste()
		w.terminal.ShowCursor()
		w.terminal.LeaveAltScreen()
		w.terminal.Restore()
		fmt.Fprintln(w.out, leaving)
	}()
	loopCtx, loopCancel := context.WithCancel(ctx)
	ctx = loopCtx
	defer func() { loopCancel(); w.Close() }()
	defer func() { leaving = w.leavingNote() }()
	w.startAnimator()
	defer w.stopAnimator()
	defer w.detachConsole()
	// The doctor runs at every start, in the background, so the first paint
	// and the opening animation are not blocked while it checks the project.
	w.startBackground(ctx, w.runLaunchCheck)
	if w.homeBoard {
		// The Web Board is the full interface: it starts with the Board.
		w.startBackground(ctx, w.autoStartWebBoard)
	}
	w.startFollowers(ctx)
	w.resumeDeferredOwnerOrders()
	// The host watcher runs for as long as this screen does.
	w.startHostWatch(ctx)
	// The opening animation plays on the first paint when the Board home has
	// no active run and motion is allowed; it never blocks the doctor or the
	// chat start running underneath it.
	w.startOpening(ctx)
	w.renderFullView()
	if w.nativeOnStart != nil {
		args := *w.nativeOnStart
		w.nativeOnStart = nil
		provider := w.nativeStartupProvider
		if provider == "" {
			provider = "codex"
		}
		// Not on this loop: opening waits for the host, and the provider's own
		// programs wait for the loop to give them the terminal.
		w.workers.start(ctx, &w.commandWG, func(ctx context.Context) {
			result, err := w.openProviderCommand(ctx, provider, args)
			w.postUI(ctx, func() {
				w.recordCommandResultFrom(commandSourceBoard, "/"+canonicalNeutralProvider(provider), result, err)
				w.renderFullView()
			})
		})
	}

	// Read keys on their own goroutine. ReadKey blocks on the terminal, so
	// polling it from the select's default branch pinned the loop inside that
	// branch and starved SIGWINCH: a resize only repainted once the operator
	// happened to press a key. Feeding keys through a channel makes input and
	// resize equal event sources, and the select blocks rather than spinning.
	type keyRead struct {
		event KeyEvent
		err   error
	}
	keys := make(chan keyRead)
	// Acknowledge processing before reading again: an interactive child must
	// own stdin exclusively until its command handler returns.
	readNext := make(chan struct{})
	readerDone := make(chan struct{})
	readerCtx, readerCancel := context.WithCancel(ctx)
	readerStopped := make(chan struct{})
	defer func() { close(readerDone); readerCancel(); <-readerStopped }()
	// Signal scans before waiting for terminal and dock cleanup.
	defer func() {
		loopCancel()
		w.noteMarshalShutdown()
		w.workers.stop()
	}()

	go func() {
		defer close(readerStopped)
		for {
			ev, err := w.terminal.ReadKeyContext(readerCtx)
			select {
			case keys <- keyRead{ev, err}:
			case <-readerDone:
				return
			}
			if err != nil {
				return
			}
			select {
			case <-readNext:
			case <-readerDone:
				return
			}
		}
	}()

	// Notifications need to run on this loop but are not UI mutations.
	w.attentionPoll(ctx)
	beat := time.NewTicker(time.Second)
	defer beat.Stop()
	lastAttention := time.Now()
	keyPending := false
	for {
		if keyPending {
			select {
			case readNext <- struct{}{}:
			case <-ctx.Done():
				return nil
			}
			keyPending = false
		}
		select {
		case <-ctx.Done():
			return nil
		case now := <-beat.C:
			w.screen.tickClock(now)
			if w.refreshConsoleEvidence(ctx) {
				w.renderFullView()
			}
			if w.vitalsDirty.Swap(false) {
				w.refreshVitalsRow()
			}
			if now.Sub(lastAttention) >= 2*time.Second {
				w.attentionPoll(ctx)
				lastAttention = now
			}
		case fn := <-w.uiEvents:
			fn()
			if w.commandExitRequested() {
				return nil
			}
			w.renderFullView()
		case <-w.repaint:
			w.renderFullView()
		case <-w.terminal.ResizeEvents():
			// A resize invalidates the diff baseline: the previous frame was
			// laid out for the old geometry.
			w.screen.Reset()
			w.renderFullView()
			// The window's split follows its new width.
			w.kickDock()
		case kr := <-keys:
			keyPending = kr.err == nil
			event, err := kr.event, kr.err
			if err != nil {
				if err == io.EOF {
					return nil
				}
				return fmt.Errorf("read terminal input: %w", err)
			}

			if w.handleTerminalKey(ctx, event) {
				return nil
			}
		}
	}
}

// stopAskNote is the question the Board's first Ctrl+X asks.
const stopAskNote = "Stop running work? " + yesNoWords + " Press Ctrl+X again in a moment. Worktrees, branches and hand-ins stay."

// stopAskWindow is how long the Ctrl+X question waits for its answer; after
// it a Ctrl+X asks again.
const stopAskWindow = 10 * time.Second

// ctrlXStep says what a Ctrl+X does now.
type ctrlXStep int

const (
	ctrlXAsk     ctrlXStep = iota // no question is open (or it lapsed): ask
	ctrlXTooSoon                  // the question was just asked: a repeat or a bounce
	ctrlXStop                     // the deliberate second press
)

// ctrlXConfirms judges a Ctrl+X while the stop question may be open. The
// second press stops only when it is no burst, comes at least confirmPause
// after the first and within stopAskWindow of it, the time the footer shows
// the question: a held key (auto-repeat), a bounce, or a press long after
// the question was asked never stops every worker.
func (w *Workspace) ctrlXConfirms(event KeyEvent) ctrlXStep {
	if !w.stopAsk.Load() {
		return ctrlXAsk
	}
	a := w.stopAskArm
	at := keyTime(event)
	if !w.stopQuestionOpen(at) {
		return ctrlXAsk
	}
	if event.Burst || !event.At.IsZero() && event.At.Sub(a.at) < confirmPause {
		return ctrlXTooSoon
	}
	return ctrlXStop
}

func (w *Workspace) confirmStopKey(ctx context.Context, event KeyEvent, key string) {
	// A deliberate second press confirms Stop. A held key or a bounce
	// cannot stop running work.
	switch w.ctrlXConfirms(event) {
	case ctrlXStop:
		w.stopAsk.Store(false)
		w.runCommand(ctx, "/stop")
	case ctrlXTooSoon:
		w.stopAsk.Store(false)
		w.setOutput(strings.ReplaceAll("That Ctrl+X came too soon, so nothing was stopped. Press Ctrl+X, then Ctrl+X again a moment later.", "Ctrl+X", key), true)
		w.renderFullView()
	default:
		w.stopAskShift = event.Type == KeyRune
		w.stopAsk.Store(true)
		w.setOutput(strings.ReplaceAll(stopAskNote, "Ctrl+X", key), false)
		w.stopAskArm, w.stopAskSeq = w.armKey(event), w.outputSeq.Load()
		w.renderFullView()
	}
}

// handleTerminalKey routes one key the way the raw terminal loop does:
// overlays first, then the Board, the inbox, navigation, the palette and
// finally the composer, painting after each. It reports whether the key
// asked the workspace to exit. Tests drive the Board through it so they
// take exactly the branches the loop takes.
func (w *Workspace) handleTerminalKey(ctx context.Context, event KeyEvent) (exit bool) {
	// Motion never dismisses a question or sends input to a conversation.
	if event.Type == KeyMouse && event.MouseButton&32 != 0 {
		if event.MouseButton == 35 && !event.MouseRelease && w.consolePointer(ctx, event, true) {
			w.renderFullView()
		}
		return false
	}
	// A painted place that stands for a key answers before anything that would
	// take the click itself, such as an open question.
	if h, ok := w.keyHit(event); ok {
		return w.pressKeyHit(ctx, h, event)
	}
	// Every key counts, the ones the chat or Ctrl+C take too: a key that
	// waits out keySettle, or a question a key asked, sees that another
	// key came (board_typing.go).
	w.countKey(event)
	w.followLeftTyping()
	if took, exit := w.handleQuitAskKey(ctx, event); took {
		if exit {
			w.clearTerminal()
			return true
		}
		w.renderFullView()
		return false
	}
	// A conversation of the owner's own has the whole window and every key.
	if w.handleHandKey(ctx, event) {
		w.renderFullView()
		return w.commandExitRequested()
	}
	// The link popup's copy key also works when the docked chat has focus.
	if event.Type == KeyRune && event.Rune == 'c' && isWebLinkReply(w.boardAnswerText()) && w.handleBoardAnswerKey(event) {
		w.renderFullView()
		return false
	}
	// A pending Board confirmation owns Enter even when the chat is docked.
	// Run the typing guard first so a burst still cancels the confirmation.
	if event.Type == KeyEnter && w.boardVisible() && w.typing.ask != nil && w.typing.ask.pauseBound {
		if w.boardTypingKey(event) || w.handleKeyAsk(event) {
			w.renderFullView()
			return false
		}
	}
	// A number typed for the card on screen is its answer, not a message.
	if w.consoleBoxKey(event) {
		w.renderFullView()
		return false
	}
	// The native Marshal chat owns typing while its composer is focused.
	if w.handleDockedChatKey(ctx, event) {
		switch event.Type {
		case KeyRune, KeyPaste, KeyBackspace, KeyEsc:
			w.clearCommandFailure()
		}
		w.renderFullView()
		return w.commandExitRequested()
	}
	if w.boardVisible() {
		switch event.Type {
		case KeyRune, KeyPaste, KeyBackspace:
			if event.Type != KeyRune || (event.Rune != 'j' && event.Rune != 'k') || w.boardAnswerText() == "" {
				w.clearCommandFailure()
			}
		case KeyEsc:
			if !w.palette.IsOpen() && !w.diffViewer.IsOpen() && !w.boardHelp.Load() &&
				!w.composing() && !w.completionOpen && !w.inboxView.Confirming() && w.typing.ask == nil &&
				w.clearCommandFailure() {
				w.renderFullView()
				return false
			}
		}
	}
	if event.Type == KeyF11 {
		// Routing to the planner is independent of Board prompts and
		// provider input. Dismiss the overlays without answering them.
		w.diffViewer.Close()
		w.palette.Close()
		w.boardHelp.Store(false)
		w.closeBoardAnswer()
		if w.completionOpen {
			w.closeCompletion()
		}
		if w.marshalPickerOpen() {
			w.closeMarshalPicker()
		}
		w.closePicker()
		if w.boardVisible() {
			w.openChatFromBoard(ctx)
		}
		w.renderFullView()
		return false
	}
	// Ctrl+C is an interrupt, not a quit. It unwinds the innermost
	// context first: an open overlay, then pending composer input. Only
	// when there is nothing left to interrupt does a second consecutive
	// press exit, so a reflexive Ctrl+C never discards a session the
	// operator is still working in.
	if event.Type == KeyCtrlC {
		if w.palette.IsOpen() {
			w.palette.Close()
			w.interruptArmed = false
			w.renderFullView()
			return false
		}
		if w.boardHelp.Swap(false) {
			w.interruptArmed = false
			w.renderFullView()
			return false
		}
		if w.marshalPickerOpen() {
			w.closeMarshalPicker()
			w.interruptArmed = false
			w.renderFullView()
			return false
		}
		if w.diffViewer.IsOpen() {
			w.diffViewer.Close()
			w.interruptArmed = false
			w.renderFullView()
			return false
		}
		if c := w.homeConsoleStatus(); c != nil && c.panels != nil && c.panels.Open() && w.consoleAttentionFree() {
			c.closePanels()
			w.renderFullView()
			return false
		}
		if w.composing() {
			w.composer.SetText("")
			w.say.open.Store(false)
			w.interruptArmed = false
			w.renderFullView()
			return false
		}
		// Only with nothing left to unwind does Ctrl+C stop the running
		// command, and it always says so. The Manual step of a task runs
		// beside the commands; Stop (Ctrl+X) ends it.
		if w.commandBusy.Load() {
			dropped := w.clearCommandQueue()
			w.cancelCommandFor(errOwnerCancelled)
			switch {
			case dropped == 1:
				w.RecordActivity("Cancelled the running command; 1 queued command was dropped.")
			case dropped > 1:
				w.RecordActivity(fmt.Sprintf("Cancelled the running command; %d queued commands were dropped.", dropped))
			default:
				w.RecordActivity("Cancelled the running command (Ctrl+C).")
			}
			return false
		}
		if !w.interruptArmed {
			w.interruptArmed = true
			w.renderFullView()
			return false
		}
		if why := w.leaveRefused(); why != "" {
			w.interruptArmed = false
			w.setOutput(why, false)
			w.renderFullView()
			return false
		}
		w.clearTerminal()
		return true
	}

	// Any other key cancels a pending exit confirmation.
	if w.interruptArmed {
		w.interruptArmed = false
		w.renderFullView()
	}

	// Only a second press of the same stop shortcut can confirm.
	// Once the question has left the footer the key is itself again.
	shiftX := event.Type == KeyRune && event.Rune == 'X'
	sameStopKey := shiftX && w.stopAskShift || event.Type == KeyCtrlX && !w.stopAskShift
	stopShown := w.stopQuestionOpen(keyTime(event)) || w.outputSeq.Load() == w.stopAskSeq
	if !sameStopKey && event.Type != KeyMouse && event.Type != KeyUnknown && w.stopAsk.Swap(false) && stopShown {
		// A word starting with X can cancel the prompt on its next letter.
		// Keep the rest of that word from invoking Board shortcuts.
		if w.stopAskShift && event.Type == KeyRune {
			w.holdAfterStray(event)
		}
		// An answer that came while the question waited shows now instead.
		if w.outputSeq.Load() == w.stopAskSeq {
			w.setOutput("Still here. Nothing was stopped.", false)
		}
		w.renderFullView()
		return false
	}
	// A click elsewhere answers it with "keep" too, and then does what it clicks.
	// One on the text of the question, or the second of a double-click that asked,
	// does not.
	if event.Type == KeyMouse && !event.MouseRelease && event.MouseButton&32 == 0 &&
		!w.boardHits.beside("stop:", event.MouseRow-1) && (event.At.IsZero() || event.At.Sub(w.stopAskArm.at) >= handCardSettles) {
		w.stopAsk.Store(false)
	}

	// Typed text on the Board is never run as Board keys, and it cancels
	// any question a key asked (board_typing.go).
	if w.ignoreRepeatedYes(event) {
		return false
	}
	// The text of a waiting message is typed as fast as any other, and none
	// of it answers a card.
	if c := w.consoleMount; c != nil && c.delivery.editor != nil && w.consoleDeliveryKey(event) {
		w.renderFullView()
		return false
	}
	if w.boardThreadFindKey(event) {
		w.renderFullView()
		return false
	}
	// An armed inbox may own a typed ID or return note, including paste.
	// Otherwise keep the Board typing guard and bind decisions before
	// holdBoardKey can replay a delayed key on a replacement request.
	if w.beginConsoleInput(ctx, event) {
		w.clearCommandFailure()
		w.renderFullView()
		return w.commandExitRequested()
	}
	attention := w.focusedConsoleAttention(event)
	if attention != nil && attention.arm.armed && (attention.dock.Target().Kind == decisionInbox || attention.dock.Editing()) {
		if attention.handleFocused(event) {
			w.renderFullView()
			return false
		}
		attention = nil
	}
	if w.boardTypingKey(event) || attention != nil && attention.handleFocused(event) {
		w.renderFullView()
		return false
	}
	// A letter or digit for the bare Board waits a moment first.
	if w.holdBoardKey(ctx, event) {
		w.renderFullView()
		return false
	}

	// A stop chosen in the palette takes the next key (board_typing.go).
	if took, exit := w.handlePaletteStopKey(ctx, event); took {
		if exit {
			w.clearTerminal()
			return true
		}
		w.renderFullView()
		return false
	}

	// A step y asked about takes the next key (board_typing.go).
	if w.handleKeyAsk(event) {
		w.renderFullView()
		return false
	}

	// Home offers these actions through the palette. Other screens retain
	// their local function keys, and F11 is handled above for every screen.
	if w.onBoardHome() && event.Type >= KeyF1 && event.Type <= KeyF12 {
		return false
	}
	switch event.Type {
	case KeyF7:
		w.runCommand(ctx, "/codex")
		return false
	case KeyF8:
		w.runCommand(ctx, "/claude")
		return false
	case KeyF9:
		w.runCommand(ctx, "/opencode")
		return false
	case KeyF10:
		w.runCommand(ctx, w.updateKeyCommand())
		return false
	case KeyF12:
		w.runCommand(ctx, "/agy")
		return false
	}
	if event.Type == KeyCtrlX {
		w.confirmStopKey(ctx, event, "Ctrl+X")
		return false
	}
	if w.handleBoardMouse(ctx, event) {
		// A click can quit as its key does (the "what next?" card's q).
		if w.commandExitRequested() {
			w.clearTerminal()
			return true
		}
		w.renderFullView()
		return false
	}
	if w.handleMarshalPickerKey(ctx, event) {
		w.renderFullView()
		return false
	}
	if w.handleBoardHelpKey(event) {
		w.renderFullView()
		return false
	}
	if w.handleBoardAnswerKey(event) {
		w.renderFullView()
		return false
	}
	if handled, exit := w.handleBlockedBoardKey(event); handled {
		if exit {
			w.clearTerminal()
			return true
		}
		w.renderFullView()
		return false
	}
	if w.consoleFocusKey(ctx, event) || w.handleBoardKey(event) {
		if w.commandExitRequested() {
			w.clearTerminal()
			return true
		}
		w.renderFullView()
		return false
	}
	// Inbox decisions (allow, deny, a gate's confirmation) are made from
	// explicit decision focus (board_decisions_view.go) or on the Web Board.
	// Space and Ctrl+K open the one palette (P5-04). Ctrl+K edits text while
	// the composer holds some; Space is a space anywhere but the bare Board.
	if event.Type == KeyCtrlK && (w.palette.IsOpen() || !w.composing()) {
		w.closeCompletion()
		w.palette.Toggle()
		w.syncMouseMode()
		w.renderFullView()
		return false
	}
	if event.Type == KeyRune && event.Rune == ' ' && !w.palette.IsOpen() && w.boardVisible() &&
		!w.composing() && !w.completionOpen && !w.inboxView.Confirming() {
		w.closeCompletion()
		w.palette.Open()
		w.syncMouseMode()
		w.renderFullView()
		return false
	}

	if w.palette.IsOpen() {
		action, executed := w.palette.HandleKey(event)
		if executed && action != nil {
			if w.askPaletteStop(event, *action) {
				w.renderFullView()
				return false
			}
			w.runPaletteAction(ctx, *action)
		}
		w.renderFullView()
		return false
	}

	if w.taskDiff.HandleKey(w, event) {
		w.renderFullView()
		return false
	}

	// Handle Diff Viewer (d / Esc)
	if w.diffViewer.IsOpen() {
		if w.switchDiffSource(ctx, event) || w.diffViewer.HandleKey(event) {
			w.renderFullView()
			return false
		}
	}

	// Function keys (F1–F6) provide immediate one-touch actions without typing
	switch event.Type {
	case KeyF1:
		w.runCommand(ctx, "/help")
		return false
	case KeyF2:
		w.runCommand(ctx, "/review")
		return false
	case KeyF4:
		w.runCommand(ctx, "/status")
		return false
	case KeyF5:
		w.runCommand(ctx, "/models")
		return false
	case KeyF6:
		w.showMCPFailure(ctx)
		return false
	}

	// Advertised single-rune shortcuts when composer is empty and no popup/overlay is active
	if !w.onBoardHome() && w.handleShortcut(ctx, event) {
		return false
	}

	// Esc on an empty composer does nothing: there is no menu to open.
	if event.Type == KeyEsc && (w.say.open.Load() || w.boardVisible() && w.composer.Text() != "" && !w.completionOpen) {
		// Esc closes the message to the Marshal; what was typed is
		// dropped as Esc drops a command. On the Board a line that holds
		// text is that same message line ("to the Marshal ›") even when
		// typing, not s, opened it, so Esc closes it too.
		w.say.open.Store(false)
		w.composer.SetText("")
		w.renderFullView()
		return false
	}
	if event.Type == KeyEsc && w.composer.Text() == "" && w.boardVisible() {
		// The Board marked its answer as read. The Console takes it off.
		if w.homeConsoleStatus() != nil {
			w.renderFullView()
		}
		return false
	}
	if event.Type == KeyEsc && w.composer.Text() == "" && !w.completionOpen && !w.diffViewer.IsOpen() && !w.palette.IsOpen() {
		return false
	}

	// While the completion popup is open it owns the arrow keys, Tab,
	// Enter and Esc, so selection is never confused with history
	// navigation or submit. Moving the highlight leaves the buffer
	// alone; only accepting writes to it.
	if w.completionOpen {
		switch event.Type {
		case KeyEsc:
			w.closeCompletion()
			if w.boardVisible() && strings.HasPrefix(w.composer.Text(), "/") {
				// On the Board Esc closes the command line: the "/" and
				// what follows it are dropped and the keys go back to the
				// Board.
				w.composer.SetText("")
				w.renderFullView()
				return false
			}
			w.renderComposer()
			return false
		case KeyUp:
			w.moveCompletion(-1)
			w.renderComposer()
			return false
		case KeyDown:
			w.moveCompletion(1)
			w.renderComposer()
			return false
		case KeyShiftTab:
			w.cycleCompletion(-1)
			w.renderComposer()
			return false
		case KeyTab:
			// Tab steps to the next candidate and leaves the menu open,
			// the way a shell does. It never submits: Enter settles the
			// choice, and the operator can still add arguments first.
			w.cycleCompletion(1)
			w.renderComposer()
			return false
		case KeyEnter:
			if w.takeLineAction(ctx) {
				return w.commandExitRequested()
			}
			// Enter settles the candidate being completed and stops
			// there, so the operator can Tab again for the next level
			// rather than running something half-written. The second
			// Enter runs it through the ordinary path, because by then
			// no menu is open.
			//
			// Nothing is being completed when the word at the cursor is
			// empty: the menu is only offering what could come next.
			// Without an explicit selection, Enter means what it
			// always means. Without this, "/status " — a finished command
			// with a trailing space — would take a subcommand instead
			// of running, and the operator would watch Enter not work.
			if w.completionShouldSubmit() {
				w.closeCompletion()
				cmd, submitted := w.composer.HandleKey(KeyEvent{Type: KeyEnter})
				if submitted && w.runProviderLine(ctx, cmd) {
					w.renderFullView()
					return false
				}
				if submitted {
					w.runCommand(ctx, cmd)
					if w.commandExitRequested() {
						w.clearTerminal()
						return true
					}
				}
				w.renderComposer()
				return false
			}
			w.acceptCompletion()
			w.renderComposer()
			return false
		}
	}

	// Tab with no menu open offers one. An empty composer gets the full
	// command list, which is how the surface is discovered without
	// knowing a single command name already.
	if event.Type == KeyTab || event.Type == KeyShiftTab {
		if w.composer.Text() == "" {
			w.composer.SetText("/")
			w.composer.cursor = 1
		}
		w.refreshCompletion()
		w.renderComposer()
		return false
	}

	// Scroll navigation for transcript activity
	if event.Type == KeyPgUp {
		w.scrollOffset += 5
		w.renderFullView()
		return false
	}
	if event.Type == KeyPgDn {
		w.scrollOffset -= 5
		if w.scrollOffset < 0 {
			w.scrollOffset = 0
		}
		w.renderFullView()
		return false
	}
	if event.Type == KeyEnd && w.scrollOffset > 0 {
		w.scrollOffset = 0
		w.unreadNew = 0
		w.renderFullView()
		return false
	}

	if event.Type == KeyEnter && w.composer.Text() == "" && w.say.open.Load() {
		w.say.open.Store(false)
		w.renderFullView()
		return false
	}
	// On the Board a letter reaches the line editor only once s, /, or a
	// reply the Board placed there has given it the keyboard.
	if w.strayBoardKey(event) {
		w.renderFullView()
		return false
	}
	// Pass key to composer line editor
	cmd, submitted := w.composer.HandleKey(event)
	// The menu follows the buffer rather than being summoned: typing a
	// trigger opens it, typing on narrows it, and typing past it closes
	// it, which is what makes it discoverable without pressing Tab.
	if !submitted {
		w.refreshCompletion()
	} else {
		w.closeCompletion()
	}
	if submitted {
		if revoke := credentialRevokeCommand(cmd); revoke != "" {
			cmd = revoke
		}
		// On the Board, a line that is not a command is said to the
		// Marshal: it goes to the chat as the operator's message.
		w.say.open.Store(false)
		if w.boardVisible() && !strings.HasPrefix(strings.TrimSpace(cmd), "/") && !strings.EqualFold(strings.TrimSpace(cmd), "continue") {
			if reply, err, handled := w.terminalSentence(ctx, cmd); handled {
				// A Manual step said in words: the typed command its button stands for.
				if reply != "" || err != nil {
					w.recordCommandResult(strings.TrimSpace(cmd), reply, err)
				}
			} else {
				w.sayFromLine(ctx, cmd)
			}
			w.renderFullView()
			return false
		}
		if w.runProviderLine(ctx, cmd) {
			w.renderFullView()
			return false
		}
		w.runCommand(ctx, cmd)
		if w.commandExitRequested() {
			w.clearTerminal()
			return true
		}
	}
	w.renderComposer()
	return false
}

// startFollowers starts the Board's follower and each body view's. They
// stop with ctx or when the workspace closes, and a closed view's follower
// sleeps without reading anything.
func (w *Workspace) startFollowers(ctx context.Context) {
	w.startBackground(ctx, w.followBoard)
	if editionExtreme {
		w.startBackground(ctx, w.followCredentialActivity)
	}
	// The first-use card reads the providers once, off the paint path.
	w.startBackground(ctx, w.loadFirstUse)
	// The Memory view reads the store only while it is open.
	w.startBackground(ctx, w.followMemory)
	// So does the Providers view.
	w.startBackground(ctx, w.followProviders)
	// So does the Verify view.
	w.startBackground(ctx, w.followVerify)
	// So does the Security view.
	w.startBackground(ctx, w.followSecurity)
	// So do the Plan and Architecture views.
	w.startBackground(ctx, w.followPlan)
	w.startBackground(ctx, w.followArch)
	// The plan-only guard looks at the main tree while the Marshal plans.
	w.startBackground(ctx, w.followGuard)
}

// clearTerminal clears the screen when there is a terminal to clear.
func (w *Workspace) clearTerminal() {
	if w.terminal != nil {
		w.terminal.ClearScreen()
	}
}

func (w *Workspace) handleShortcut(ctx context.Context, event KeyEvent) bool {
	if event.Type == KeyRune && !w.composing() && !w.completionOpen && !w.diffViewer.IsOpen() && !w.palette.IsOpen() {
		switch event.Rune {
		case 'm':
			// The palette also dispatches this picker shortcut. F11 focuses chat.
			// With no Board, an inbox confirmation or the inspector open, m
			// is ordinary composer input.
			if !w.boardVisible() || w.inboxView.Confirming() || w.inboxView.Inspecting() {
				return false
			}
			if !w.boardWorkModeChosen() {
				w.setOutput(chooseModeFirst("Choose a work mode on Home"), true)
				return true
			}
			// In a typed word it does nothing (board_typing.go): the
			// picker's Enter would choose a Marshal.
			w.settleKey(event, func() { w.openMarshalPicker(ctx) })
			return true
		case 'd':
			w.runCommand(ctx, "/diff")
			return true
		case '?':
			// Over the Board, ? opens the keys; elsewhere the overview.
			if w.boardVisible() {
				w.openBoardHelp()
				w.renderFullView()
				return true
			}
			w.runCommand(ctx, "/help")
			return true
		}
	}
	return false
}

func (w *Workspace) commandExitRequested() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.exitRequested
}

func priorityCommand(cmd string) bool {
	parts := strings.Fields(cmd)
	if len(parts) == 0 {
		return false
	}
	switch strings.ToLower(parts[0]) {
	case "/stop", "/pause", "continue", "/takeover", "/take-over", "/cancel", "/focus", "/view":
		return true
	case "/continue":
		return len(parts) == 1
	case "/resume":
		return len(parts) == 1 || strings.EqualFold(parts[1], "all") || strings.HasPrefix(parts[1], "run:")
	case "/marshal":
		return len(parts) > 1 && oneOf(strings.ToLower(parts[1]), "stop", "pause", "resume")
	}
	return false
}

// runCommand executes a command and records its result as workspace activity.
//
// Output is stored in state and painted as part of the next frame rather than
// printed directly, so a command response cannot scroll the screen or leave
// chrome behind in scrollback.
func (w *Workspace) runCommand(ctx context.Context, cmd string) {
	if commandSeen != nil {
		commandSeen(cmd)
	}
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "/quit", "/exit":
		w.requestQuit(ctx)
		w.renderFullView()
		return
	}
	ctx = context.WithValue(w.stampCommandSource(ctx), commandTurnKey{}, w.commandTurns.Add(1))
	src := commandSourceOf(ctx)
	if w.uiEvents != nil && priorityCommand(cmd) {
		// Safety and navigation must remain available while ordinary work runs.
		// They own neither the ordinary lane nor its cancellation token.
		w.workers.start(ctx, &w.commandWG, func(ctx context.Context) {
			commandCtx, cancel := context.WithTimeout(ctx, commandTimeout)
			defer cancel()
			resp, err := w.handleCommand(commandCtx, cmd)
			w.postUI(ctx, func() { w.recordCommandResultInTurn(ctx, cmd, resp, err) })
		})
		return
	}
	if w.uiEvents != nil && w.directTerminalCommand(cmd) {
		// It has no time limit and does not hold up the ordinary lane.
		w.workers.start(ctx, &w.commandWG, func(ctx context.Context) {
			resp, err := w.handleCommand(ctx, cmd)
			_ = w.RefreshState(ctx)
			w.postUI(ctx, func() { w.recordCommandResultInTurn(ctx, cmd, resp, err) })
		})
		return
	}
	if w.uiEvents != nil {
		w.runCommandFunc(ctx, cmd, func(ctx context.Context) (string, error) { return w.handleCommand(ctx, cmd) })
		return
	}
	resp, err := w.handleCommand(ctx, cmd)
	answerOrder(ctx, cmd, resp, err)
	_ = w.RefreshState(ctx)
	w.recordCommandResultFrom(src, cmd, resp, err)
	w.renderFullView()
}

// runCommandFunc runs do on the ordinary command lane: it keeps a single
// command in flight at a time, binds its cancellation so Ctrl+C stops it,
// refreshes the state after it and records its result under label. runCommand
// uses it for a typed command; a Board key that runs a command calls it
// directly. A command that arrives while another runs waits in a bounded
// queue and runs, in order, when the lane frees (see queueCommand).
func (w *Workspace) runCommandFunc(ctx context.Context, label string, do func(context.Context) (string, error)) {
	if commandSeen != nil {
		commandSeen(label)
	}
	ctx = w.stampCommandSource(ctx)
	if boardManualCommand(label) {
		if manual, err := w.manualMode(ctx); err == nil && manual {
			// Task-scoped Manual commands have their own admission and
			// cancellation in the runtime. The normal lane cannot hold them
			// behind an unrelated review or discard an owner's second command.
			w.startBoardManualCommand(ctx, label, do)
			return
		}
	}
	if !w.commandBusy.CompareAndSwap(false, true) {
		w.queueCommand(ctx, label, do)
		return
	}
	w.startCommand(ctx, label, do)
}

func (w *Workspace) startBoardManualCommand(parent context.Context, label string, run func(context.Context) (string, error)) bool {
	src := commandSourceOf(parent)
	return w.workers.start(parent, &w.commandWG, func(ctx context.Context) {
		w.recordChatEvents(boardCommandStartEventFrom(src, w.redactedLabel(label)))
		resp, err := run(ctx)
		answerOrder(ctx, label, resp, err)
		_ = w.RefreshState(ctx)
		deliver, cancel := context.WithCancel(parent)
		defer cancel()
		w.postUI(w.workers.bind(deliver), func() { w.recordCommandResultFrom(src, label, resp, err) })
	})
}

// transientAnswerFor is how long a confirmation such as "Work mode set to
// manual." stays on the bottom line.
const transientAnswerFor = 6 * time.Second

// commandSeen, when set (tests), sees every command a key or the line runs.
var commandSeen func(cmd string)

// commandTimeout bounds an ordinary command on the lane. A Manual stage
// ignores it (ownerStop) and its result is still delivered after it.
var commandTimeout = 2 * time.Minute

// startCommand runs do on the lane the caller already holds (commandBusy is
// true). When it ends, the next queued command takes the lane; only when the
// queue is empty does the lane free and the Board's own queued work apply.
func (w *Workspace) startCommand(parent context.Context, label string, do func(context.Context) (string, error)) {
	src := commandSourceOf(parent)
	if src == commandSourceWeb && isWebTaskStart(label) {
		w.recordWebTaskStart(label)
	} else {
		w.recordChatEvents(boardCommandStartEventFrom(src, w.redactedLabel(label)))
	}
	commandCtx, cancel := w.commandContext(parent, commandTimeout)
	w.commandRunning.Store(&label)
	started := w.workers.start(commandCtx, &w.commandWG, func(ctx context.Context) {
		defer cancel()
		resp, err := do(ctx)
		// A Manual stage can outlive the lane's deadline (ownerStop). A
		// canceled command can also return an error after its context ends.
		// Deliver those results while the workspace is still open.
		deliver := ctx
		if (errors.Is(ctx.Err(), context.DeadlineExceeded) || (err != nil && ctx.Err() != nil)) && parent.Err() == nil {
			late, stopLate := context.WithCancel(parent)
			defer stopLate()
			deliver = w.workers.bind(late)
		}
		_ = w.RefreshState(deliver)
		if !w.postUI(deliver, func() {
			w.recordCommandResultInTurn(parent, label, resp, err)
			if next, ok := w.nextQueuedCommand(); ok {
				w.startCommand(next.ctx, next.label, next.do)
				return
			}
			// Work queued while this command ran applies now: the next task
			// move first (it takes the lane), then the Marshal switch, which
			// waits again if a move just started. parent, not ctx: the
			// command's own context ends as soon as its worker returns.
			w.drainTaskMoves(parent)
			queuedStopDrain(w, parent)
			w.applyQueuedMarshal(parent)
		}) {
			// The command's context ended (Ctrl+C, its deadline) before the
			// loop took its result. Commands queued behind it still run:
			// Ctrl+C has already cleared the queue it means to clear.
			w.releaseCommandLane()
		}
	})
	if !started {
		// The workspace is closing: nothing queued can run either.
		cancel()
		w.dropQueueAndFreeLane()
	}
}

// commandQueueLimit bounds the owner commands that may wait for the lane.
const commandQueueLimit = 8

// queuedCommand is one owner command waiting for the ordinary lane, with the
// context it was issued under.
type queuedCommand struct {
	ctx   context.Context
	label string
	do    func(context.Context) (string, error)
}

// queueCommand keeps an owner command that arrived while another runs, so it
// runs after it instead of being dropped (a /marshal approve-task typed
// while /marshal use-plan was finishing used to vanish). Never two at once:
// the lane passes from one command to the next under commandQueueMu.
func (w *Workspace) queueCommand(ctx context.Context, label string, do func(context.Context) (string, error)) {
	refuse := func(why string) {
		orderOf(ctx).answer(why, true)
		w.recordBoardCommandFailure(why)
	}
	w.commandQueueMu.Lock()
	if w.commandBusy.CompareAndSwap(false, true) {
		// The lane freed between the caller's check and this lock.
		w.commandQueueMu.Unlock()
		w.startCommand(ctx, label, do)
		return
	}
	if running := w.commandRunning.Load(); running != nil && *running == label && strings.HasPrefix(label, "/marshal ") {
		// A Marshal stage pressed again while it runs (two /marshal tasks)
		// would only race its own result; the first one's answer comes.
		w.commandQueueMu.Unlock()
		refuse(fmt.Sprintf("%s is already running; its result will show here.", w.redactedLabel(label)))
		return
	}
	if n := len(w.commandQueue); n > 0 && w.commandQueue[n-1].label == label {
		// A repeated key or line (Enter pressed again on a retry) is
		// already waiting; running it twice would only repeat it.
		w.commandQueueMu.Unlock()
		refuse(fmt.Sprintf("%s is already queued.", w.redactedLabel(label)))
		return
	}
	if len(w.commandQueue) >= commandQueueLimit {
		w.commandQueueMu.Unlock()
		refuse(fmt.Sprintf("%s was not run: %d commands are already waiting. Wait for them, or press Ctrl+C to cancel the running command and clear the queue.", w.redactedLabel(label), commandQueueLimit))
		return
	}
	w.commandQueue = append(w.commandQueue, queuedCommand{ctx: ctx, label: label, do: do})
	waiting := len(w.commandQueue)
	w.commandQueueMu.Unlock()
	ahead := "the running command finishes"
	if waiting > 1 {
		ahead = fmt.Sprintf("the running command and %d queued before it finish", waiting-1)
	}
	w.RecordActivity(fmt.Sprintf("Queued %s; it runs when %s. Ctrl+C cancels and clears the queue.", w.redactedLabel(label), ahead))
}

// nextQueuedCommand takes the next waiting command, keeping the lane busy
// for it; with none waiting it frees the lane.
func (w *Workspace) nextQueuedCommand() (queuedCommand, bool) {
	w.commandQueueMu.Lock()
	defer w.commandQueueMu.Unlock()
	for len(w.commandQueue) > 0 {
		next := w.commandQueue[0]
		w.commandQueue[0] = queuedCommand{}
		w.commandQueue = w.commandQueue[1:]
		if next.ctx.Err() == nil {
			return next, true
		}
	}
	w.commandQueue = nil
	w.commandBusy.Store(false)
	return queuedCommand{}, false
}

// clearCommandQueue drops every waiting command and reports how many.
func (w *Workspace) clearCommandQueue() int {
	w.commandQueueMu.Lock()
	defer w.commandQueueMu.Unlock()
	n := len(w.commandQueue)
	w.commandQueue = nil
	return n
}

// dropQueueAndFreeLane drops every waiting command and frees the lane, in
// one step so no command can queue in between and be stranded.
func (w *Workspace) dropQueueAndFreeLane() {
	w.commandQueueMu.Lock()
	defer w.commandQueueMu.Unlock()
	w.commandQueue = nil
	w.commandBusy.Store(false)
}

// releaseCommandLane ends a command that held the lane outside startCommand
// (the Board's stop action): a queued command takes the lane, or it frees.
func (w *Workspace) releaseCommandLane() {
	if next, ok := w.nextQueuedCommand(); ok {
		w.startCommand(next.ctx, next.label, next.do)
	}
}

func (w *Workspace) redactedLabel(label string) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return RedactContent(label, w.state.KnownSecrets)
}

func (w *Workspace) recordCommandResult(cmd, resp string, err error) {
	w.recordCommandResultFrom(commandSourceBoard, cmd, resp, err)
}

// recordCommandResultFrom records the result of a command given at from (a
// commandSource).
func (w *Workspace) recordCommandResultFrom(from, cmd, resp string, err error) {
	w.recordCommandResultAt(from, cmd, resp, err, nil)
}

// recordCommandResultInTurn records the result of the command of ctx. Commands
// can run side by side, so an answer that only shows something and comes after
// the answer to a later command does not cover it. Orders and failures always
// show.
func (w *Workspace) recordCommandResultInTurn(ctx context.Context, cmd, resp string, err error) {
	answerOrder(ctx, cmd, resp, err)
	turn, _ := ctx.Value(commandTurnKey{}).(uint64)
	if turn != 0 && turn < w.answeredTurn && err == nil && oneOf(strings.ToLower(strings.TrimSpace(cmd)), "/help", "/status", "/models") {
		return
	}
	w.answeredTurn = max(w.answeredTurn, turn)
	w.recordCommandResultFrom(commandSourceOf(ctx), cmd, resp, err)
}

func (w *Workspace) recordCommandResultAt(from, cmd, resp string, err error, expected *uint64) {
	// Every line of the answer names where the command was really given.
	// Remove credentials before any surface wraps or clips an answer.
	// The answer box draws plain text, so a command's own colours come off.
	resp = redaction.RedactBoardLinks(StripANSI(resp))
	resp = textForSource(from, resp)
	privateLink := isWebLinkReply(resp)
	w.mu.Lock()
	if expected != nil && w.outputSeq.Load() != *expected {
		// The launch completed after a newer answer. Discard both halves.
		s := w.webBoard()
		s.mu.Lock()
		delete(s.pendingLinks, resp)
		s.mu.Unlock()
		w.mu.Unlock()
		return
	}
	w.outputSeq.Add(1)
	w.state.LastOutput = resp
	w.state.LastOutputIsError = err != nil
	if err != nil {
		reason := plainCommandError(cmd, err)
		if from != commandSourceChat && !errors.Is(err, errOnlyHere) {
			w.setCommandFailureLocked(textForSource(from, reason))
		}
		if !privateLink {
			w.state.LastOutput = RedactContent(reason, w.state.KnownSecrets)
			if strings.TrimSpace(resp) != "" {
				w.state.LastOutput = resp + "\n" + w.state.LastOutput
			}
		}
	} else if strings.TrimSpace(resp) == "" {
		w.state.LastOutput = w.emptyCommandAnswer(cmd)
	}
	if !privateLink {
		w.state.LastOutput = ownerWords(textForSource(from, hideMarshalProtocol(w.state.LastOutput)))
	}
	if cmd != "/help all" {
		w.state.LastOutput = activityTail(w.state.LastOutput)
	}
	if !privateLink {
		w.state.LastOutput = w.keepPlannerSaidLocked(cmd, w.state.LastOutput)
	}
	w.answer, w.answerIsError = w.state.LastOutput, w.state.LastOutputIsError
	w.bindAnswerLink(w.answer)
	if receipt, ok := marshal.RefusalOf(err); ok {
		cp := receipt.Clone()
		w.lastRefusal = &cp
	} else {
		w.lastRefusal = nil
	}
	w.state.LastCommand = RedactContent(cmd, w.state.KnownSecrets)
	chatEvent := textForSource(from, RedactContent(boardCommandEventFrom(from, cmd, resp, err), w.state.KnownSecrets))
	w.lastCommandError = ""
	if err != nil {
		w.lastCommandError = w.state.LastOutput
	}
	w.scrollOffset = 0
	if cmd == "/help all" && err == nil {
		// Request the top of the reference. The paint uses the actual
		// viewport, including any vitals, composer and popup rows.
		w.scrollOffset = strings.Count(w.state.LastOutput, "\n") + 2
	}
	transient := ""
	if err == nil && leavesByItself(resp) {
		// A confirmation, not a state: it leaves the bottom line by itself.
		transient = w.answer
	}
	w.mu.Unlock()
	if transient != "" {
		time.AfterFunc(transientAnswerFor, func() { w.clearAnswerIf(transient) })
	}
	if from == commandSourceChat && privateLink {
		w.chatNote(chat.Note, resp)
	}
	w.recordChatFeed(feedLine{Text: chatEvent, Reported: err != nil || strings.TrimSpace(resp) != ""})
	if err != nil {
		if from != commandSourceChat {
			w.addNote(redaction.Private(chatEvent), true)
		}
		w.logTUIError(cmd, err)
		w.noteMarshalStartCause(err)
	}
}

// SuspendTerminal temporarily leaves raw terminal mode and alternate screen,
// allowing a child interactive process to run with the actual terminal attached.
// When the returned resume function is called, raw terminal mode and alternate screen
// are restored and the workspace is redrawn.
func (w *Workspace) SuspendTerminal() func() {
	if w.terminal == nil || !w.terminal.IsTerminal() {
		return func() {}
	}
	w.terminal.DisableMouse()
	w.terminal.DisableBracketedPaste()
	w.terminal.ShowCursor()
	w.terminal.LeaveAltScreen()
	_ = w.terminal.Restore()

	return func() {
		_ = w.terminal.MakeRaw()
		w.terminal.EnterAltScreen()
		w.terminal.EnableBracketedPaste()
		w.mouseOn = false
		w.syncMouseMode()
		if w.screen != nil {
			w.screen.Reset()
		}
		w.renderFullView()
	}
}

// handleTab opens or advances the completion popup.
// syncMouseMode holds mouse reporting only while the navigation view or the
// Board is on screen.
//
// Mouse tracking makes the terminal report button presses instead of running
// its own selection, so holding it open on the composer takes drag-select and
// copy away from the operator on a surface that never reads a mouse event.
// Navigation and the Board are the consumers, so they are the only places
// the mode is on.
func (w *Workspace) syncMouseMode() {
	if w.terminal == nil || !w.terminal.IsTerminal() {
		return
	}
	want := w.boardMouseWanted()
	if want == w.mouseOn {
		return
	}
	if want {
		w.terminal.EnableMouse()
	} else {
		w.terminal.DisableMouse()
	}
	w.mouseOn = want
}

// completionTrigger reports whether a word is one the live menu should open on.
//
// Only the explicit prefixes qualify. Opening on every bare word would take the
// arrow keys away from history for someone who is typing prose, not a command.
// completionTrigger reports whether what is being typed asks for the menu.
//
// A sigil asks for it outright. So does an argument of a slash command, which
// the word alone cannot tell you: after "/memory " the word is empty, and
// judging by the word closed the menu exactly where the operator had most
// reason to expect it. The line is consulted too, so completing a command's
// argument opens the same menu as completing the command.
func completionTrigger(line, word string) bool {
	if strings.HasPrefix(word, "/") || strings.HasPrefix(word, "@") || strings.HasPrefix(word, "#") {
		return true
	}
	return strings.HasPrefix(strings.TrimLeft(line, " \t"), "/")
}

// refreshCompletion recomputes the menu from what the composer currently holds.
//
// It never writes to the buffer. The operator is mid-word, and a menu that
// rewrote the line underneath them would fight their typing.
func (w *Workspace) refreshCompletion() {
	if w.completer == nil || w.composer == nil {
		return
	}
	if w.uiEvents == nil {
		qualifyProviderCompletions(context.Background(), &w.completer.ctx, w.terminal != nil && w.terminal.IsTerminal())
	} else {
		if !w.completionSkillsReady {
			w.completer.ctx.InstallableSkills = func() []string { return nil }
			w.completionSkillsReady = true
		}
		w.qualifyCompletionInBackground()
	}

	if text := w.composer.Text(); text != w.completionText {
		w.completionSelected = false
		w.completionCycled = false
		w.completionText = text
	}
	w.completer.ctx.Subcommands["/marshal"] = marshalSubcommands
	delete(w.completer.ctx.Subcommands, "/marshal tasks")
	if strings.HasPrefix(w.composer.Text(), "/marshal") && w.manualPlanningVisible() {
		commands := append(slices.Clone(marshalSubcommands), "plan", "tasks", "build", "review", "merge", "check")
		if marshal.ManualSafeguardsOptional {
			commands = append(commands, "accept-unreviewed")
		}
		w.completer.ctx.Subcommands["/marshal"] = commands
		w.completer.ctx.Subcommands["/marshal tasks"] = []string{"import"}
	}

	w.completionActions = nil
	if titles := w.lineActions(); len(titles) > 0 {
		if !w.completionOpen || w.completionIndex >= len(titles) {
			w.completionIndex, w.completionFirst = 0, 0
		}
		w.completions, w.completionOpen = titles, true
		return
	}
	word, matches := w.completer.Suggest(w.composer.Text(), w.composer.CursorPos())
	if word == w.composer.Text() {
		matches = append(matches, slices.Sorted(maps.Keys(w.boardProviderCommands(word)))...)
	}
	matches = append(matches, w.lineFileMatches(word)...)
	if len(matches) == 0 || !completionTrigger(w.composer.Text(), word) {
		w.closeCompletion()
		return
	}
	// A menu offering exactly what has already been typed has nothing left to
	// complete, and leaving it open would take Enter away from submitting the
	// command the operator just finished writing.
	if len(matches) == 1 && (matches[0] == word || strings.HasPrefix(word, "/") && strings.EqualFold(matches[0], word)) {
		w.closeCompletion()
		return
	}
	// Keep the highlight on the same candidate across a keystroke where it
	// survived the narrowing, so typing another letter does not silently move
	// the selection to something else.
	selected := ""
	if w.completionOpen && w.completionIndex < len(w.completions) {
		selected = w.completions[w.completionIndex]
	}
	w.completions = matches
	w.completionIndex, w.completionFirst = 0, 0
	for i, m := range matches {
		if m == selected {
			w.completionIndex = i
			break
		}
	}
	w.completionOpen = true
}

// Provider qualification can stat binaries and run their --version command.
// Keep one bounded probe off the input loop, retaining the current menu until
// its replacement arrives. No probe runs merely because the workspace is idle.
func (w *Workspace) qualifyCompletionInBackground() {
	if time.Since(w.completionProbeTime) < 2*time.Second || !w.completionProbeBusy.CompareAndSwap(false, true) {
		return
	}
	w.completionProbeTime = time.Now()
	completion := w.completer.ctx
	completion.Subcommands = maps.Clone(completion.Subcommands)
	completion.Descriptions = maps.Clone(completion.Descriptions)
	terminal := w.terminal != nil && w.terminal.IsTerminal()
	w.workers.start(context.Background(), &w.commandWG, func(ctx context.Context) {
		defer w.completionProbeBusy.Store(false)
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		qualifyProviderCompletions(ctx, &completion, terminal)
		skills := w.readInstallableSkills()
		publishCtx, publishCancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer publishCancel()
		w.postUI(publishCtx, func() {
			w.completer.ctx.Commands = completion.Commands
			w.mu.Lock()
			w.commandNames = append([]string(nil), completion.Commands...)
			w.mu.Unlock()
			w.completer.ctx.Subcommands = completion.Subcommands
			w.completer.ctx.Descriptions = completion.Descriptions
			w.completer.ctx.InstallableSkills = func() []string { return skills }
			w.completionProbeTime = time.Now()
			w.refreshCompletion()
		})
	})
}

// moveCompletion moves the highlight only. The buffer is written on accept.
func (w *Workspace) moveCompletion(delta int) {
	if len(w.completions) == 0 {
		return
	}
	w.completionSelected = true
	w.completionIndex = (w.completionIndex + delta + len(w.completions)) % len(w.completions)
}

func (w *Workspace) completionShouldSubmit() bool {
	if w.completionSelected {
		return false
	}
	word := w.completingWord()
	if word == "" {
		return true
	}
	// The legacy /task command is still callable even when the menu only
	// offers /task-model.
	if strings.EqualFold(strings.TrimSpace(w.composer.Text()), "/task") {
		return true
	}
	// A command already typed out in full runs on the first Enter.
	for _, c := range w.completions {
		if strings.EqualFold(strings.TrimSpace(c), word) {
			return true
		}
	}
	// A command that only resembles the word is offered, but Enter does not put
	// it in the word's place.
	return strings.HasPrefix(word, "/") && !slices.ContainsFunc(w.completions, func(c string) bool {
		return strings.HasPrefix(strings.ToLower(c), strings.ToLower(word))
	})
}

// completingWord returns the word the cursor sits in, which is what a
// completion would replace. Empty means nothing is being completed.
func (w *Workspace) completingWord() string {
	runes := []rune(w.composer.Text())
	cursor := w.composer.CursorPos()
	if cursor > len(runes) {
		cursor = len(runes)
	}
	start := cursor
	for start > 0 && !isWordSeparator(runes[start-1]) {
		start--
	}
	return string(runes[start:cursor])
}

// cycleCompletion steps to the next candidate and shows it in the draft.
//
// This is what Tab does with a menu open, because it is what Tab does in a
// shell: each press puts the next candidate on the line and leaves the menu up,
// so the operator reads the real thing rather than a highlight and keeps
// pressing until it is the one they meant. Tab used to take the first candidate
// and close, which answers a question the operator had not finished asking.
//
// One candidate is not a cycle: there is nothing to step through, so it is
// simply completed.
func (w *Workspace) cycleCompletion(delta int) {
	if len(w.completions) == 0 {
		return
	}
	if w.completionActions != nil {
		w.moveCompletion(delta)
		return
	}
	if len(w.completions) == 1 {
		w.acceptCompletion()
		return
	}
	// The first Tab takes the candidate already highlighted rather than the one
	// after it. Moving first would skip the head of the list, which is the one
	// the menu was pointing at and the one the operator was looking at.
	if w.completionCycled {
		w.moveCompletion(delta)
	}
	w.completionSelected = true
	w.completionCycled = true
	w.writeCompletion(w.completions[w.completionIndex], false)
}

// acceptCompletion writes the highlighted candidate over the word at the cursor
// and closes the menu.
func (w *Workspace) acceptCompletion() {
	if len(w.completions) == 0 || w.completionIndex >= len(w.completions) {
		w.closeCompletion()
		return
	}
	w.writeCompletion(w.completions[w.completionIndex], true)
	w.closeCompletion()
}

// writeCompletion puts a candidate over the word at the cursor.
//
// A settled candidate is followed by a space, because the next thing typed is
// an argument rather than more of the name. One being cycled through is not:
// the trailing space would end the word and the following Tab would complete
// the next level instead of the rest of this one.
func (w *Workspace) writeCompletion(candidate string, settled bool) {
	runes := []rune(w.composer.Text())
	cursor := w.composer.CursorPos()
	if cursor > len(runes) {
		cursor = len(runes)
	}
	wordStart := cursor
	for wordStart > 0 && !isWordSeparator(runes[wordStart-1]) {
		wordStart--
	}

	if settled {
		candidate += " "
	}
	replacement := []rune(candidate)
	updated := append(append(append([]rune{}, runes[:wordStart]...), replacement...), runes[cursor:]...)
	w.composer.SetText(string(updated))
	w.composer.cursor = wordStart + len(replacement)
	w.completionText = w.composer.Text()
}

func (w *Workspace) closeCompletion() {
	w.completionOpen = false
	w.completionActions = nil
	w.completionSelected = false
	w.completionText = ""
	w.completions = nil
	w.completionIndex, w.completionFirst = 0, 0
	w.completionCycled = false
	w.completer.Reset()
}

// renderFullView repaints the whole workspace frame in place.
//
// Both this and renderComposer route through the same screen model, so a
// keystroke and a state change produce the same single frame. Nothing is ever
// appended to the terminal: the screen writes only rows that changed and
// addresses each one absolutely.

// setOutput records a workspace response for the next frame, the same way a
// command result is recorded, so it cannot scroll the screen or leave chrome
// behind in scrollback.
func (w *Workspace) setOutput(text string, isError bool) {
	w.publishBoardAnswer(text, isError, nil)
	w.renderFullView()
}

func (w *Workspace) setOutputWithRefusal(text string, isError bool, receipt marshal.RefusalReceipt) {
	cp := receipt.Sanitized()
	w.publishBoardAnswer(text, isError, &cp)
	w.renderFullView()
}

func (w *Workspace) publishBoardAnswer(text string, isError bool, refusal *marshal.RefusalReceipt) {
	w.publishAnswer(text, isError, refusal, true)
}

// publishAnswerHere is an answer for the person at this terminal alone: a
// failure in it is not the project's, so the other windows do not show it.
func (w *Workspace) publishAnswerHere(text string, isError bool) {
	w.publishAnswer(text, isError, nil, false)
}

func (w *Workspace) publishAnswer(text string, isError bool, refusal *marshal.RefusalReceipt, shared bool) {
	text = StripANSI(text)
	w.mu.Lock()
	w.outputSeq.Add(1)
	w.state.LastOutput = text
	w.state.LastOutputIsError = isError
	w.answer, w.answerIsError = text, isError
	w.bindAnswerLink(w.answer)
	w.lastRefusal = refusal
	failure := ""
	// The opener already recorded its failure. Keep the selectable answer out of Activity.
	if isError && !isWebLinkReply(text) || refusal != nil {
		failure = redaction.Private(RedactContent(text, w.state.KnownSecrets))
		if shared {
			w.setCommandFailureLocked(text)
			failure = w.commandFailure.text
		}
	}
	w.mu.Unlock()
	if failure != "" {
		w.addNote(failure, true)
	}
}

func (w *Workspace) lastOperationRefusal() (marshal.RefusalReceipt, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.lastRefusal == nil {
		return marshal.RefusalReceipt{}, false
	}
	return w.lastRefusal.Clone(), true
}

// AttachRuntime wires the canonical mutation authority into the workspace.
//
// Control submits every mutation through this runtime. Without it the Control
// screens still render, and every action refuses with the reason — which is
// the truthful behaviour for a workspace that cannot reach an authority.
func (w *Workspace) AttachRuntime(runtime *app.Runtime, identity projectid.ID) {
	defer w.refreshBoardSettings(context.Background())
	unlockWeb := w.lockWebSettingsTarget()
	defer unlockWeb()
	releaseMemoryReads := w.cmd.prepareOperatorMemoryRuntimeAttach()
	defer releaseMemoryReads()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.webAuthority++
	w.resetBoardSettingsLocked()
	w.runtime = runtime
	w.beatRuntime.Store(runtime)
	w.projectIdentity = identity
	if runtime != nil {
		w.store = runtime.Store()
	}
	if runtime != nil {
		runtime.SetEgressAlertSink(w.deliverEgressAlert)
		runtime.SetActivitySink(w.RecordActivity)
		runtime.SetPermissionSink(w.queuePermission)
		if runtime.IsLifecycleOwner() && !runtime.ExecutionHostActive() {
			runtime.SetWorkspaceRecoveryHooks(w.recoveryHooks())
			w.startRecoveryCoordinator(runtime)
		}
	}
}

// recoveryHooks are the trusted workspace composition SessionRecoveryService
// needs: Freeze serializes workspace/env/budget mutations, and Observe recomputes
// the exact project/root/worktree/constitution/policy/goal binding from live
// canonical state. Observe verifies source-process liveness before adoption.
func (w *Workspace) recoveryHooks() app.SessionRecoveryHooks {
	return app.SessionRecoveryHooks{
		Freeze: func(context.Context) (func(), error) {
			w.mu.Lock()
			return w.mu.Unlock, nil
		},
		Observe: func(ctx context.Context, rec model.SessionRecovery) (model.SessionRecoveryBinding, app.MemoryReconcileRequest, bool, error) {
			return w.observeRecovery(ctx, rec)
		},
	}
}

func (w *Workspace) observeRecovery(ctx context.Context, rec model.SessionRecovery) (model.SessionRecoveryBinding, app.MemoryReconcileRequest, bool, error) {
	if w.runtime == nil || w.store == nil {
		return model.SessionRecoveryBinding{}, app.MemoryReconcileRequest{}, false, model.ErrUnavailable
	}
	projectID := w.runtime.ProjectIdentity()
	root := w.runtime.ProjectRoot()
	binding := model.SessionRecoveryBinding{
		ProjectID:            projectID,
		ProjectRoot:          root,
		WorktreeDigest:       w.worktreeDigest(ctx, root),
		ConstitutionVersion:  constitution.Current.String(),
		PolicyDigest:         "none",
		BudgetEvidenceDigest: "none",
	}
	if policy, err := w.store.GetActivePolicy(ctx); err == nil {
		binding.PolicyID = string(policy.Policy.ID)
		binding.PolicyVersion = int64(policy.Policy.Version)
		binding.PolicyDigest = string(policy.Binding.Digest)
	}

	sourceSession := rec.SourceSessionID
	if sourceSession == "" {
		sourceSession = w.sessionID
	}

	if goal, err := w.store.GetActiveGoalContract(ctx, sourceSession); err == nil {
		binding.GoalID = goal.ID
		binding.GoalRevision = goal.Revision
		binding.OriginalIntentDigest = goal.RequestDigest
		binding.GoalBudgetDigest = model.SessionRecoveryDigest(goal.BudgetLimits)
	} else if rec.Binding.GoalID != "" {
		if goal, err := w.store.GetGoalContract(ctx, rec.Binding.GoalID, rec.Binding.GoalRevision); err == nil {
			binding.GoalID = goal.ID
			binding.GoalRevision = goal.Revision
			binding.OriginalIntentDigest = goal.RequestDigest
			binding.GoalBudgetDigest = model.SessionRecoveryDigest(goal.BudgetLimits)
		}
	}

	if rec.Binding.PlanID != "" {
		if p, err := w.store.GetPlan(ctx, rec.Binding.PlanID, rec.Binding.PlanVersion); err == nil {
			binding.PlanID = p.ID
			binding.PlanVersion = p.Version
			binding.PlanDigest = rec.Binding.PlanDigest
		}
	} else if p, err := w.store.GetActivePlan(ctx, projectid.ID(projectID)); err == nil {
		binding.PlanID = p.ID
		binding.PlanVersion = p.Version
		binding.PlanDigest = model.SessionRecoveryDigest(p)
	}

	if rec.Binding.RunID != "" {
		if r, err := w.store.GetMarshalRun(ctx, projectID, rec.Binding.RunID); err == nil {
			binding.RunID = rec.Binding.RunID
			binding.RunVersion = r.Revision
			binding.RunDigest = rec.Binding.RunDigest
		}
	}

	if budget, err := w.store.GetBudgetTracker(ctx, sourceSession, binding.GoalID, binding.GoalRevision); err == nil && budget != nil {
		binding.BudgetEvidenceDigest = model.SessionRecoveryDigest(budget)
	} else if rec.Binding.BudgetEvidenceDigest != "" {
		binding.BudgetEvidenceDigest = rec.Binding.BudgetEvidenceDigest
	} else {
		binding.BudgetEvidenceDigest = "none"
	}

	stopped := app.VerifySourceProcessStopped(root, sourceSession, w.sessionID)
	return binding, app.MemoryReconcileRequest{ProjectID: projectID}, stopped, nil
}

func (w *Workspace) startRecoveryCoordinator(runtime *app.Runtime) {
	root := runtime.ProjectRoot()
	sessionID := w.sessionID
	app.RecordSessionLiveness(root, sessionID)

	w.startBackground(context.Background(), func(ctx context.Context) {
		defer func() {
			app.ClearSessionLiveness(root, sessionID)
		}()

		// Open local control only when the recovery binding may have changed.
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		var (
			changes        app.RecoveryWatch
			lastRecovery   model.SessionRecovery
			lastGeneration int64
			lastDigest     string
			lastBinding    model.SessionRecoveryBinding
			headLoaded     bool
			failedBinding  model.SessionRecoveryBinding
			retryAt        time.Time
		)

		for {
			select {
			case <-ctx.Done():
				if lastRecovery.ID != "" && lastRecovery.State == "recoverable" {
					closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					local, err := runtime.OpenLocalControl(closeCtx)
					if err == nil {
						opCtx := local.Context(closeCtx)
						service := runtime.WorkspaceRecovery(w.recoveryHooks())
						e := app.CommandEnvelope{
							ProjectID:       runtime.ProjectIdentity(),
							SessionID:       sessionID,
							TargetID:        lastRecovery.ID,
							ExpectedVersion: lastRecovery.Generation,
							IdempotencyKey:  fmt.Sprintf("close-%s-gen%d", sessionID, lastRecovery.Generation+1),
						}
						_, _ = service.Close(opCtx, e, lastRecovery.Digest)
					}
					cancel()
				}
				return
			case <-ticker.C:
				if !changes.Due(ctx, runtime, sessionID, retryAt) {
					continue
				}
				checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				local, err := runtime.OpenLocalControl(checkCtx)
				if err != nil {
					cancel()
					continue
				}
				opCtx := local.Context(checkCtx)
				binding, _, _, err := w.observeRecovery(opCtx, model.SessionRecovery{SourceSessionID: sessionID})
				if err != nil || binding.GoalID == "" {
					cancel()
					continue
				}
				if binding == lastBinding && lastRecovery.ID != "" {
					cancel()
					continue
				}

				// A refused checkpoint is not retried for the same binding until
				// the backoff passes; a changed binding is tried at once.
				if binding == failedBinding && time.Now().Before(retryAt) {
					cancel()
					continue
				}

				service := runtime.WorkspaceRecovery(w.recoveryHooks())
				targetID := fmt.Sprintf("recovery-%s", sessionID)
				// A restarted workspace keeps its session ID. Continue from the
				// stored head, or the first checkpoint replays an idempotency key
				// that already binds an earlier process's checkpoint.
				if !headLoaded {
					head, err := service.Get(opCtx, targetID, 0)
					if err == nil && head.SourceSessionID == sessionID {
						lastGeneration, lastDigest = head.Generation, head.Digest
						headLoaded = true
					} else if errors.Is(err, model.ErrNotFound) {
						headLoaded = true
					}
				}
				e := app.CommandEnvelope{
					ProjectID:       runtime.ProjectIdentity(),
					SessionID:       sessionID,
					TargetID:        targetID,
					ExpectedVersion: lastGeneration,
					IdempotencyKey:  fmt.Sprintf("checkpoint-%s-gen%d", sessionID, lastGeneration+1),
				}
				rec, err := service.Checkpoint(opCtx, e, binding, nil, lastDigest)
				if err == nil {
					lastRecovery = rec
					lastGeneration = rec.Generation
					lastDigest = rec.Digest
					lastBinding = binding
					failedBinding = model.SessionRecoveryBinding{}
				} else {
					failedBinding, retryAt = binding, time.Now().Add(30*time.Second)
					headLoaded = false
				}
				cancel()
			}
		}
	})
}

func (w *Workspace) worktreeDigest(ctx context.Context, root string) string {
	if cmd, err := hostgit.Command(ctx, root, "rev-parse", "HEAD"); err == nil {
		var out strings.Builder
		cmd.WaitDelay = 100 * time.Millisecond
		cmd.Stdout = &out
		if err := cmd.Run(); err == nil {
			if trimmed := strings.TrimSpace(out.String()); trimmed != "" {
				return trimmed
			}
		}
	}
	return model.SessionRecoveryDigest(root)
}

// AttachControlSource wires an explicit ControlSource into the workspace,
// primarily for tests and standalone control plane scenarios.
func (w *Workspace) AttachControlSource(source *ControlSource) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.controlOverride = source
}

// controlSource builds the Control authority from the workspace's handles.
func (w *Workspace) controlSource() *ControlSource {
	w.mu.RLock()
	if w.controlOverride != nil {
		source := w.controlOverride
		w.mu.RUnlock()
		return source
	}
	runtime, identity := w.runtime, w.projectIdentity
	session, project := w.sessionID, w.projectID
	store := w.store
	w.mu.RUnlock()

	if runtime == nil {
		// No authority is reachable. Returning nil here would make Control
		// render nothing; returning a source with no authority makes every
		// action refuse with the reason, which is what the user needs to see.
		return &ControlSource{SessionID: session, ProjectID: project, ApproverID: session}
	}
	controlCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	localControl, localControlErr := runtime.OpenLocalControl(controlCtx)
	return &ControlSource{
		Authority: &runtimeControlAuthority{
			runtime:         runtime,
			mutationClient:  w.executionClient,
			store:           store,
			localControl:    localControl,
			localControlErr: localControlErr,
			sessionID:       session,
			projectID:       identity,
			// Keep the session label in the workspace.
			setMode: func(mode string) error {
				w.mu.Lock()
				defer w.mu.Unlock()
				w.mode = mode
				w.state.SessionMode = strings.ToUpper(mode)
				return nil
			},
			mode: func() string {
				w.mu.RLock()
				defer w.mu.RUnlock()
				return w.mode
			},
			requestExit: func() error {
				w.mu.Lock()
				defer w.mu.Unlock()
				w.exitRequested = true
				return nil
			},
			exitRequested: func() bool {
				w.mu.RLock()
				defer w.mu.RUnlock()
				return w.exitRequested
			},
			replaceRuntime: func(reopened *app.Runtime) {
				unlockWeb := w.lockWebSettingsTarget()
				defer unlockWeb()
				w.mu.Lock()
				defer w.mu.Unlock()
				w.webAuthority++
				w.resetBoardSettingsLocked()
				w.runtime = reopened
				w.beatRuntime.Store(reopened)
				reopened.SetEgressAlertSink(w.deliverEgressAlert)
				reopened.SetActivitySink(w.RecordActivity)
				reopened.SetPermissionSink(w.queuePermission)
				w.store = reopened.Store()
			},
		},
		SessionID: session,
		ProjectID: string(identity),
		// The approver is the session acting. The backend records who decided;
		// nothing here judges whether that is self-approval.
		ApproverID: session,
	}
}

func (w *Workspace) renderFullView() {
	w.showPlannerSaid()
	w.paint()
}

// renderComposer repaints after an input edit. It is the same frame paint; the
// screen diff means only the composer row actually reaches the terminal, so
// typing stays cheap while remaining correct.
func (w *Workspace) renderComposer() {
	w.paint()
}

func (w *Workspace) paint() {
	if w.screen == nil {
		return
	}
	cols, rows := w.terminal.Size()
	w.screen.clock = headerClock{}
	w.screen.vitals = ""
	lines, cursorRow, cursorCol := w.frameLines(cols, rows)
	// The Board comes and goes with a run, so the mouse follows the
	// screen that is painted rather than the key that changed it.
	w.syncMouseMode()
	if len(lines) > 0 && rows >= 2 {
		w.mu.RLock()
		th := w.theme
		w.mu.RUnlock()
		if lines[0] == w.vitalsRow(th, cols) {
			w.screen.vitals = lines[0]
		}
	}
	w.screen.Render(lines, cols, rows, cursorRow, cursorCol)
}

// The home screen may have a header in row one instead of vitals.
// Refresh the row only if it was present at the last full paint.
func (w *Workspace) refreshVitalsRow() {
	s := w.screen
	if s.vitals == "" || len(s.prev) == 0 || s.prev[0] != s.vitals {
		return
	}
	w.mu.RLock()
	th := w.theme
	w.mu.RUnlock()
	next := slices.Clone(s.prev)
	next[0] = w.vitalsRow(th, s.cols)
	s.vitals = next[0]
	s.Render(next, s.cols, s.rows, s.cursorRow, s.cursorCol)
}

// frameLinesFull composes the frame paint draws in cols, with its cursor.
// It reads no terminal, so a test sees exactly the frame the screen would
// get. frameLines wraps it to dock the native chat.
func (w *Workspace) frameLinesFull(cols, rows int) ([]string, int, int) {
	return w.frameLinesVitals(cols, rows, false)
}

// frameLinesVitals is frameLinesFull; outside says the vitals row is painted
// elsewhere, so no screen paints its own.
func (w *Workspace) frameLinesVitals(cols, rows int, outside bool) ([]string, int, int) {
	w.mu.RLock()
	state := w.state
	th := w.theme
	workDir := w.workDir
	classic := w.boardClassic
	home := w.homeBoard
	w.mu.RUnlock()

	if c := w.consoleMount; c != nil {
		if w.palette.consoleStatus != c {
			w.mountConsole(nil)
		} else if classic || w.diffViewer.IsOpen() || !w.onBoardHome() || w.launchBlocked() || w.pickerOpen() || w.openingAnimating() {
			c.closePanels()
			c.closeFirstUse()
			c.blurAttention()
		}
	}

	// The diff viewer and palette own the screen while open. The vitals row
	// stays on top of the diff viewer too.
	if w.diffViewer.IsOpen() {
		inner, vitals := rows, ""
		if rows >= 2 && !outside {
			vitals = w.vitalsRow(th, cols)
			inner = rows - 1
		}
		height := inner - 1
		status := w.taskDiff.StatusLine(cols)
		if status != "" {
			height--
		}
		lines := w.diffViewer.Render(cols, height)
		if status != "" {
			lines = append(lines, status)
		}
		for len(lines) < inner {
			lines = append(lines, "")
		}
		if vitals != "" {
			lines = append([]string{vitals}, lines...)
		}
		w.boardHits.set(diffHits(lines))
		return lines, rows, 1
	}

	var popup []string
	if w.consoleListOpen() {
		// The Console draws its own Functions and Keys.
	} else if w.palette.IsOpen() {
		popup = w.palette.Render(cols, rows)
	} else if w.completionOpen && len(w.completions) > 0 {
		// Hovering within the current window must leave the rows in place.
		if w.completionIndex < w.completionFirst || w.completionIndex >= w.completionFirst+maxPopupRows {
			w.completionFirst = max(0, w.completionIndex-maxPopupRows+1)
		}
		popup = completionWindow(w.completions, w.completionIndex, w.completionFirst, th, cols, w.completionDescriptions())
	}

	// The Board is the screen, a run or not, unless /view classic chose
	// the classic screen: with no run it shows the first-use card.
	if (state.Marshal != nil || home) && !classic {
		return w.boardFrameVitals(state, th, popup, cols, rows, outside)
	}

	// The classic screen also carries the vitals row on top.
	inner, vitals := rows, ""
	if rows >= 2 && !outside {
		vitals = w.vitalsRow(th, cols)
		inner = rows - 1
	}
	frame := BuildFrame(state, th, workDir, w.composer, popup, cols, inner)
	if w.interruptArmed {
		frame.Status = PadCell(th.Colorize(th.Warning, " Press Ctrl+C again to exit, or /quit. Durable session data is preserved."), cols)
	}
	// The open quit question sits in the footer here as on the Board
	// (board_live.go): /quit on the classic screen opened it unseen, and
	// the next Enter left.
	if kind, hold := w.quitAsking(); kind != quitAskNone {
		ask := " " + quitAskStatus(kind, hold)
		if th != nil {
			ask = th.Colorize(th.Warning, ask)
		}
		frame.Status = PadCell(ask, cols)
	}
	if state.LastCommand == "/help all" {
		bodyHeight, _ := frame.bodyViewport(inner)
		w.scrollOffset = min(w.scrollOffset, max(0, len(frame.Body)-bodyHeight))
	}
	frame.ScrollOffset = w.scrollOffset
	frame.UnreadCount = w.unreadNew
	lines, cursorRow := frame.Lines(cols, inner)
	if vitals != "" {
		lines = append([]string{vitals}, lines...)
		cursorRow++
	}
	return lines, cursorRow, frame.CursorCol
}

// vitalsRow is the vitals row for a screen that is not the Board.
func (w *Workspace) vitalsRow(th *Theme, cols int) string {
	w.mu.RLock()
	state := w.state
	w.mu.RUnlock()
	v := boardVisual{theme: th, now: time.Now()}
	w.fillVitals(&v, state)
	v.board = w.boardWithLiveReviews(w.workFlowPanel(state))
	return v.render(layout.Pane{ID: layout.Vitals, Rect: layout.Rect{W: cols, H: 1}})[0]
}

// printBatchFrame writes the workspace once for a non-interactive stream.
//
// It composes the same header, body and statusline the interactive path paints,
// so piping commands into the TUI shows the same information rather than a
// second, divergent layout.
func (w *Workspace) printBatchFrame(out io.Writer) {
	w.mu.RLock()
	state := w.state
	th := w.theme
	workDir := w.workDir
	w.mu.RUnlock()

	const cols = 100
	w.promptMu.Lock()
	frame := BuildFrame(state, th, workDir, w.composer, nil, cols, 40)
	w.promptMu.Unlock()

	for _, line := range frame.Header {
		fmt.Fprintln(out, strings.TrimRight(line, " "))
	}
	for _, line := range frame.Body {
		fmt.Fprintln(out, strings.TrimRight(line, " "))
	}
	fmt.Fprintln(out, strings.Repeat("─", cols))
	fmt.Fprintln(out, strings.TrimRight(frame.Status, " "))
}

func (w *Workspace) runLineScanner(ctx context.Context, in io.Reader, out io.Writer) error {
	// The headless path starts the launch check too, so the Marshal chat is
	// never started without the project having passed the doctor.
	w.startBackground(ctx, w.runLaunchCheck)

	// Non-interactive fallback: stdin is a pipe or file, so there is no screen
	// to address. Output is sequential by necessity, but it renders the same
	// frame content as the interactive path so both agree on what is shown.
	w.printBatchFrame(out)

	scanner := bufio.NewScanner(in)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if line == "/quit" || line == "/exit" {
			if w.quitWouldStopWork() {
				fmt.Fprintln(out, leaveAfterRunning(w.runningManualSteps()))
				continue
			}
			fmt.Fprintln(out, "Leaving the terminal.")
			return nil
		}

		response, err := w.cmd.Handle(ctx, line)
		if response != "" {
			fmt.Fprintln(out, response)
		}
		if err != nil {
			fmt.Fprintln(out, plainCommandError(line, err))
			w.logTUIError(line, err)
			w.noteMarshalStartCause(err)
		}

		if w.commandExitRequested() {
			return nil
		}
		_ = w.RefreshState(ctx)
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		return err
	}
	return nil
}

// postUI transfers widget changes to the input loop. Headless callers remain synchronous.
func (w *Workspace) postUI(ctx context.Context, fn func()) bool {
	if w.uiEvents == nil {
		fn()
		return true
	}
	select {
	case w.uiEvents <- fn:
		return true
	case <-ctx.Done():
		return false
	}
}

func (w *Workspace) requestRepaint() {
	w.boardRevision.Add(1)
	if w.repaint == nil {
		return
	}
	select {
	case w.repaint <- struct{}{}:
	default:
	}
}

// commandContext is the context of the command that holds the lane;
// cancelCommandFor ends it.
func (w *Workspace) commandContext(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	ctx, stop := context.WithCancelCause(parent)
	ctx, cancel := context.WithTimeout(ctx, limit)
	w.commandCancelMu.Lock()
	w.commandCancel = stop
	w.commandCancelMu.Unlock()
	return ctx, func() { cancel(); stop(nil) }
}

func (w *Workspace) cancelCommand() { w.cancelCommandFor(nil) }

// cancelCommandFor ends the running command and says why, nil for no reason.
func (w *Workspace) cancelCommandFor(cause error) {
	w.commandCancelMu.Lock()
	defer w.commandCancelMu.Unlock()
	if w.commandCancel != nil {
		w.commandCancel(cause)
	}
}

// directTerminalCommand reports a command that opens a conversation of the
// owner's own or lends this terminal to a program of the provider.
func (w *Workspace) directTerminalCommand(line string) bool {
	if w.terminal == nil || !w.terminal.IsTerminal() {
		return false
	}
	parts := strings.Fields(line)
	if len(parts) == 0 {
		return false
	}
	root := strings.ToLower(parts[0])
	switch root {
	case "/resume":
		return len(parts) > 1 && !strings.HasPrefix(parts[1], "run:") && !strings.EqualFold(parts[1], "all")
	case "/review":
		return len(parts) != 2 || !strings.HasPrefix(parts[1], "ver-")
	}
	if oneOf(root, "/fork", "/login", "/logout", "/mcp", "/plugin", "/plugins", "/features", "/search") {
		return true
	}
	if !oneOf(root, "/codex", "/claude", "/opencode", "/agy", "/antigravity") {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	sub := strings.ToLower(parts[1])
	if root == "/codex" && sub == "doctor" && len(parts) == 2 {
		return false
	}
	if strings.HasPrefix(sub, "\"") || strings.HasPrefix(sub, "'") {
		return true
	}
	return !oneOf(sub, "status", "info", "health", "help", "sessions", "runs", "history", "models", "model", "select", "skills", "skill", "diff", "apply", "exec", "dispatch") || oneOf(root, "/opencode", "/agy", "/antigravity") && sub == "models"
}

func (w *Workspace) readInstallableSkills() []string {
	source := w.controlSource()
	if source == nil {
		return nil
	}
	reader, ok := source.Authority.(interface {
		LocalCodexSkills() ([]codex.SkillInfo, error)
	})
	if !ok {
		return nil
	}
	skills, err := reader.LocalCodexSkills()
	if err != nil {
		return nil
	}
	var names []string
	for _, skill := range skills {
		if skill.Installable {
			names = append(names, skill.Name)
		}
	}
	return names
}
