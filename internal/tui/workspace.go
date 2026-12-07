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

	"github.com/Zen1th53/marshal/internal/tmux"

	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/collaboration"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/harness"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tui/board/anim"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

// Workspace encapsulates the live Terminal TUI Control Plane over canonical runtime state.
type Workspace struct {
	workspaceNotice  string
	executionHost    *app.ExecutionHost
	hostTaskObserver sync.Once
	hostTaskIDs      map[string]bool
	executionClient  control.Client

	settingNotices map[string]bool
	// marshalLive is marshal once it exists, for lock-free readers.
	marshalLive        atomic.Pointer[marshalSession]
	taskDiff           taskDiffOverlay
	attn               attentionState
	usage              usageState
	quotaCard          quotaCard
	proposalMCP        proposalMCPState
	chat               nativeChatState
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
	projectID  string
	sessionID  string
	workDir    string
	mode       string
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
	// ultraRequest asks the Community Cloud for an entitlement through the
	// canonical client. Nil when no Cloud is configured.
	ultraRequest func(ctx context.Context) error
	terminal     *Terminal
	out          io.Writer

	// ultra is the canonical ULTRA authorization gate, shared with every other
	// entry path. It is nil until a Cloud session is attached, and a nil gate
	// answers "not entitled", so the TUI's default remains Standard.
	ultra *cloud.Gate
	// marshal holds the active Marshal run and the approvals the person gave
	// for it in this session. Guarded by mu for creation.
	marshal *marshalSession
	// welcomeShown guards the one "Welcome back" notice a resumed run shows, so
	// a chat pane the dock relaunches never prints a second opening cue.
	welcomeShown atomic.Bool
	// ultraExecution is the user's ULTRA Execution preference. It is not an
	// authority: with no entitlement it changes nothing.
	ultraExecution bool
	ultraAdmission sync.Mutex
	// ultraStopAsked records that /ultra stop asked the person to confirm;
	// only /ultra stop confirm straight after it turns execution off.
	ultraStopAsked bool
	// goalCancelAsked is the cancellation /goal cancel <reason> prepared and
	// /goal cancel confirm may submit once; nil when nothing is pending.
	goalCancelAsked *pendingGoalCancel
	// ultraClient and ultraState are what asking for an entitlement needs: the
	// request is signed with the installation key, so the gate alone is not
	// enough. Nil when the Cloud is unconfigured, which is why every use
	// checks first.
	ultraClient  *cloud.Client
	ultraState   cloud.State
	ultraSession string
	// ultraErr is why authorization did not produce ULTRA, if it did not.
	// Without it "unavailable" covers both "you were never entitled" and "the
	// server said 429", which are different problems with different answers —
	// and the second one leaves a user retyping a password that was never
	// wrong.
	ultraErr error
	// ultraPreferenceErr is cleared after a successful preference reload.
	ultraPreferenceErr error

	// screen owns in-place frame painting. Without it every redraw appended to
	// scrollback, so each keystroke left another prompt banner behind.
	screen *Screen

	// Completion popup state. Tab is completion only: it opens or cycles this
	// list and never submits, so it can never execute a partially typed command.
	// lastRoute is the most recent /route request and result, bound to the
	// goal revision it was computed for, so /why explains exactly that route.
	lastRoute *routeRecord

	completionOpen     bool
	completionSelected bool
	completionText     string
	// mouseOn tracks whether mouse reporting is currently held, so the mode is
	// only written to the terminal when it actually changes.
	mouseOn         bool
	completions     []string
	completionIndex int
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
	quitAsk               quitAskKind
	quitAskHold           quitHold
	quitArm               keyArm
	nativeOnStart         *[]string
	nativeStartupProvider string
	// nativeProvider records which agent a session last opened. It is an
	// observation of what happened, not a routing decision: nothing is dispatched
	// to "the last provider", because launching an agent is always something the
	// operator asked for by name.
	nativeProvider string

	tmuxPath          string
	tmuxSession       string
	tmuxMarshalWin    string
	tmuxMarshalWinID  string
	tmuxMarshalPaneID string
	tmuxFollowActive  bool
	tmuxAlerts        map[string]string
	tmuxDelivered     map[string]bool
	tmuxActiveWins    map[string]*activeTmuxAgent
	tmuxMu            sync.Mutex
	tmuxStatusBusy    atomic.Bool
	tmuxStatusDirty   atomic.Bool
	tmuxMonitors      sync.WaitGroup

	// Scroll and activity unread tracking
	uiEvents              chan func()
	repaint               chan struct{}
	animator              atomic.Pointer[anim.Animator] // set while runRawTerminal owns the screen
	commandBusy           atomic.Bool
	commandWG             sync.WaitGroup
	commandCancelMu       sync.Mutex
	commandCancel         context.CancelFunc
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
	boardUI boardUI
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
	// laneNudge tells the Board follower a worker pane reported a new
	// OSC 7501 status; paneTaps holds the tap on each worker pane.
	laneNudge chan struct{}
	tapMu     sync.Mutex
	paneTaps  map[string]*paneTap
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
	// manualBuild is the Manual build this process runs now, nil for none.
	manualBuild atomic.Pointer[manualBuildMark]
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
	// v2m is the Board v2 Marshal collector's cache of off-paint probes.
	v2m v2MarshalState
	// crashAsk is the one-time automatic crash report question
	// (crash_reports.go).
	crashAsk crashAskState
	// say carries what the operator types to the Marshal from the Board's
	// composer into the chat.
	say sayState
	// stopAsk is set while the Board asks whether Ctrl+X should stop all
	// workers; a second Ctrl+X stops them, any other key keeps them.
	// stopAskArm is when the question was asked and stopAskSeq the footer
	// that showed it: the second Ctrl+X counts only a moment after the
	// first, while the question is still on screen (ctrlXConfirms). The
	// input loop alone reads and writes the two.
	stopAsk    atomic.Bool
	stopAskArm keyArm
	stopAskSeq uint64
	// notes is what happened in the background (re-deliveries, alerts,
	// verify results) as the Board's Activity shows it.
	notes boardNotes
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
	}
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
	// stall times a run on the Board that does not move
	// (marshal_plan_stall.go).
	stall stallWatch
	// answer is the last answer to something the operator did (a command,
	// a key, a click), the only text the Board's ANSWER overlay and footer
	// show; background messages never change it. Guarded by mu, numbered
	// by outputSeq.
	answer        string
	answerIsError bool
	lastRefusal   *marshal.RefusalReceipt
	// chatTypeMu is held while anything types into the tmux chat pane, so
	// two writers never interleave in its composer.
	chatTypeMu sync.Mutex
	// chatRun runs tmux for chat delivery; nil means tmux.RunCommand (a seam
	// for tests).
	chatRun chatRunner
	// leftoverRunning is set while the chat monitor submits a leftover
	// paste of ours, so ticks never stack up behind one.
	leftoverRunning atomic.Bool
	// unsent is the paste of ours the chat has not taken yet and the status
	// shown for it (chat_unsent.go).
	unsentMu sync.Mutex
	unsent   *unsentPaste
	// chatBinding is the Marshal chat's restarts, rebinds and the requests
	// the Board sent it (chat_binding.go).
	chatBinding chatBindingState
	// dock keeps the Marshal chat joined beside the Board.
	dock marshalDock
	// status is Marshal's tmux status line: the vitals row on every screen
	// and, while the chat is docked, both panes' titles (tmux_status.go).
	status statusBar
	// hostWatch samples the host for as long as the screen runs; nil
	// before then. Set once, before its goroutine starts.
	hostWatch atomic.Pointer[hostWatcher]
	// mcpFault is why MCP last failed (mcp_fault.go); nil while it works.
	mcpFault atomic.Pointer[mcpFault]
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
	// boardHelp is set while the help overlay (?) is open over the Board.
	boardHelp atomic.Bool
	// runPausable and runResumable count this session's runs that /pause
	// and /resume can take now (runControllable), noted by noteRunControl
	// where the runs are read already, so the palette's rows read memory.
	runPausable, runResumable atomic.Int32
	// outputSeq counts command answers and status outputs, so the Board
	// can tell an answer that arrived with a run note from an older one.
	outputSeq atomic.Uint64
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

