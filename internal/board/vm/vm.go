// Package vm is the Board's view model: everything the Board v2 screens show,
// as plain data. Renderers read a Board and never reach into the store or
// the runtime; collectors fill a Board from those sources. A zero value
// means "not known yet" and renders as a dash, so a screen can be drawn before
// every collector is wired.
package vm

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// Screen is which Board v2 layout is drawn.
type Screen string

const (
	ScreenReady    Screen = "ready"    // first open, no run yet
	ScreenPlanning Screen = "planning" // goal set, Marshal planning
	ScreenRunning  Screen = "running"  // command centre during a run
	ScreenDecision Screen = "decision" // a card that needs the owner sits over the Board
	ScreenPaused   Screen = "paused"   // a stop that needs one choice
	ScreenChat     Screen = "chat"     // the Marshal chat full screen (F11)
	ScreenSplit    Screen = "split"    // Marshal chat left, compact Board right
)

// Tone is the colour role of a value. Renderers map it to the theme.
type Tone string

const (
	ToneNone  Tone = ""
	ToneOK    Tone = "ok"
	ToneWarn  Tone = "warn"
	ToneBad   Tone = "bad"
	ToneInfo  Tone = "info"  // accent
	ToneMuted Tone = "muted" // faint
	ToneVio   Tone = "vio"   // review
)

// Board is one frame of data.
type Board struct {
	Home     HomeFacts `json:"-"`
	Settings settingscatalog.Snapshot
	// CurrentRunID identifies the displayed run for evidence reads only.
	CurrentRunID string
	// LastRun marks a finished result shown while waiting for a new goal.
	LastRun     bool
	Screen      Screen
	Now         time.Time
	Top         TopBar
	NowLine     NowLine
	Marshal     Marshal
	Repo        RepoStatus
	Plan        Plan
	Lanes       Lanes
	Tasks       []Task
	EarlierRuns []RunTasks

	Architecture *ArchitectureStatus
	// Waiting is why the run as a whole does not move (a pause, a lease,
	// admission); nil while it moves.
	Waiting *Waiting
	// Approvals is every approval of the run that awaits an answer or has
	// just expired, oldest first.
	Approvals []Approval
	Workers   []Worker
	Limits    []ProviderLimits
	Accounts  []AccountRoom // which account has room and which resets next, from Limits
	Inbox     Inbox
	Activity  []Event
	Steps     Steps
	Requests  []Request
	Chat      Chat
	Ready     Readiness
	Decision  *Decision         // non-nil: the decision card is shown over the Board
	OwnerTurn *DecisionIdentity // selected Manual turn, without a decision card
	Paused    *Paused           // non-nil: the paused card is shown
	Keys      []Key
	System    System
	Web       Web

	// CommandWaits lists saved owner commands waiting on a task review.
	CommandWaits         []string
	ManualAttemptRunning bool
	CommandFailure       string
	// The sequence distinguishes repeated commands with the same failure.
	CommandFailureSequence uint64
	// ProjectNotice waits until a page has shown it; its ID is empty when
	// there is none. The terminal has its own.
	ProjectNotice Notice

	// MarshalSays is the Marshal chat's last turn to the owner.
	MarshalSays MarshalSays
}

// DisplayRunID keeps the full RUN-<UnixNano> identifier minted by Marshal.
// Omit other text instead of shortening or repairing it into another scope.
func DisplayRunID(id string) string {
	digits, ok := strings.CutPrefix(id, "RUN-")
	if !ok || len(digits) > 19 {
		return ""
	}
	if _, err := strconv.ParseUint(digits, 10, 63); err != nil {
		return ""
	}
	return id
}

// RunTasks holds the tasks behind a collapsed row in the terminal Run view.
type RunTasks struct {
	ID    string
	Tasks []Task
}

// ArchitectureStatus describes the architecture review for the current goal.
type ArchitectureStatus struct {
	Revision      int64 `json:"revision"`
	Accepted      bool  `json:"accepted"`
	OwnerAccepted bool  `json:"ownerAccepted,omitempty"`
	// Requests counts the owner's unresolved requests to the Marshal on the
	// review, including one the Marshal is still answering.
	Requests int `json:"requests,omitempty"`
	// Withdrawn says why the review's revision can no longer be accepted
	// (its run was closed without delivering, for example); "" otherwise.
	Withdrawn string `json:"withdrawn,omitempty"`
}