// AttachULTRASession applies authorization and the build's startup preference.
func (w *Workspace) AttachULTRASession(a cloud.Authorization) {
	w.AttachULTRA(a.Gate, cloud.ExecutionOnAtStartup)
	w.AttachULTRARequester(a.Client, a.State, a.SessionID)
	w.AttachULTRAError(a.Err)
}

// AttachULTRA wires the canonical ULTRA gate into the workspace.
//
// The TUI does not decide entitlement for itself; it asks the same gate the CLI
// asks. That is what makes "every entry path is gated" a property of the code
// rather than a convention someone has to remember.
func (w *Workspace) AttachULTRA(gate *cloud.Gate, executionEnabled bool) {
	w.ultraAdmission.Lock()
	defer w.ultraAdmission.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ultra = gate
	w.loadUltraPreferenceLocked(executionEnabled)
	w.state.UltraEntitled = gate.Entitled()
	w.state.UltraExecution = w.ultraExecution
}

// AttachULTRARequester supplies what asking for an entitlement needs.
//
// Separate from AttachULTRA because a session can hold a verified gate without
// being able to ask for anything — a client that already has ULTRA has nothing
// to request — and because the request path needs the installation key, which
// the gate deliberately does not carry.
func (w *Workspace) AttachULTRARequester(client *cloud.Client, state cloud.State, sessionID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ultraClient = client
	w.ultraState = state
	w.ultraSession = sessionID
	if client == nil {
		w.ultraRequest = nil
		return
	}
	// Control and the slash-command surface share the same proof-of-possession
	// client and installation state. The returned status is deliberately not
	// converted into entitlement: only a subsequently verified signed lease
	// can change the gate's answer.
	w.ultraRequest = func(ctx context.Context) error {
		_, err := client.RequestEntitlement(ctx, state, sessionID)
		return err
	}
}

// AttachULTRAError records why activation failed, so /ultra can say.
func (w *Workspace) AttachULTRAError(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ultraErr = err
}

// ultraError returns the activation failure, if there was one.
func (w *Workspace) ultraError() error {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return errors.Join(w.ultraErr, w.ultraPreferenceErr)
}

// ultraRequester returns what is needed to ask for an entitlement.
func (w *Workspace) ultraRequester() (*cloud.Client, cloud.State, string) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.ultraClient, w.ultraState, w.ultraSession
}

// ultraGate returns the gate under the workspace lock.
func (w *Workspace) ultraPreferenceReadErr() error {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.ultraPreferenceErr
}

func (w *Workspace) ultraGate() (*cloud.Gate, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.ultra, w.ultraExecution
}

// ULTRAExecutionEnabled reports the current preference for operational mode
// telemetry. A lease remains mandatory; the preference grants no authority.
func (w *Workspace) ULTRAExecutionEnabled() bool {
	_, enabled := w.ultraGate()
	return enabled
}

// setUltraExecution records the person's ULTRA Execution preference and
// withdraws any pending stop question.
func (w *Workspace) setUltraExecution(enabled bool) error {
	return w.SetUltraExecution(context.Background(), enabled)
}