// MarshalSays is the final text of the Marshal's last chat turn: assistant
// prose only, secrets redacted. Answered is set once someone wrote in the
// chat after it. A zero value: the Marshal has not said anything yet.
type MarshalSays struct {
	Text     string
	At       time.Time
	Answered bool
}

// Space is the bytes in use of a whole; a zero Total is unknown.
type Space struct{ Used, Total uint64 }

// System is the computer and the install the Board runs on: host load, the
// thermal guard, a newer release, whether MCP works. Figures are -1 when
// unknown.
type System struct {
	CPUPct, MemPct, DiskPct int
	TempC                   int
	Memory, Disk            Space
	LowDisk                 bool
	ThermalGuard            bool   // the thermal rule is active
	ThermalCap              int    // temporary lane cap the owner approved for the guard; 0 none
	Notice                  string // the host watcher's notice: "host: thermal guard · …"
	UpdateAvailable         string // tag of a newer release; "" none or not checked
	MCPFailed               bool
	MCPFailure              string
	// History is the gauges of the last minutes, the oldest first. Only the
	// Web Board has it.
	History []Gauge
}

// Gauge is what the host gauges showed at one time; -1 is unknown.
type Gauge struct {
	At                    time.Time
	CPUPct, MemPct, TempC int
}

// Notice is a sentence the owner is told once. ID names it when the page says
// that it was shown.
type Notice struct{ ID, Text string }

// Finalization is the phase of a run between integration and closing.
type Finalization string

const (
	FinalCheck    Finalization = "final_check"
	DeliveryReady Finalization = "delivery_ready"
	Delivering    Finalization = "delivering"
)

// TopBar is row 0 on every screen.
type TopBar struct {
	WorkMode           string
	ChooseWorkMode     bool
	Version            string
	Project            string
	Run                string // empty: no run
	State              string // RUNNING, PLANNING, READY, YOUR TURN, 2 PAUSED ...
	StateTone          Tone
	Finalization       Finalization
	Workers            int // building worker lanes
	Reviewing          int // active or queued reviews
	Built              int // hand-ins built and waiting for the owner (Manual, no review running)
	Failed             int // hand-ins whose check failed: the owner's call, not "built"
	Inbox              int
	Clock              time.Time
	ProviderHomeNotice string
}

func (t TopBar) WorkCounts() string {
	return fmt.Sprintf("%d building · %d reviewing", t.Workers, t.Reviewing)
}

// DoneCounts is the run's progress as the Board says it, from the same counts
// as WorkCounts. Tasks built and waiting for the owner are not "done": with
// none merged yet the progress reads "2 built · waiting for you" rather than
// "0/2 done". short is the form for a narrow bar.
func (t TopBar) DoneCounts(done, total int) (full, short string) {
	if t.Failed > 0 {
		// A task whose check failed is not "built, waiting": it is the owner's call.
		words := fmt.Sprintf("%d failed its check · your call", t.Failed)
		if t.Failed > 1 {
			words = fmt.Sprintf("%d failed their check · your call", t.Failed)
		}
		shortWords := fmt.Sprintf("%d failed", t.Failed)
		if t.Built > 0 {
			words = fmt.Sprintf("%d built · %s", t.Built, words)
		}
		if done == 0 {
			return words, shortWords
		}
		return fmt.Sprintf("%d/%d done · %s", done, total, words), fmt.Sprintf("%d/%d", done, total)
	}
	switch {
	case t.Built > 0 && done == 0:
		return fmt.Sprintf("%d built · waiting for you", t.Built), fmt.Sprintf("%d built", t.Built)
	case t.Built > 0:
		return fmt.Sprintf("%d/%d done · %d built · waiting for you", done, total, t.Built), fmt.Sprintf("%d/%d", done, total)
	}
	return fmt.Sprintf("%d/%d done", done, total), fmt.Sprintf("%d/%d", done, total)
}

// NowLine is row 1: what the Marshal does, what the work does, what is
// needed from the owner. FromYou is never empty: "nothing" is an answer.
type NowLine struct {
	ManualDelivered       bool
	ManualDeliveryChecked bool // final check confirmed for this run’s delivery
	VerificationNext      string
	// DeliveryBranch is the branch the run delivers to (its target), "" unknown.
	DeliveryBranch      string
	Marshal             string
	Work                string
	StallWaiting        string
	EarlierRuns         string
	FromYou             string
	FromYouArchitecture bool // the primary owner action opens Architecture
	FromYouOK           bool // true: nothing needed (green); false: owner action (yellow)
	// ChatAsked is set when FromYou is the Marshal's question in its chat:
	// its last turn ended asking the owner something and the chat's input
	// sits idle, so the answer is typed in the chat, not on a card.
	ChatAsked           bool
	ChatPrompt          string // provider dialog that must be answered in the terminal chat
	ChatStartup         string // terminal chat is holding input while its provider starts
	ChatQueued          bool   // an owner message is waiting to reach the chat
	ArchitecturePending bool   // the owner still needs to accept the architecture
	// NotDeliveredBranch is set when the run shown was closed without
	// delivering: the branch that holds its merged work, "" when nothing
	// was merged.
	NotDeliveredBranch string
	// NotDelivered says in full where the work of that run is, also when
	// nothing was merged; "" for any other run.
	NotDelivered string
}

// ChatAskedLine is FromYou while the Marshal waits on its question in chat.
const ChatAskedLine = "the Marshal asked you something in chat"

// Web is the Web Board's state, for the line that says where it is.
type Web struct {
	Running    bool // the server is up
	Opened     bool // the browser was opened on it
	NoDisplay  bool // no display here: the link must be opened by hand (/marshal web)
	LinkReused bool // the browser bearer was revoked after link reuse
}

// LimitReset is the planner's remaining percentage after a reported
// deadline, accounting for any tighter windows still in effect.
type LimitReset struct {
	At          time.Time `json:"at"`
	PercentLeft int       `json:"percentLeft"`
}

// Marshal is the Marshal pane and the Marshal segment of the top bar.
type Marshal struct {
	Provider      string // claude, codex, agy, opencode
	Model         string // as the provider names it
	ModelDefault  bool   // the live chat uses the provider's default model
	Effort        string // low, medium, high ... empty when the provider has none
	Connection    string // "ACP 2.17.0" or "direct"; empty where there is no choice
	InUse         bool
	Doing         string
	ContextPct    int // -1 unknown
	ContextUsed   int // tokens
	ContextWindow int
	Limit5hPct    int // -1 unknown; percent left
	WeeklyPct     int // -1 unknown; percent left
	Limit5hResets []LimitReset
	WeeklyResets  []LimitReset
	LimitsStale   bool
	ChatBound     bool
	InputClear    bool
	// InputKnown is set once the chat's input box was looked at; until
	// then the input is shown as nothing, neither clear nor waiting.
	InputKnown bool
	// Rate is output tokens per second of model time over the chat's last
	// RateSamples replies; nil when the provider did not report both.
	Rate        *float64
	RateSamples int
	// Answer is what the chat's last answer took.
	Answer TokenSplit
	// Turn is the times of the chat's newest turn; nil when they are not known.
	Turn *TurnTime
}

// Stage is one step of the plan pipeline.
type Stage struct {
	Name        string
	State       string // done, skipped (Manual: not asked for), current, todo, cancelled
	Note        string // "5/12", "6m"
	ReviewReady bool   // a saved architecture proposal is waiting for Accept
}

// Plan is the Plan pane.
type Plan struct {
	Title                        string // "12 tasks · 18 requirements"
	Goal                         string // the goal the shown run works on, "" before a run
	Accepted                     string // "accepted rev 1 · 18:52"
	Stages                       []Stage
	Done, Active, Waiting, Total int
	ETA                          time.Duration // 0 unknown
	Throughput                   []int         // merges per 5 minutes, oldest first
	MergedPerHr                  int
	Reworked                     int
	Tokens                       int64
	TokensKnown                  bool
}

// Lane is one worker lane, from heartbeats.
type Lane struct {
	Name       string // claude-1
	Provider   string
	Model      string
	Effort     string // the effort its task's worker runs with, "" for the provider's own
	Task       string // "T03 sub-view external links" or "review T02 (by agy-1)"
	Step       string // editing, tests, reviewing
	Reviewing  bool
	Elapsed    time.Duration
	LastSignal time.Duration // since the last heartbeat; Stale beyond 60s
	Stale      bool
	Selected   bool
	// Process (starting, live, exited, unverifiable) and Turn (working, at_rest,
	// gone, unknown) are what Marshal can verify of a heartbeat worker,
	// empty for a window. ModelWait is how long it has waited on its model.
	Process, Turn string
	ModelWait     time.Duration
	Note          string // why the worker cannot be verified, or waits long
	// Signal is the lane's last worker signal as observed; Waiting is why
	// the lane does not move, nil while it works.
	Signal  Signal
	Waiting *Waiting
	// Rate is output tokens per second of model time of the lane's last
	// finished task; nil when the provider did not report both.
	Rate *float64
	LaneActivity
}