// SetUltraExecution persists starts before publishing them to admissions.
// Stops always close local admission and report any persistence failure.
func (w *Workspace) SetUltraExecution(ctx context.Context, enabled bool) error {
	changed := false
	defer func() {
		if changed {
			mode := "Standard"
			if enabled {
				mode = "ULTRA when current entitlement permits"
			}
			w.tellMarshal("Execution preference updated: " + mode + ". Apply it at the next admission. Already admitted workers drain with their original collection and review policy; the approved scope and lane binding remain in force.")
			w.mu.RLock()
			st, project := w.store, w.ultraProjectLocked()
			w.mu.RUnlock()
			if st != nil {
				if changes, err := st.MarshalSettingsChanges(ctx, project); err == nil {
					for _, c := range changes {
						if c.Key == "ultra-execution" {
							w.publishSettingChange(c)
							break
						}
					}
				}
			}

		}
	}()
	w.ultraAdmission.Lock()
	defer w.ultraAdmission.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	if enabled && !w.ultra.Entitled() {
		return errors.New("ULTRA execution requires current entitlement")
	}
	var persistErr error
	if w.store != nil {
		persistErr = w.store.SetUltraExecutionPreference(ctx, w.ultraProjectLocked(), enabled)
		if persistErr != nil && enabled {
			return persistErr
		}
	}
	// Off always closes local admission, even when persistence is unavailable.
	changed = w.ultraExecution != enabled && persistErr == nil
	w.ultraExecution = enabled
	w.state.UltraExecution = enabled
	w.ultraStopAsked = false
	return persistErr
}

func (w *Workspace) ultraProjectLocked() string {
	if w.runtime != nil && w.runtime.Marshal() != nil {
		return w.runtime.Marshal().ProjectID
	}
	return w.projectID
}

func (w *Workspace) loadUltraPreferenceLocked(fallback bool) {
	w.ultraExecution = fallback
	w.ultraPreferenceErr = nil
	if w.store != nil {
		preference, err := w.store.GetUltraExecutionPreference(context.Background(), w.ultraProjectLocked())
		if err != nil {
			w.ultraExecution = false
			w.ultraPreferenceErr = err
		} else if preference != nil {
			w.ultraExecution = *preference
		}
	}
	w.state.UltraExecution = w.ultraExecution
}

// askUltraStop records that the person was asked to confirm /ultra stop.
func (w *Workspace) askUltraStop(asked bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ultraStopAsked = asked
}