// Signal states. Quiet is known quiet past a minute (amber); stale is a
// heartbeat that stopped (red); unverifiable is a worker Marshal cannot see,
// which is never shown as exited; exited is a confirmed exit.
const (
	SignalLive         = "live"
	SignalQuiet        = "quiet"
	SignalStale        = "stale"
	SignalUnverifiable = "unverifiable"
	SignalExited       = "exited"
	SignalNone         = "none" // no heartbeat to read: a worker window, or a worker that just started
)

// Signal is a lane's last worker signal. At is when it was observed (zero:
// none observed), so a page can tick its age itself; Label says what the
// state means in plain words.
type Signal struct {
	At    time.Time
	State string
	Label string
}

// Wait codes: why a run, task, lane, review or approval waits. A wait with
// no known cause is WaitUnknown and still names its Source and Inspect.
const (
	WaitPause          = "pause"
	WaitLease          = "lease"
	WaitAdmission      = "admission"
	WaitDependency     = "dependency"
	WaitOverlap        = "overlap"
	WaitProvider       = "provider"
	WaitCapacity       = "capacity"
	WaitSignal         = "signal"
	WaitReviewRole     = "review_role"
	WaitReviewQueue    = "review_queue"
	WaitReviewProvider = "review_provider"
	WaitVerification   = "verification"
	WaitOwner          = "owner"
	WaitAuthority      = "approval_authority"
	WaitExpiry         = "approval_expiry"
	WaitUnknown        = "unknown"
)

const SourceHandInReview = "hand-in review"

// Waiting is why something waits. BlockerID is what it waits on (a task,
// an approval) when one is known; RetryAt is the earliest it may move again
// (zero unknown); Source is where the reason was read; Inspect is where to
// look or answer ("/marshal status", "Inbox", a command).
type Waiting struct {
	Code, Label, BlockerID string
	RetryAt                time.Time
	Source, Inspect        string
}

// Approval is one approval that awaits an answer. Awaiting is who can
// answer it (owner or marshal); Status is requested, expired or superseded;
// Reason is redacted. Actions are the bound answers the owner can give, as
// commands, and are empty when the row cannot be answered (expired,
// superseded, or the Marshal's to answer). Destination says where it is
// answered.
type Approval struct {
	ID, TaskID, Awaiting string
	CreatedAt, ExpiresAt time.Time
	Status, Reason       string
	Destination, Command string
	Actions              []Key
	Waiting              *Waiting
}

// Lanes is the Lanes pane.
type Lanes struct {
	Items  []Lane
	Limits string // "limit claude 4 · agy 4 · total 12"
	// Max is the most workers that can run at once on the open tasks: all
	// providers together, or the limits of those that build them; 0 unknown.
	Max int
}

// Task is one plan task row.
type Task struct {
	Returns                            int
	Starts                             int // how often a worker was started for it
	ManualAttempts                     []marshal.ManualAttempt
	ID, Title, Files, Writer, Reviewer string
	State                              string // merged, review, building, waiting
	Note                               string // "waits T03"
	// Check is "check not run: <reason>" (TaskCheck.Line), "" when it ran.
	Check string
	// Provider is the retry or capacity notice of its worker, "" for none.
	Provider string
	// Waiting is why the task does not move; nil while it builds or is done.
	Waiting *Waiting
	// ReviewWait gives the owner the choices for a requested hand-in review.
	ReviewWait   *ReviewWait
	ReviewQueued bool
	// Model and Effort are what the task's worker (Writer) runs with: the
	// owner's choice for the task, or the provider default its build used.
	// Empty when none is chosen: the provider's own applies.
	Model, Effort string
}

type ReviewWait struct {
	Description string   `json:"description"`
	Providers   []string `json:"providers,omitempty"`
	// Again says the review only has to be ordered again: it was stopped, and
	// no provider refused it.
	Again      bool   `json:"again,omitempty"`
	RunID      string `json:"runId,omitempty"`
	Merge      bool   `json:"merge,omitempty"`
	Historical bool   `json:"historical,omitempty"`
}

// WriterWords is the task's worker as a card shows it: provider, model and
// effort, the unset parts left out.
func (t Task) WriterWords() string {
	return strings.Join(strings.Fields(t.Writer+" "+t.Model+" "+t.Effort), " ")
}

// Worker is one provider row of the Workers pane.
type Worker struct {
	Provider  string
	Glyph     string
	LeftPct   int    // -1 unknown
	Tag       string // "4 lanes", "spare", "in use", "not installed"
	TagTone   Tone
	Detail    string // model or "wk 11%"
	SignedIn  bool
	Installed bool
	Reason    string // plain cause when not usable: "not signed in: run agy once"
	// FirstRun is the provider's row of the first-run screen: its sign-in
	// state and, when it is not signed in or not installed, how to fix that.
	// Both surfaces print it as it is.
	FirstRun string
	Facts    *ProviderFacts
}

type ProviderFacts struct {
	Installation string
	Version      string
	SignIn       string
	AuthSource   string
	VerifiedAt   time.Time
	VerifiedTill time.Time
}

// LimitState is whether the dispatcher sends a provider work, as its limits
// and sign-in say.
type LimitState string

const (
	LimitUsable       LimitState = "usable"        // takes work: the model it runs has limit left, or its limit is not reported
	LimitOut          LimitState = "out"           // the model it runs has no limit left, or the provider reported a limit
	LimitNotSignedIn  LimitState = "not signed in" // installed, but its CLI is signed out
	LimitNotChecked   LimitState = "not checked"   // not checked yet, or a check is running
	LimitNotInstalled LimitState = "not installed" // its CLI is not on PATH
)

// ProviderLimits is one provider's limits, one row per family and window,
// and its dispatch state with the rows that decide it.
type ProviderLimits struct {
	Provider string
	Model    string // the model id its workers run, which picks the rows that apply; "" unknown
	State    LimitState
	Reason   string // the plain cause of State; "" when usable and nothing to add
	Rows     []LimitRow
	Account  string
	Label    string // the account for a person ("~/.codex-2"); "" when the provider has one
	Plan     string // the account's plan ("Team"); "" not reported locally
	Email    string // the account email, already masked ("dev…@example.com")
	Dispatch bool   // the account Marshal's workers run with
	From     string
	AsOf     time.Time
	ReadAt   time.Time
	Err      string
	Stale    bool
	// ResetCredits is how many limit resets the account can still use; nil
	// when the provider did not say, which is not zero.
	ResetCredits *int
	// UsageAllowed is whether the provider says ordinary use is allowed now;
	// nil when it did not say.
	UsageAllowed *bool
	// OnlyAccount is set when the provider has no other account: then no
	// surface names this one.
	OnlyAccount bool
}

// LimitRow is one limit window as the provider reported it. Nothing is
// estimated: a limit the provider does not report has PercentLeft -1 and a
// Source that says so, and draws no bar.
type LimitRow struct {
	Family      string    // model family the limit covers ("Claude and GPT"); "" for every model
	Window      string    // "5h", "weekly" or another length ("90m"); "" when not reported
	PercentLeft int       // -1 not reported or unknown
	ResetsAt    time.Time // with its date; zero unknown
	ObservedAt  time.Time // when the provider wrote the figure; zero unknown
	Source      string    // "codex session log", "agy /usage", "agy models", "not reported by the CLI", "not checked"
	Drives      bool      // this row decides State: the tightest window of the model the provider runs, or one at 0%
	Label       string
	OtherModel  bool // this window does not apply to the provider row’s model
	ExactLeft   *float64
	Duration    time.Duration
	NotStarted  bool
}

// LimitReached is what every surface says of a provider with no limit left:
// the desktop headline, the phone summary and the terminal views.
const LimitReached = "Limit reached"

// ProviderHeadline is the one reading of a provider's limits that every
// surface shows: the Web Board header and Team badge, the phone summary and
// the terminal views.
type ProviderHeadline struct {
	Words       string       // "Gemini · 5h 80% · weekly 69% left", "Limit reached · resets at Nov 26 09:32", or why nothing is known
	Phone       string       // the phone summary: "agy weekly 69% left", "codex Limit reached", "claude ?"
	Spent       []SpentGroup // every window at 0% that has yet to reset, whichever group it belongs to
	Row         int          // index in Rows of the tightest window; -1 when none is known
	PercentLeft float64      // of that window; -1 when none is known
	Limited     bool         // the provider has no limit left for the model groups Marshal would use
	Stale       bool         // the reading is old, failed, or its tightest window has reset since
}

// SpentGroup names one spent window with its reset time: "Claude and GPT
// weekly spent, resets Nov 26 09:32".
type SpentGroup struct {
	Row  int // index in Rows
	Text string
}