// takeUltraStop reports whether a stop question is pending and withdraws it,
// so one question allows one confirmation.
func (w *Workspace) takeUltraStop() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	asked := w.ultraStopAsked
	w.ultraStopAsked = false
	return asked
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
			"/status", "/goal", "/mode", "/claims", "/inspect", "/approve", "/reject",
			"/route", "/agents", "/evidence", "/why", "/msg", "/handoff", "/checkpoint",
			"/rollback", "/budget", "/pause", "/resume", "/cancel", "/doctor", "/tasks", "/task",
			"/policy", "/sandbox", "/memory", "/provider", "/providers", "/harness", "/model", "/models",
			"/effort", "/ultra", "/marshal", "/backup", "/fingerprint", "/runtime", "/store", "/export",
			"/blind", "/reinjection", "/alignment", "/optimization", "/verification", "/notify", "/diff", "/review",
			"/codex", "/claude", "/opencode", "/agy", "/antigravity", "/mcp", "/plugin", "/plugins", "/apply", "/sessions", "/fork",
			"/permission", "/continue", "/egress", "/roster", "/say", "/learning", "/memory-search", "/memory-stale", "/provenance", "/trust", "/fingerprints", "/playbooks", "/replay-index", "/approvals", "/approval", "/termination", "/context", "/update", "/report", "/?", "/exit",
			"/search", "/features", "/skill", "/skills", "/login", "/logout", "/help", "/quit",
			"/view", "/focus", "/takeover", "/take-over", "/stop", "/task-model",
		},
		Agents:      agentIDs,
		Subcommands: make(map[string][]string),
	}
	compCtx.Subcommands["/view chat"] = []string{"native", "tmux"}
	compCtx.Subcommands["/view"] = []string{"board", "classic", "chat", "focus", "side-by-side", "worker", "show", "hide", "follow", "readonly", "takeover"}
	compCtx.Subcommands["/view show"] = []string{"codex", "claude", "opencode", "agy", "marshal"}
	compCtx.Subcommands["/stop"] = []string{"all", "workers"}
	compCtx.Subcommands["/report"] = []string{"g", "c", "f", "e", "--security"}
	compCtx.Subcommands["/store"] = []string{"check", "counts"}
	compCtx.Subcommands["/store check"] = []string{"quick", "full"}
	compCtx.Subcommands["/mode"] = []string{"manual", "auto", "ultra"}
	compCtx.Subcommands["/inspect"] = []string{"claim", "evidence", "checkpoint", "task", "handoff", "approval", "agent"}
	compCtx.Subcommands["/diff"] = []string{"staged", "unstaged", "untracked"}
	compCtx.Subcommands["/goal"] = []string{"create", "edit", "cancel", "diff", "version", "criteria", "constraints", "add-constraint", "rm-constraint", "donotdo", "progress"}
	compCtx.Subcommands["/tasks"] = []string{"list", "create", "inspect", "assign", "pause", "resume", "cancel", "retry", "ownership"}
	compCtx.Subcommands["/task"] = []string{"list", "create", "inspect", "assign", "pause", "resume", "cancel", "retry", "ownership"}
	compCtx.Subcommands["/policy"] = []string{"network", "sandbox", "capability", "scope", "write", "audit"}
	compCtx.Subcommands["/checkpoint"] = []string{"list", "create", "inspect", "diff"}
	compCtx.Subcommands["/memory"] = operatorMemoryReviewSubcommands([]string{"list", "search", "provenance", "inject", "peers", "review", "request", "allow", "deny"})
	// Second level: the agents a channel line can name, plus the keywords.
	// Offer both the short agent command and the canonical provider name.
	compCtx.Subcommands["/memory peers"] = []string{"participants", "claude", "codex", "opencode", "agy", "antigravity"}
	compCtx.Subcommands["/memory inject"] = []string{"auto", "system-prompt", "project-doc", "prompt", "off", "preview", "clear"}
	compCtx.Subcommands["/memory inject preview"] = []string{"claude", "codex", "opencode", "agy", "antigravity"}
	compCtx.Subcommands["/harness"] = []string{"probe", "status", "select"}
	if ultraSwitchable {
		compCtx.Subcommands["/ultra"] = []string{"status", "start", "stop"}
		if !editionExtreme {
			compCtx.Subcommands["/ultra"] = append(compCtx.Subcommands["/ultra"], "request")
		}
		compCtx.Subcommands["/ultra stop"] = []string{"confirm"}
	}
	compCtx.Subcommands["/provider"] = []string{"status", "use", "config"}
	compCtx.Subcommands["/providers"] = compCtx.Subcommands["/provider"]
	compCtx.Subcommands["/alignment"] = []string{"scope", "violations", "blast", "deletions", "resolve", "status"}
	compCtx.Subcommands["/codex"] = providerSubcommands["codex"]
	compCtx.Subcommands["/mcp"] = []string{"list", "add", "get", "remove", "rm", "delete"}
	compCtx.Subcommands["/claude"] = providerSubcommands["claude"]
	compCtx.Subcommands["/opencode"] = providerSubcommands["opencode"]
	compCtx.Subcommands["/agy"] = providerSubcommands["agy"]
	compCtx.Subcommands["/antigravity"] = compCtx.Subcommands["/agy"]
	compCtx.Subcommands["/marshal"] = marshalSubcommands
	compCtx.Subcommands["/marshal model"] = app.MarshalProviders()
	compCtx.Subcommands["/marshal amend"] = []string{"approve", "deny"}
	configureSettingsCompletion(&compCtx)
	compCtx.Subcommands["/marshal draft"] = []string{"discard"}
	compCtx.Subcommands["/goal cancel"] = []string{"confirm"}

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
	compCtx.Subcommands["/model"] = []string{"show", "select"}
	compCtx.Subcommands["/provider use"] = []string{"codex", "claude", "opencode", "agy"}
	compCtx.Subcommands["/models"] = compCtx.Subcommands["/provider use"]
	compCtx.Subcommands["/effort"] = []string{"minimal", "low", "medium", "high", "xhigh", "default"}
	compCtx.Subcommands["/features"] = []string{"list", "enable", "disable"}
	compCtx.Subcommands["/doctor"] = []string{"codex", "provider"}
	compCtx.Subcommands["/search"] = []string{"on", "off", "enable", "disable", "true", "false"}
	compCtx.Subcommands["/sandbox"] = []string{"read-only", "workspace-write"}
	compCtx.Subcommands["/resume"] = []string{"--last"}
	compCtx.Subcommands["/fork"] = []string{"--last"}
	compCtx.Subcommands["/codex resume"] = compCtx.Subcommands["/resume"]
	compCtx.Subcommands["/codex fork"] = compCtx.Subcommands["/fork"]
	compCtx.Subcommands["/codex sandbox"] = compCtx.Subcommands["/sandbox"]
	compCtx.Subcommands["/codex approval"] = []string{"on-request", "never"}
	compCtx.Subcommands["/codex search"] = compCtx.Subcommands["/search"]

	qualifyProviderCompletions(context.Background(), &compCtx, false)
	completer := NewCompleter(compCtx)
	composer := NewComposer(th)
	composer.SetPrompt(ComposerPromptInfo{
		Project: projectID,
		Mode:    "MANUAL",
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
		projectID:    projectID,
		sessionID:    sessionID,
		workDir:      cwd,
		mode:         "manual",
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
	ws.loadUltraPreferenceLocked(cloud.ExecutionOnAtStartup)
	ws.completer.ctx.InstallableSkills = ws.readInstallableSkills
	ws.cmd = NewCommandHandler(ws)
	// The palette ranks by the Board's focus and selection as it opens, and
	// rebuilds its rows then so each one's availability is current.
	ws.palette.context = ws.paletteContext
	ws.palette.refresh = func() []PaletteAction {
		return append(boardPaletteActions(ws), ws.registryPaletteActions()...)
	}
	ws.tmuxActiveWins = make(map[string]*activeTmuxAgent)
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
	w.mu.RLock()
	state := w.state
	state.Participants = append([]model.Participant(nil), state.Participants...)
	previousMessages := len(state.RecentMessages)
	st, workDir, mode := w.store, w.workDir, w.mode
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
		w.state.BudgetConsumed = state.BudgetConsumed
		w.state.TerminationState = state.TerminationState
		w.state.ActiveTurn = state.ActiveTurn
		w.state.RecentMessages = state.RecentMessages
		w.state.PendingApprovals = state.PendingApprovals
	}()

	w.refreshBoardSettings(ctx)

	// 1. Live Git status
	state.GitStatus = ProbeGitStatus(workDir)
	w.noteRunControl(ctx)

	// 2. Reconcile participants with real live probes (honest state)
	state.Participants = DiscoverTeamParticipants(state.Participants)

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

		// 5. Recover Budget for this goal
		budget, err := st.GetBudgetTracker(ctx, w.sessionID, goal.ID, goal.Revision)
		if err == nil && budget != nil {
			state.BudgetConsumed = *budget
		} else if errors.Is(err, model.ErrNotFound) {
			state.BudgetConsumed = model.ConsumedBudget{}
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
		if w.scrollOffset > 0 && len(state.RecentMessages) > previousMessages {
			w.unreadNew += len(state.RecentMessages) - previousMessages
		}
		compCtx := w.completer.ctx
		compCtx.Claims, compCtx.Evidence, compCtx.Agents = claimIDs, evidenceIDs, agentIDs
		compCtx.Tasks, compCtx.Checkpoints = taskIDs, cpIDs
		w.completer.UpdateContext(compCtx)
		w.composer.SetPrompt(ComposerPromptInfo{Project: w.projectID, Mode: strings.ToUpper(mode), State: string(state.UnderstandingState)})
	})

	return nil
}

// GetUIState returns a snapshot copy of current UI state.
// liveStateLocked overlays the live ULTRA gate on the cached state, so every
// surface derives entitlement, navigation and the effective mode label from
// the gate at render time rather than from a value captured earlier. Callers
// hold w.mu.
func (w *Workspace) liveStateLocked() UIState {
	state := w.state
	state.UltraEntitled = w.ultra.Entitled()
	state.UltraExecution = w.ultraExecution
	state.SessionMode = effectiveModeLabel(w.mode, state.UltraEntitled)
	return state
}

// effectiveModeLabel names the supervision mode as it currently applies. An
// ULTRA preference without a live entitlement is shown as inactive instead of
// as ULTRA, so a withdrawn or expired lease never leaves an ULTRA label behind.
func effectiveModeLabel(mode string, entitled bool) string {
	label := strings.ToUpper(mode)
	if label == "" {
		label = "MANUAL"
	}
	if label == "ULTRA" && !entitled {
		return "ULTRA (INACTIVE: no verified entitlement)"
	}
	return label
}

func (w *Workspace) GetUIState() UIState {
	w.mu.RLock()
	state := w.liveStateLocked()
	w.mu.RUnlock()
	readiness, _ := w.executionReadiness()
	state.ReadinessBlocker = readiness.Blocker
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
	if w.polling == nil {
		w.startUsage(ctx)
	} else {
		w.startBackground(ctx, w.observePolling)
	}
	w.startAttention(ctx)
	w.startBackground(ctx, w.observeInboxApprovals)
	defer w.Close()
	w.out = out
	if w.terminal != nil && w.terminal.IsTerminal() && in == os.Stdin && out == os.Stdout {
		w.uiEvents = make(chan func(), 64)
	}
	if tmux.IsInsideTmux() {
		w.InitTmux()
	}

	_ = w.RefreshState(ctx)
	w.replayWorkerAlerts(ctx)

	// The check is a read of a public feed and installs nothing. It runs off
	// this path so a slow or unreachable feed cannot delay the workspace.
	w.checkForUpdateInBackground(ctx)
	// Build the project knowledge index in the background so the Board paints
	// its first frame immediately even on large repositories.
	w.startProjectKnowledgeIndex(ctx)

	// Check if running in a real interactive terminal
	if w.terminal != nil && w.terminal.IsTerminal() && in == os.Stdin && out == os.Stdout {
		if err := w.runRawTerminal(ctx); err != nil {
			return err
		}
		return nil
	}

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
	defer func() {
		w.terminal.DisableMouse()
		w.terminal.DisableBracketedPaste()
		w.terminal.ShowCursor()
		w.terminal.LeaveAltScreen()
		w.terminal.Restore()
		w.reportActiveTmuxSessions()
		fmt.Fprintln(w.out, "Exiting MARSHAL terminal workspace. Any durable session data is preserved.")
	}()
	// Quitting ends the tmux session MARSHAL made for this workspace, after
	// Close below has stopped the workers and the dock returned the chat.
	defer w.endOwnedSession()

	loopCtx, loopCancel := context.WithCancel(ctx)
	ctx = loopCtx
	defer func() { loopCancel(); w.Close() }()
	w.startAnimator()
	defer w.stopAnimator()
	// The doctor runs at every start, in the background, so the first paint
	// and the opening animation are not blocked while it checks the project.
	w.startBackground(ctx, w.runLaunchCheck)
	if w.homeBoard {
		// The Web Board is the full interface: it starts with the Board.
		w.startBackground(ctx, w.autoStartWebBoard)
	}
	w.startFollowers(ctx)
	// The host watcher runs for as long as this screen does.
	w.startHostWatch(ctx)
	// The Marshal chat is docked beside the Board while this screen runs and
	// returned to its own window before the workspace closes.
	// The status line of the tmux session Marshal made carries the vitals
	// row above every pane; it is handed back after the dock has undocked.
	w.startStatus(ctx)
	defer w.endStatus()
	w.startDock(ctx)
	defer w.endDock()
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
		result, err := w.runNativeAgent(ctx, provider, args)
		w.state.LastCommand = "native " + provider
		w.state.LastOutput = result
		if err != nil {
			w.state.LastOutput += "\n" + err.Error()
			w.state.LastOutputIsError = true
		}
		w.renderFullView()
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
const stopAskNote = "Stop all workers? Ctrl+X again stops them: press it a moment later (the Marshal and the run stay). Any other key keeps them."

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
// after the first and within stopAskWindow of it, and the footer still shows
// the question: a held key (auto-repeat), a bounce, or a press long after
// the question left the screen never stops every worker.
func (w *Workspace) ctrlXConfirms(event KeyEvent) ctrlXStep {
	if !w.stopAsk.Load() {
		return ctrlXAsk
	}
	a := w.stopAskArm
	at := keyTime(event)
	if w.outputSeq.Load() != w.stopAskSeq || at.Sub(a.at) > stopAskWindow {
		return ctrlXAsk
	}
	if event.Burst || !event.At.IsZero() && event.At.Sub(a.at) < confirmPause {
		return ctrlXTooSoon
	}
	return ctrlXStop
}

// handleTerminalKey routes one key the way the raw terminal loop does:
// overlays first, then the Board, the inbox, navigation, the palette and
// finally the composer, painting after each. It reports whether the key
// asked the workspace to exit. Tests drive the Board through it so they
// take exactly the branches the loop takes.
func (w *Workspace) handleTerminalKey(ctx context.Context, event KeyEvent) (exit bool) {
	// Every key counts, the ones the chat or Ctrl+C take too: a key that
	// waits out keySettle, or a question a key asked, sees that another
	// key came (board_typing.go).
	w.countKey(event)
	// The native Marshal chat owns typing while its composer is focused.
	if w.handleNativeChatKey(ctx, event) {
		w.renderFullView()
		return w.commandExitRequested()
	}
	// Ctrl+C is an interrupt, not a quit. It unwinds the innermost
	// context first: an open overlay, then pending composer input. Only
	// when there is nothing left to interrupt does a second consecutive
	// press exit, so a reflexive Ctrl+C never discards a session the
	// operator is still working in.
	if event.Type == KeyCtrlC {
		if kind, _ := w.quitAsking(); kind != quitAskNone {
			w.closeQuitAsk()
			w.setOutput("Still here. Nothing was stopped.", false)
			w.renderFullView()
			return false
		}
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
		if w.composing() {
			w.composer.SetText("")
			w.say.open.Store(false)
			w.interruptArmed = false
			w.renderFullView()
			return false
		}
		// Only with nothing left to unwind does Ctrl+C stop the running
		// command (a Manual build, review or merge among them), and it
		// always says so.
		if w.commandBusy.Load() {
			dropped := w.clearCommandQueue()
			w.cancelCommand()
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
		w.clearTerminal()
		return true
	}

	// Any other key cancels a pending exit confirmation.
	if w.interruptArmed {
		w.interruptArmed = false
		w.renderFullView()
	}

	// Any key but a second Ctrl+X answers the stop question with "keep".
	// Once the question has left the footer the key is itself again.
	if event.Type != KeyCtrlX && event.Type != KeyMouse && event.Type != KeyUnknown && w.stopAsk.Swap(false) && w.outputSeq.Load() == w.stopAskSeq {
		w.setOutput("Still here. Nothing was stopped.", false)
		w.renderFullView()
		return false
	}
	// A click answers it with "keep" too, and then does what it clicks.
	if event.Type == KeyMouse && !event.MouseRelease && event.MouseButton&32 == 0 {
		w.stopAsk.Store(false)
	}

	// Typed text on the Board is never run as Board keys, and it cancels
	// any question a key asked (board_typing.go).
	if w.boardTypingKey(event) {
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

	// The quit question q opened takes the next key (quit_ask.go).
	if took, exit := w.handleQuitAskKey(ctx, event); took {
		if exit {
			w.clearTerminal()
			return true
		}
		w.renderFullView()
		return false
	}

	// A click on [m] in the chat's title row (tmux_status.go) opens the
	// Marshal picker, as m does on the Board.
	if event.Type == KeyMarshalPick {
		if w.boardVisible() && !w.marshalPickerOpen() && !w.pickerOpen() {
			w.openMarshalPicker(ctx)
		}
		w.renderFullView()
		return false
	}

	// F-keys run their commands.
	if event.Type == KeyF7 {
		w.runCommand(ctx, "/codex")
		return false
	}
	if event.Type == KeyF8 {
		w.runCommand(ctx, "/claude")
		return false
	}
	if event.Type == KeyF9 {
		w.runCommand(ctx, "/opencode")
		return false
	}
	// F10 is the update action next to the notice. With a release
	// already found it installs that release; with none found it is
	// the check, so the key means the same thing either way: ask
	// about the update.
	if event.Type == KeyF10 {
		w.runCommand(ctx, w.updateKeyCommand())
		return false
	}
	if event.Type == KeyF11 {
		if w.diffViewer.IsOpen() || w.palette.IsOpen() {
			w.diffViewer.Close()
			if w.palette.IsOpen() {
				w.palette.Close()
			}
			w.renderFullView()
			return false
		}
		// F11 returns to MARSHAL from tmux agent windows; inside MARSHAL,
		// with nothing open over the Board, it moves the keyboard to the
		// Marshal chat (native focuses the widget; tmux docks and focuses
		// it). A dead docked pane also routes F11 here for a retry.
		if w.boardVisible() && !w.marshalPickerOpen() && !w.boardHelp.Load() && !w.completionOpen {
			w.openChatFromBoard(ctx)
			w.renderFullView()
			return false
		}
		return false
	}
	if event.Type == KeyF12 {
		w.runCommand(ctx, "/agy")
		return false
	}
	if event.Type == KeyCtrlX {
		// Stop all workers, never the Marshal. The first Ctrl+X asks and a
		// second one stops: a single press typed by habit (it is OpenCode's
		// leader key) used to stop every worker at once.
		// The second counts only a moment after the first and while the
		// question is still shown: a held key or a bounce does not stop.
		switch w.ctrlXConfirms(event) {
		case ctrlXStop:
			w.stopAsk.Store(false)
			w.runCommand(ctx, "/stop all")
		case ctrlXTooSoon:
			w.stopAsk.Store(false)
			w.setOutput("That Ctrl+X came too soon, so nothing was stopped. Press Ctrl+X, then Ctrl+X again a moment later.", false)
			w.renderFullView()
		default:
			w.stopAsk.Store(true)
			w.setOutput(stopAskNote, false)
			w.stopAskArm, w.stopAskSeq = w.armKey(event), w.outputSeq.Load()
			w.renderFullView()
		}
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
	if w.handleBoardKey(event) {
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
		if w.diffViewer.HandleKey(event) {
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
	case KeyF3:
		w.runCommand(ctx, "/diff")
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
	if w.handleShortcut(ctx, event) {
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
			// Enter settles the candidate being completed and stops
			// there, so the operator can Tab again for the next level
			// rather than running something half-written. The second
			// Enter runs it through the ordinary path, because by then
			// no menu is open.
			//
			// Nothing is being completed when the word at the cursor is
			// empty: the menu is only offering what could come next.
			// Without an explicit selection, Enter means what it
			// always means. Without this, "/goal " — a finished command
			// with a trailing space — would take a subcommand instead
			// of running, and the operator would watch Enter not work.
			if w.completionShouldSubmit() {
				w.closeCompletion()
				cmd, submitted := w.composer.HandleKey(KeyEvent{Type: KeyEnter})
				if submitted {
					if cmd == "/quit" || cmd == "/exit" {
						return true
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
		if cmd == "/quit" || cmd == "/exit" {
			return true
		}
		// On the Board, a line that is not a command is said to the
		// Marshal: it goes to the chat as the operator's message.
		w.say.open.Store(false)
		if w.boardVisible() && !strings.HasPrefix(strings.TrimSpace(cmd), "/") {
			w.sayToMarshal(ctx, cmd)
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
			// m opens the Marshal picker on the Board; chat focus is F11.
			// With no Board, an inbox confirmation or the inspector open, m
			// is ordinary composer input.
			if !w.boardVisible() || w.inboxView.Confirming() || w.inboxView.Inspecting() {
				return false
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
	switch parts[0] {
	case "/stop", "/takeover", "/take-over", "/cancel", "/focus", "/view":
		return true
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
	if w.uiEvents != nil && priorityCommand(cmd) {
		// Safety and navigation must remain available while ordinary work runs.
		// They own neither the ordinary lane nor its cancellation token.
		w.workers.start(ctx, &w.commandWG, func(ctx context.Context) {
			commandCtx, cancel := context.WithTimeout(ctx, commandTimeout)
			defer cancel()
			resp, err := w.cmd.Handle(commandCtx, cmd)
			w.postUI(ctx, func() { w.recordCommandResult(cmd, resp, err) })
		})
		return
	}
	if w.uiEvents != nil && !w.directTerminalCommand(cmd) {
		w.runCommandFunc(ctx, cmd, func(ctx context.Context) (string, error) { return w.cmd.Handle(ctx, cmd) })
		return
	}
	resp, err := w.cmd.Handle(ctx, cmd)
	_ = w.RefreshState(ctx)
	w.recordCommandResult(cmd, resp, err)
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
	if !w.commandBusy.CompareAndSwap(false, true) {
		w.queueCommand(ctx, label, do)
		return
	}
	w.startCommand(ctx, label, do)
}

// commandSeen, when set (tests), sees every command a key or the line runs.
var commandSeen func(cmd string)

// commandTimeout bounds an ordinary command on the lane. A Manual stage
// ignores it (ownerStop) and its result is still delivered after it.
var commandTimeout = 2 * time.Minute

// startCommand runs do on the lane the caller already holds (commandBusy is
// true). When it ends, the next queued command takes the lane; only when the
// queue is empty does the lane free and the Board's own queued work apply.
func (w *Workspace) startCommand(parent context.Context, label string, do func(context.Context) (string, error)) {
	commandCtx, cancel := context.WithTimeout(parent, commandTimeout)
	w.commandCancelMu.Lock()
	w.commandCancel = cancel
	w.commandCancelMu.Unlock()
	w.commandRunning.Store(&label)
	started := w.workers.start(commandCtx, &w.commandWG, func(ctx context.Context) {
		defer cancel()
		resp, err := do(ctx)
		// A Manual stage outlives the lane's deadline (ownerStop) and returns
		// a real result after it: deliver that on parent, still ended by
		// shutdown, so the reply is not dropped at random.
		deliver := ctx
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && parent.Err() == nil {
			late, stopLate := context.WithCancel(parent)
			defer stopLate()
			deliver = w.workers.bind(late)
		}
		_ = w.RefreshState(deliver)
		if !w.postUI(deliver, func() {
			w.recordCommandResult(label, resp, err)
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
		w.RecordActivity(fmt.Sprintf("%s is already running; its result will show here.", w.redactedLabel(label)))
		return
	}
	if n := len(w.commandQueue); n > 0 && w.commandQueue[n-1].label == label {
		// A repeated key or line (Enter pressed again on a retry) is
		// already waiting; running it twice would only repeat it.
		w.commandQueueMu.Unlock()
		w.RecordActivity(fmt.Sprintf("%s is already queued.", w.redactedLabel(label)))
		return
	}
	if len(w.commandQueue) >= commandQueueLimit {
		w.commandQueueMu.Unlock()
		w.RecordActivity(fmt.Sprintf("%s was not run: %d commands are already waiting. Wait for them, or press Ctrl+C to cancel the running command and clear the queue.", w.redactedLabel(label), commandQueueLimit))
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

	w.mu.Lock()
	w.outputSeq.Add(1)
	if err != nil {
		w.state.LastOutput = plainCommandError(cmd, err)
		if strings.TrimSpace(resp) != "" {
			w.state.LastOutput = resp + "\n" + w.state.LastOutput
		}
		w.state.LastOutputIsError = true
	} else {
		w.state.LastOutput = resp
		w.state.LastOutputIsError = false
	}
	w.state.LastOutput = hideMarshalProtocol(w.state.LastOutput)
	if cmd != "/help all" {
		w.state.LastOutput = activityTail(w.state.LastOutput)
	}
	w.answer, w.answerIsError = w.state.LastOutput, w.state.LastOutputIsError
	if receipt, ok := marshal.RefusalOf(err); ok {
		cp := receipt.Clone()
		w.lastRefusal = &cp
	} else {
		w.lastRefusal = nil
	}
	if provider := uncheckedProvider(err); provider != "" {
		w.firstUse.mu.Lock()
		w.firstUse.needCheck = provider
		w.firstUse.mu.Unlock()
	}
	w.state.LastCommand = RedactContent(cmd, w.state.KnownSecrets)
	w.lastCommandError = ""
	if err != nil {
		w.lastCommandError = w.state.LastOutput
	}
	w.scrollOffset = 0
	if cmd == "/help all" && err == nil {
		cols, rows := 80, 24
		if w.terminal != nil {
			cols, rows = w.terminal.Size()
		}
		frame := BuildFrame(w.state, w.theme, w.workDir, w.composer, nil, cols, rows)
		bodyHeight := rows - len(frame.Header) - 2 - len(frame.Composer)
		w.scrollOffset = max(0, len(frame.Body)-bodyHeight)
	}
	w.mu.Unlock()
	if err != nil {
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

	word, matches := w.completer.Suggest(w.composer.Text(), w.composer.CursorPos())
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
	w.completionIndex = 0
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
	// A word already typed out in full is not being completed either:
	// "/mode" with "/mode" on offer runs on the first Enter, rather than
	// Enter only writing the same word again (and "/task" running, not
	// turning into "/task " beside "/tasks").
	for _, c := range w.completions {
		if strings.EqualFold(strings.TrimSpace(c), word) {
			return true
		}
	}
	return false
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
	w.completionSelected = false
	w.completionText = ""
	w.completions = nil
	w.completionIndex = 0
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
	w.mu.Lock()
	w.outputSeq.Add(1)
	w.state.LastOutput = text
	w.state.LastOutputIsError = isError
	w.answer, w.answerIsError = text, isError
	w.lastRefusal = nil
	w.mu.Unlock()
	w.renderFullView()
}

func (w *Workspace) setOutputWithRefusal(text string, isError bool, receipt marshal.RefusalReceipt) {
	cp := receipt.Sanitized()
	w.mu.Lock()
	w.outputSeq.Add(1)
	w.state.LastOutput = text
	w.state.LastOutputIsError = isError
	w.answer, w.answerIsError = text, isError
	w.lastRefusal = &cp
	w.mu.Unlock()
	w.renderFullView()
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
	w.ultraAdmission.Lock()
	defer w.ultraAdmission.Unlock()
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
	w.loadUltraPreferenceLocked(cloud.ExecutionOnAtStartup)
	if runtime != nil {
		runtime.SetEgressAlertSink(w.deliverEgressAlert)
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

		// Each tick opens local control and observes the binding; a sub-second
		// cadence kept an idle TUI busy enough to heat the host.
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		var (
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

// AttachULTRARequest supplies the canonical entitlement request path.
func (w *Workspace) AttachULTRARequest(request func(ctx context.Context) error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ultraRequest = request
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
	request, session, project := w.ultraRequest, w.sessionID, w.projectID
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
			// The gate is read live: the Cloud handshake finishes after the
			// workspace is built, so a captured gate would report Standard
			// for the rest of the session.
			gate: func() *cloud.Gate {
				w.mu.RLock()
				defer w.mu.RUnlock()
				return w.ultra
			},
			requestULTRA: request,
			sessionID:    session,
			projectID:    identity,
			// The frozen specs make the workspace the owner of these two
			// preferences, so they are read and written here rather than
			// copied into the Control layer where nothing would see them.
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
			setPreference: w.setUltraExecution,
			preference: func() bool {
				w.mu.RLock()
				defer w.mu.RUnlock()
				return w.ultraExecution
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
	lines, cursorRow, cursorCol := w.frameLines(cols, rows)
	// The Board comes and goes with a run, so the mouse follows the
	// screen that is painted rather than the key that changed it.
	w.syncMouseMode()
	w.screen.Render(lines, cols, rows, cursorRow, cursorCol)
}

// frameLinesFull composes the frame paint draws in cols, with its cursor.
// It reads no terminal, so a test sees exactly the frame the screen would
// get. frameLines wraps it to dock the native chat.
func (w *Workspace) frameLinesFull(cols, rows int) ([]string, int, int) {
	return w.frameLinesVitals(cols, rows, w.vitalsInStatus())
}

// frameLinesVitals is frameLinesFull; outside says the vitals row is painted
// elsewhere, so no screen paints its own.
func (w *Workspace) frameLinesVitals(cols, rows int, outside bool) ([]string, int, int) {
	w.mu.RLock()
	state := w.liveStateLocked()
	th := w.theme
	workDir := w.workDir
	classic := w.boardClassic
	home := w.homeBoard
	w.mu.RUnlock()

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
		return lines, rows, 1
	}

	var popup []string
	if w.palette.IsOpen() {
		popup = w.palette.Render(cols, rows)
	} else if w.completionOpen && len(w.completions) > 0 {
		popup = renderCompletionPopup(w.completions, w.completionIndex, th, cols, w.completer.descriptionsFor(w.composer.Text(), w.composer.CursorPos()))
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
	state := w.liveStateLocked()
	w.mu.RUnlock()
	v := boardVisual{theme: th, now: time.Now()}
	w.fillVitals(&v, state)
	if state.Marshal != nil {
		v.board = state.Marshal.Board
	}
	return v.render(layout.Pane{ID: layout.Vitals, Rect: layout.Rect{W: cols, H: 1}})[0]
}

// printBatchFrame writes the workspace once for a non-interactive stream.
//
// It composes the same header, body and statusline the interactive path paints,
// so piping commands into the TUI shows the same information rather than a
// second, divergent layout.
func (w *Workspace) printBatchFrame(out io.Writer) {
	w.mu.RLock()
	state := w.liveStateLocked()
	th := w.theme
	workDir := w.workDir
	w.mu.RUnlock()

	const cols = 100
	frame := BuildFrame(state, th, workDir, w.composer, nil, cols, 40)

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
	defer func() {
		w.reportActiveTmuxSessions()
	}()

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
			fmt.Fprintln(out, "Exiting MARSHAL terminal workspace. Any durable session data is preserved.")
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

func onOff(on bool) string {
	if on {
		return "ON"
	}
	return "OFF"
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
	if w.repaint == nil {
		return
	}
	select {
	case w.repaint <- struct{}{}:
	default:
	}
}

func (w *Workspace) cancelCommand() {
	w.commandCancelMu.Lock()
	defer w.commandCancelMu.Unlock()
	if w.commandCancel != nil {
		w.commandCancel()
	}
}

// A direct PTY child takes exclusive stdin ownership while the workspace is
// suspended. Production control-centre sessions use tmux and stay asynchronous.
func (w *Workspace) directTerminalCommand(line string) bool {
	if tmux.IsInsideTmux() || w.terminal == nil || !w.terminal.IsTerminal() {
		return false
	}
	parts := strings.Fields(line)
	if len(parts) == 0 {
		return false
	}
	root := strings.ToLower(parts[0])
	switch root {
	case "/doctor":
		return len(parts) > 1 && oneOf(strings.ToLower(parts[1]), "codex", "provider")
	case "/resume":
		return len(parts) > 1 && !strings.HasPrefix(parts[1], "run:") && !strings.EqualFold(parts[1], "all")
	case "/review":
		return len(parts) != 2 || !strings.HasPrefix(parts[1], "ver-")
	case "/sandbox":
		return len(parts) > 1
	case "/marshal":
		return len(parts) == 2 && strings.EqualFold(parts[1], "chat")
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