// Headline is the provider's headline at now. It is the tightest window
// (lowest percent left) among the model groups Marshal would use for the
// provider: the rows not marked OtherModel. A window of another group never
// decides it, but every spent window is named in Spent with its reset time,
// even while another group has limit left. A window that reached 0% and has
// not reset gates work, stale or not; one whose reset time has passed no
// longer counts as spent.
func (l ProviderLimits) Headline(now time.Time) ProviderHeadline {
	h := ProviderHeadline{Row: -1, PercentLeft: -1}
	bestExpired := false
	for i, row := range l.Rows {
		pct := row.left()
		if pct < 0 {
			continue
		}
		expired := row.expired(now)
		if pct == 0 && expired {
			continue
		}
		if pct == 0 {
			h.Spent = append(h.Spent, SpentGroup{Row: i, Text: row.spentText(now)})
		}
		if row.OtherModel {
			continue
		}
		tighter := h.Row < 0 || bestExpired && !expired
		if !tighter && bestExpired == expired {
			best := l.Rows[h.Row].ResetsAt
			earlier := !row.ResetsAt.IsZero() && (best.IsZero() || row.ResetsAt.Before(best))
			tighter = pct < h.PercentLeft || pct == h.PercentLeft && earlier
		}
		if tighter {
			h.Row, h.PercentLeft, bestExpired = i, pct, expired
		}
	}
	spent := h.Row >= 0 && !bestExpired && h.PercentLeft == 0
	h.Limited = spent || l.State == LimitOut
	h.Stale = h.Row >= 0 && (bestExpired || l.Stale || l.Err != "")
	switch {
	case h.Limited:
		h.Words = LimitReached
		if spent && !l.Rows[h.Row].ResetsAt.IsZero() {
			h.Words += " · resets at " + limitResetClock(l.Rows[h.Row].ResetsAt, now)
		}
	case h.Row < 0:
		h.Words = "Limits unknown"
		for _, row := range l.Rows {
			if row.left() < 0 && row.Source != "" {
				h.Words = row.Source
				break
			}
		}
	default:
		h.Words = l.windowWords(h.Row, now)
	}
	if h.Stale {
		h.Words += " · Stale"
	}
	switch {
	case h.Limited:
		h.Phone = l.Provider + " " + LimitReached
	case h.Row >= 0:
		window := limitWindowName(l.Rows[h.Row].Window)
		h.Phone = strings.TrimSpace(l.Provider+" "+window) + " " + limitLeftText(h.PercentLeft) + " left"
	default:
		h.Phone = l.Provider + " ?"
	}
	return h
}

// windowWords is the windows of the tightest row's group on one line: "5h
// 58% · weekly 71% left", led by the group's name when it has one.
func (l ProviderLimits) windowWords(best int, now time.Time) string {
	family := l.Rows[best].Family
	byWindow := map[string]float64{}
	var names []string
	for _, row := range l.Rows {
		pct, name := row.left(), limitWindowName(row.Window)
		if row.OtherModel || pct < 0 || row.expired(now) || row.Family != family || name == "" {
			continue
		}
		if old, ok := byWindow[name]; !ok {
			names = append(names, name)
			byWindow[name] = pct
		} else if pct < old {
			byWindow[name] = pct
		}
	}
	if len(names) == 0 {
		return l.Rows[best].label() + " " + limitLeftText(l.Rows[best].left()) + " left"
	}
	rank := func(name string) int {
		switch name {
		case "5h":
			return 1
		case "weekly":
			return 2
		case "30d":
			return 3
		}
		return 9
	}
	sort.SliceStable(names, func(i, j int) bool {
		if rank(names[i]) != rank(names[j]) {
			return rank(names[i]) < rank(names[j])
		}
		return names[i] < names[j]
	})
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+" "+limitLeftText(byWindow[name]))
	}
	text := strings.Join(parts, " · ") + " left"
	if family != "" {
		return family + " · " + text
	}
	return text
}

// left is the percent the window has left, with the provider's precision
// when it gave one; -1 when it is not reported.
func (r LimitRow) left() float64 {
	if r.ExactLeft != nil {
		if *r.ExactLeft >= 0 && *r.ExactLeft <= 100 {
			return *r.ExactLeft
		}
		return -1
	}
	if r.PercentLeft < 0 {
		return -1
	}
	return float64(r.PercentLeft)
}

// expired reports whether the window's reset time has passed: its figure is
// then from the period before.
func (r LimitRow) expired(now time.Time) bool {
	return !r.ResetsAt.IsZero() && !r.ResetsAt.After(now)
}

// label names the window: its own label, else its group and length.
func (r LimitRow) label() string {
	if r.Label != "" {
		return r.Label
	}
	if name := strings.TrimSpace(r.Family + " " + limitWindowName(r.Window)); name != "" {
		return name
	}
	return "Usage window"
}

// spentText is "Claude and GPT weekly spent, resets Nov 26 09:32".
func (r LimitRow) spentText(now time.Time) string {
	name := strings.TrimSpace(r.Family + " " + limitWindowName(r.Window))
	if name == "" {
		name = r.label()
	}
	if r.ResetsAt.IsZero() {
		return name + " spent"
	}
	return name + " spent, resets " + limitResetClock(r.ResetsAt, now)
}

// limitWindowName is a window's length in plain units: "wk" and "10080m" are
// "weekly", "300m" is "5h", "43200m" is "30d"; never a count of minutes.
func limitWindowName(window string) string {
	if window == "wk" {
		return "weekly"
	}
	minutes, ok := strings.CutSuffix(window, "m")
	n, err := strconv.Atoi(minutes)
	if !ok || err != nil || n <= 0 {
		return window
	}
	switch {
	case n == 10080:
		return "weekly"
	case n >= 1440 && n%1440 == 0:
		return strconv.Itoa(n/1440) + "d"
	case n >= 60 && n%60 == 0:
		return strconv.Itoa(n/60) + "h"
	}
	return window
}

// limitLeftText is a percent left as the page writes it: whole, with one
// decimal under 10 when the provider gave one, "<0.1%" for a trace.
func limitLeftText(pct float64) string {
	whole := float64(int(pct))
	switch {
	case pct > 0 && pct < 0.05:
		return "<0.1%"
	case pct < 10 && pct != whole:
		return strconv.FormatFloat(pct, 'f', 1, 64) + "%"
	}
	return strconv.Itoa(int(whole)) + "%"
}

// limitResetClock is when a window resets in the owner's words: the time of
// day when that is today ("14:32"), the date and the time on any other day
// ("Nov 26 09:32").
func limitResetClock(at, now time.Time) string {
	at = at.In(now.Location())
	if y, m, d := at.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return at.Format("15:04")
	}
	return at.Format("Jan 2 15:04")
}

// Inbox is the Inbox pane.
type Inbox struct {
	Selected   string   // Web ID of the row shown as the decision
	Beside     []string // titles of the waiting cards that have no line here
	BesideRefs []string // per title, the key of its decision
	BesideOpen []string // Web decision IDs aligned with Beside
	Fallback   bool     `json:"-"` // synthetic row for the current owner turn
	Open       []string // Web decision IDs aligned with Lines
	Inspecting bool
	Setup      bool // the first line only says a program is missing, as the first-use card does
	Count      int
	Lines      []string // empty: "Nothing waits for you."
	Next       string
	Refs       []string // per line, what a click on it reaches ("" for nothing); the collector's own ids
}

// Event is one Activity row. Equal events within a window fold into one with Count.
type Event struct {
	At     time.Time
	Kind   string // merge, review, signal, plan, arch, memory, note, error
	Text   string
	Detail string
	Tone   Tone
	Count  int // >1 shows ×N
	Last   time.Time
	// ID names the event of the run that the row, or the first of its folded
	// rows, shows; Task and Branch are the task it is about and that task's
	// branch. All are "" for a note of the Board, and Branch is "" while it is
	// not known.
	ID, Task, Branch string
}

// Step is one Marshal step taken from its tool calls.
type Step struct {
	At   time.Time
	Kind string // read, check, draft, assign, start
	Text string
}

// Steps is the Marshal steps pane.
type Steps struct {
	Items []Step
	Quiet time.Duration // since the last tool call
	Model string        // the model planning runs on
}

// Request is one request the Board sent to the Marshal chat.
type Request struct {
	Sent    time.Time
	What    string
	Answer  string // allow, decline, pending, expired
	Latency time.Duration
	Tone    Tone
}

// Chat is the Marshal chat state.
type Chat struct {
	Bound      bool
	Restarts   int
	ReboundAt  time.Time
	Resent     int
	InputClear bool
	InputKnown bool // InputClear means something only when set
	Answered   int
	Stage      string
	Error      string
}

// Check is one readiness row.
type Check struct {
	Mark  string // ok, warn, bad
	Label string
	Text  string
	Tag   string
	Hint  string // second line under a warning
}

// Readiness is the first-open checklist.
type Readiness struct {
	SessionLabel string
	Checks       []Check
	Ready, Total int
	TelemetryOn  bool
	TelemetryAsk bool
	Defaults     [][2]string
	Checked      time.Time // when the checks last ran; zero: not yet
	Actions      []Key     // buttons under the checks: fixes before ⏎, ⏎ the main one, then the rest
}

// Node is one part on the decision card's architecture sketch.
type Node struct {
	Name, Sub string
	Changed   bool
}

// DecisionIdentity names read-only evidence. Revision ties a decision to
// its card. A Manual turn instead comes from the same snapshot as Home.
type DecisionIdentity struct {
	Revision, RunID, TaskID, AttemptID, ResultID string
}

// Decision is the card over the Board when the owner must act.
type Decision struct {
	Identity     *DecisionIdentity
	Resume       bool   // this decision is the prerequisite for continuing a pause
	Binding      string // opaque lifecycle binding for owner actions
	Kind         string // architecture, plan, inbox, ask, requirements, change, next, guard, old-workers, worker-limit: what the card decides
	Title        string // "Accept architecture · rev 1"
	Corner       string // the card's top-right note; empty: "esc later"
	Summary      string
	ChangedNote  string
	Nodes        []Node
	Lines        []CardLine // what the owner reads before deciding, under the summary
	Link         string     // shown when no browser could open
	NoDisplay    bool
	SelfApproval string // non-empty: the Marshal tried to approve for the owner
	Actions      []Key
	Refs         []string // per action, what a click on it reaches ("" for its key); the collector's own ids
	Links        []Link   // arrows between Nodes on the sketch (4 per row)
	// Revision is the bound identity of what the card decides: a typed
	// choice must name it, and a changed card has a new one.
	Revision string
	// Choices are the card's actions by typed id, each with the key that
	// presses it on the terminal Board.
	Choices []Choice
	// Plan is the drafted plan the card approves, nil for other cards.
	Plan *PlanPreview

	AnswerPending bool // a saved answer is awaiting delivery
	MemoryRequest bool `json:"-"` // selected inbox request is a memory offer
	UncountedGate bool `json:"-"` // sent or upcoming gate, excluded by waitingGates
}

// Choice is one action of a decision card: ID is the typed action
// ("change.keep", "plan.approve", "card.choose"), Value what it chooses
// ("ask:3", "deny"), Key the terminal key and Local set when it only changes
// what the page shows (a comment box, the plan text).
type Choice struct {
	ID, Value, Key, Label string
	Local                 bool
}

// PlanPreview is a drafted plan as the owner reads it before approving:
// its tasks with their exact checks, and the digest an approval binds.
type PlanPreview struct {
	ID      string
	Version int64
	Digest  string
	Tasks   []PlanTask
}

// PlanTask is one task of a plan preview.
type PlanTask struct {
	ID, Title string
	DependsOn []string
	Files     []string
	Criteria  []string
	Checks    []string
}

// CardLine is one row of a card's content: a requirement line ("a", "scope",
// its text, "· its source"), a question, a changed file. Text wraps; Note is
// drawn dim after it when it fits.
type CardLine struct {
	Key, Label string
	Text, Note string
	Tone       Tone   // the text's colour; ToneMuted for a blank
	Ref        string // what a click on the row reaches, "" for nothing; the collector's own id
}

// Link is one arrow between two Nodes of the decision sketch, by index.
// Only neighbours in a row or a column are drawn.
type Link struct {
	From, To int
	Both     bool // ◀─▶ rather than ──▶
	Changed  bool // dashed: the goal changes this link
}

// PausedTask is one task a stop paused.
type PausedTask struct{ Title, Progress, Kept string }

// Paused is the one-choice recovery card.
type Paused struct {
	Revision         string // the exact recovery action the terminal drew
	AmendedPlanReady bool
	Binding          string // exact review shown when the card offers N/A acceptance
	Kind             string // quota, auth, orphan, timeout, lease, interrupted, stalled, stopped, other
	Title            string // "Paused · agy Gemini 5h limit"
	Resets           string
	Cause            string
	Tasks            []PausedTask
	Will             string // what Enter does; a second line after "\n" is drawn dim
	Actions          []Key
	Room             string // under Providers: whether the fallback has room for the moved work
	Run              string // under the Run bar: "6 lanes running · no other stops"
}

// Key is one key hint.
type Key struct{ Key, Label string }
