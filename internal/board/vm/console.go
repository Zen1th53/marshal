package vm

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/usage"
)

// Console is derived from one snapshot. Attention selects existing detail on
// that same Board, never an action, a revision or authority to answer.
type Console struct {
	Mode      marshal.WorkMode
	Run       RunState
	Attention *Attention
	Status    ConsoleStatus
}

type RunState string

const (
	RunReady         RunState = "ready"
	RunPlanning      RunState = "planning"
	RunWorking       RunState = "working"
	RunNeedsYou      RunState = "needs-you"
	RunPaused        RunState = "paused"
	RunLimitPaused   RunState = "limit-paused"
	RunBlocked       RunState = "blocked"
	RunFailed        RunState = "failed"
	RunCancelled     RunState = "cancelled"
	RunUndelivered   RunState = "not-delivered"
	RunDoneChecked   RunState = "done-checked"
	RunDoneUnchecked RunState = "done-unchecked"
)

type AttentionKind string

const (
	AttentionDecision AttentionKind = "decision"
	AttentionPause    AttentionKind = "pause"
	AttentionChat     AttentionKind = "chat"
	AttentionApproval AttentionKind = "approval"
	AttentionInbox    AttentionKind = "inbox"
	AttentionOwner    AttentionKind = "owner"
)

type Attention struct {
	Kind      AttentionKind
	Remaining *int // nil when sources may overlap
}

// Waiting is how many things wait for the owner, the selected one included.
// Every surface that shows this count takes it from here. exact is false when
// the sources may overlap: at least n things wait then.
func (a *Attention) Waiting() (n int, exact bool) {
	switch {
	case a == nil:
		return 0, true
	case a.Remaining == nil:
		return 1, false
	}
	return *a.Remaining + 1, true
}

// OwnerAttention is what waits for the owner in this frame, nil for nothing.
// Right after a step a frame can still name the owner while its own words say
// that nothing waits; the Web Board leaves that out too.
func OwnerAttention(b Board, c Console) *Attention {
	a := c.Attention
	if a == nil {
		return nil
	}
	words := ""
	switch a.Kind {
	case AttentionChat:
		if words = b.NowLine.ChatPrompt; words == "" {
			words = b.NowLine.FromYou
		}
	case AttentionOwner:
		words = b.NowLine.FromYou
	case AttentionInbox:
		words = b.Inbox.Next
		if len(b.Inbox.Lines) > 0 {
			words = b.Inbox.Lines[0]
		}
	default:
		return a
	}
	if words == "" && a.Kind != AttentionInbox && b.Waiting != nil {
		words = b.Waiting.Label
	}
	words = strings.TrimSuffix(strings.TrimSpace(words), ".")
	if strings.EqualFold(words, "nothing") || words == "" && b.OwnerTurn == nil {
		return nil
	}
	return a
}

type TaskProgress struct {
	Done, Total   int
	Built, Failed int
}

// ConsoleStatus distinguishes missing measurements from measured zero.
// Engine, model, clock and provider details remain on Marshal, Top and Limits.
type ConsoleStatus struct {
	Tasks      *TaskProgress
	ContextPct *int
	// Tokens is the context size of the Marshal chat's last turn.
	Tokens *int64
	// Answer is what the Marshal chat's last answer took (TokenSplitText).
	Answer string `json:",omitempty"`
	// Repo is the project's checkout; nil when the branch is not known.
	Repo *RepoStatus `json:",omitempty"`
	// Rate is the Marshal chat's speed as RateFigure gives it.
	Rate *int `json:",omitempty"`
	// Turn is how long the Marshal chat's newest turn runs, or took.
	Turn           *TurnTime     `json:",omitempty"`
	Limits         *LimitsStatus `json:",omitempty"`
	Resets         *ResetsStatus `json:",omitempty"`
	LimitsStale    bool
	ThermalGuard   bool
	CoreCopyNotice string `json:",omitempty"`
}

// LimitsStatus is the limits element at its three widths (LimitsText).
type LimitsStatus struct {
	Full, Medium, Short string
	Stale               bool
	// Timed is whether Full has a reset time in it. The other two never do.
	Timed bool
	// Reset5h and ResetWk are the times Full counts down to, so a client can
	// keep the countdown moving; zero when Full has none for that window.
	Reset5h, ResetWk time.Time
}

// ResetsStatus is the resets element at its three widths (ResetsText).
type ResetsStatus struct {
	Full, Medium, Short string
	Tone                Tone
	// BesideLimits replaces the texts above while the limits element is on
	// the line at a width that has a reset time, so that no time is written
	// twice; nil hides the element there.
	BesideLimits *ResetsBeside
	// At is the one time these texts count down to; zero when they have none.
	At time.Time
}

// ResetsBeside is the resets element next to a limits element with a time.
type ResetsBeside struct {
	Full, Medium, Short string
	Tone                Tone
}

func ProjectConsole(b Board) Console {
	var c Console
	if mode := marshal.WorkMode(b.Top.WorkMode); !b.Top.ChooseWorkMode && (mode == marshal.WorkModeAuto || mode == marshal.WorkModeManual) {
		c.Mode = mode
	}
	c.Attention = consoleAttention(b)
	c.Run = consoleRun(b, c.Attention)
	if b.Plan.Total > 0 && b.Plan.Done >= 0 && b.Plan.Done <= b.Plan.Total {
		c.Status.Tasks = &TaskProgress{
			Done: b.Plan.Done, Total: b.Plan.Total,
			Built: b.Top.Built, Failed: b.Top.Failed,
		}
	}
	if b.Marshal.ContextUsed > 0 {
		tokens := int64(b.Marshal.ContextUsed)
		c.Status.Tokens = &tokens
	}
	c.Status.Answer = TokenSplitText(b.Marshal.Answer)
	if b.Repo.Branch != "" {
		repo := b.Repo
		c.Status.Repo = &repo
	}
	c.Status.Rate = RateFigure(b.Marshal.Rate)
	if t := b.Marshal.Turn; t != nil && !t.StartedAt.IsZero() {
		c.Status.Turn = t
	}
	c.Status.Limits, c.Status.Resets = limitsStatus(b)
	if pct := b.Marshal.ContextPct; b.Marshal.ContextWindow > 0 && pct >= 0 && pct <= 100 {
		c.Status.ContextPct = &pct
	}
	c.Status.LimitsStale = b.Marshal.LimitsStale
	c.Status.ThermalGuard = b.System.ThermalGuard
	c.Status.CoreCopyNotice = b.Home.ChangedCoreCopy.Notice()
	return c
}

// RateFigure is a speed in whole tokens per second; 0 is a measured speed
// below one, shown as "<1". It is nil when there is no speed to show: none
// was measured, or the figure cannot be one.
func RateFigure(rate *float64) *int {
	if rate == nil || !(*rate > 0 && *rate < 1e6) { // NaN fails both
		return nil
	}
	n := 0
	if *rate >= 1 {
		n = int(math.Round(*rate))
	}
	return &n
}

// RepoStatus is the project's checkout as the status line shows it. A nil
// figure is not known.
type RepoStatus struct {
	Branch string
	// Dirty is how many paths differ from the last commit, new files included.
	Dirty *int
	// Added and Removed are the lines that differ in the files git tracks.
	Added, Removed *int
	// PullRequest is the number of the branch's open pull request, 0 when none
	// is known.
	PullRequest int
}

// TokenSplit is what one answer took, by the provider's own count. Input leaves
// out what came from the provider's cache and what went into it. A nil figure
// is not known.
type TokenSplit struct {
	Input, CacheRead, CacheWrite, Output *int64
}

// TokenSplitText is "in 40k · cache 32k · out 6k"; empty while the provider
// gives no input figure, because the output alone is no split.
func TokenSplitText(s TokenSplit) string {
	if s.Input == nil {
		return ""
	}
	parts := []string{"in " + TokenCount(*s.Input)}
	if s.CacheRead != nil || s.CacheWrite != nil {
		var cache int64
		for _, n := range []*int64{s.CacheRead, s.CacheWrite} {
			if n != nil {
				cache += *n
			}
		}
		parts = append(parts, "cache "+TokenCount(cache))
	}
	if s.Output != nil {
		parts = append(parts, "out "+TokenCount(*s.Output))
	}
	return strings.Join(parts, " · ")
}

// TokenCount is 812, 12.3k, 200k or 1.2M.
func TokenCount(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	unit, step := "k", int64(100)
	if n >= 999950 {
		unit, step = "M", 100000
	}
	tenths := (n + step/2) / step
	return strings.TrimSuffix(fmt.Sprintf("%d.%d", tenths/10, tenths%10), ".0") + unit
}

// ContextPercent is how full a context window of size tokens is, rounded to the
// nearest percent on every surface.
func ContextPercent(used, size int64) int {
	if used <= 0 || size <= 0 {
		return 0
	}
	return int(min(100, (200*used+size)/(2*size)))
}

// TurnTime is the times of one turn. A zero EndedAt means that it still runs.
type TurnTime struct {
	StartedAt, EndedAt time.Time
	// FirstWords is how long the first words of the answer took; nil while
	// none came, or when that was not measured.
	FirstWords *time.Duration
}

// Took is how long the turn runs at now, or took, in whole seconds. Each time
// is cut to its second first, so that a client with the frame's times counts
// the same.
func (t TurnTime) Took(now time.Time) time.Duration {
	if !t.EndedAt.IsZero() {
		now = t.EndedAt
	}
	return max(0, now.Truncate(time.Second).Sub(t.StartedAt.Truncate(time.Second)))
}

// TurnText is the turn element with the first words, and without them.
func TurnText(t TurnTime, now time.Time) (full, short string) {
	short = turnLength(t.Took(now))
	if words := FirstWordsText(t.FirstWords); words != "" {
		return short + " · " + words, short
	}
	return short, short
}

// FirstWordsText says how long the first words took; empty when unknown.
func FirstWordsText(d *time.Duration) string {
	switch {
	case d == nil || *d < 0:
		return ""
	case *d < time.Minute:
		// Rounded down like the seconds beside it: never longer than the turn.
		return fmt.Sprintf("first words %d.%ds", *d/time.Second, *d%time.Second/(100*time.Millisecond))
	}
	return "first words " + turnLength(*d)
}

// turnLength is 5s, 1m 05s or 1h 02m 05s.
func turnLength(d time.Duration) string {
	h, m, s := int(d/time.Hour), int(d%time.Hour/time.Minute), int(d%time.Minute/time.Second)
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %02dm %02ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm %02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

// StatusNow is the time the status line counts from. Whole seconds, so that
// a client that has the frame's own times gets the same countdown.
func (b Board) StatusNow() time.Time {
	return b.Now.Truncate(time.Second)
}

// limitsStatus is the limits and resets elements for the provider the
// Marshal runs on; nil when nothing is known.
func limitsStatus(b Board) (*LimitsStatus, *ResetsStatus) {
	m := b.Marshal
	if m.Provider == "" || b.Now.IsZero() {
		return nil, nil
	}
	now := b.StatusNow()
	// The account the Marshal runs on.
	var account ProviderLimits
	for _, l := range b.Limits {
		if l.Provider == m.Provider && (l.Dispatch || account.Provider == "") {
			account = l
			if l.Dispatch {
				break
			}
		}
	}
	signedOut := account.State == LimitNotSignedIn || account.State == LimitNotInstalled
	var limits *LimitsStatus
	if !signedOut {
		m.LimitsStale = m.LimitsStale || account.Stale || account.Err != "" ||
			!account.AsOf.IsZero() && now.Sub(account.AsOf) >= usage.FreshFor
		full, timed := LimitsText(m, account.Rows, StatusFull, now, false)
		if full != "" {
			limits = &LimitsStatus{Full: full, Stale: m.LimitsStale, Timed: timed}
			limits.Medium, _ = LimitsText(m, account.Rows, StatusMedium, now, false)
			limits.Short, _ = LimitsText(m, account.Rows, StatusShort, now, false)
			shown := func(window string, left int, resets []LimitReset) time.Time {
				at, passed := plannerReset(account.Rows, window, left, resets, now)
				if passed || left < 0 || left > 100 {
					return time.Time{}
				}
				return at
			}
			limits.Reset5h = shown("5h", m.Limit5hPct, m.Limit5hResets)
			limits.ResetWk = shown("weekly", m.WeeklyPct, m.WeeklyResets)
		}
	}

	// From the readings, not from Board.Accounts: a kept Board can be shown
	// again at a later time.
	accounts := Accounts(b.Limits, now)
	group := accountGroup(accounts, m.Provider)
	if len(group) == 0 || len(group) == 1 && signedOut {
		return limits, nil
	}
	texts := func(limitsTimed bool) (r ResetsBeside) {
		r.Full, r.Tone = ResetsText(accounts, m.Provider, limitsTimed, StatusFull, now, false)
		r.Medium, _ = ResetsText(accounts, m.Provider, limitsTimed, StatusMedium, now, false)
		r.Short, _ = ResetsText(accounts, m.Provider, limitsTimed, StatusShort, now, false)
		return r
	}
	alone, beside := texts(false), texts(true)
	if alone.Full == "" {
		return limits, nil
	}
	resets := &ResetsStatus{Full: alone.Full, Medium: alone.Medium, Short: alone.Short, Tone: alone.Tone}
	if beside.Full != "" {
		resets.BesideLimits = &beside
	}
	if len(group) == 1 {
		resets.At = group[0].nextReset()
	}
	for _, a := range group {
		if len(group) > 1 && a.ResetsNext {
			resets.At = a.ReturnsAt
		}
	}
	return limits, resets
}

// CoreCopy identifies a project mirror reported as changed by the runtime.
// Only exact names of embedded defaults can appear in status.
type CoreCopy string

const (
	CoreCapabilities   CoreCopy = "CAPABILITIES.yaml"
	CorePackVersion    CoreCopy = "PACK-VERSION.yaml"
	CoreRuntimeVersion CoreCopy = "RUNTIME-VERSION.yaml"
)

// Notice is what the owner reads about it, empty for a nil or any other file.
func (file *CoreCopy) Notice() string {
	if file != nil {
		switch *file {
		case CoreCapabilities, CorePackVersion, CoreRuntimeVersion:
			return string(*file) + " was changed outside Marshal; Marshal uses its own copy"
		}
	}
	return ""
}

// HomeFacts preserves the current run and selection independently of card
// visibility. The legacy inbox includes saved answers and some plan requests
// that the decision collector already folds into the plan gate.
type HomeFacts struct {
	AwaitingUser, RuntimeLimit bool
	QuotaPause, OwnerGoalSent  bool
	OwnerPause                 bool // an owner-actionable pause before Web inspection
	AmendmentResume            bool
	OtherDecisions             int // pending cards outside the inbox, excluding the selection
	OptionalMemory             int
	Source                     AttentionKind
	DecisionOutsideInbox       bool
	UnknownOverlap             bool
	AnswerPending              bool
	AnswerInLines              bool // receipt arrived after the inbox was captured
	DeferredArchitecture       bool
	MergeResolvesPause         bool
	MergeCheckAdvisory         bool // separate not-run row for the recovery task
	BlockedChatAside           bool
	PlanDuplicates             int
	// SentGate: the selected plan card's reply was sent and no pending
	// request it resolves remains, so it waits for the Marshal, not the owner.
	SentGate bool
	// TurnAside: a Manual command outside the inbox waits behind another
	// selected item.
	TurnAside bool
	// StateAside is the header beneath a saved answer or deferred gate.
	StateAside string
	// Undelivered: the owner closed the run without delivering it, with or
	// without merged work on a branch.
	Undelivered bool
	// DeliveryChecked: the record of this Auto delivery says that its final
	// check passed.
	DeliveryChecked bool
	// Nil when no changed mirror was reported. This never selects a card.
	ChangedCoreCopy *CoreCopy
}

func consoleAttention(b Board) *Attention {
	count := max(b.Inbox.Count, b.Top.Inbox)
	lines := len(b.Inbox.Lines)
	if b.Home.AnswerInLines {
		lines--
	}
	if b.Home.AnswerPending || b.Decision != nil && b.Decision.AnswerPending && !b.Home.UnknownOverlap {
		// A receipt normally has no line. A late receipt retires both
		// the captured count and its stale line.
		count--
	}
	count = max(count, lines) - b.Home.PlanDuplicates - b.Home.OptionalMemory
	if b.Inbox.Fallback {
		count--
	}
	approvals := 0
	for _, a := range b.Approvals {
		if a.Awaiting == "owner" && a.Status == "requested" && (a.ExpiresAt.IsZero() || !b.Now.IsZero() && a.ExpiresAt.After(b.Now)) {
			approvals++
		}
	}
	// Web inspection replaces the decision but keeps the Home facts.
	d := b.Decision
	sentPlan := b.Home.SentGate && d != nil && d.Kind == "plan" && d.UncountedGate
	other := b.Home.OtherDecisions
	var kind AttentionKind
	switch {
	case d != nil && !d.AnswerPending && !(d.MemoryRequest && b.Home.OptionalMemory > 0) && !sentPlan:
		kind = AttentionDecision
	case b.Paused != nil || b.Home.OwnerPause:
		kind = AttentionPause
	case b.Home.Source == AttentionOwner || b.Home.Source == AttentionInbox:
		kind = b.Home.Source
	case b.Home.Source == AttentionChat || b.NowLine.ChatAsked || b.NowLine.ChatPrompt != "":
		kind = AttentionChat
	case approvals > 0:
		kind = AttentionApproval
	case count > 0:
		kind = AttentionInbox
	case other > 0:
		kind = AttentionOwner
		other--
	case b.Decision == nil && consoleOwnerTurn(&b):
		kind = AttentionOwner
	default:
		return nil
	}
	a := &Attention{Kind: kind}
	// Inspection can replace the decision from a later snapshot. Approval
	// lists can also overlap either the inbox or a selected decision.
	if b.Home.UnknownOverlap || b.Inbox.Inspecting || count < 0 || approvals > 0 && (count > 0 || kind == AttentionDecision) {
		return a
	}
	remaining := count + approvals + other
	switch kind {
	case AttentionPause:
		if b.Home.MergeResolvesPause {
			rows := 1
			if b.Home.MergeCheckAdvisory {
				rows++
			}
			if count < rows {
				return a // unrelated decisions cannot supply missing recovery rows
			}
			remaining -= rows
		}
	case AttentionDecision:
		if !b.Home.DecisionOutsideInbox {
			remaining = max(0, remaining-1)
		}
	case AttentionApproval, AttentionInbox:
		remaining--
	}
	if remaining < 0 {
		return a
	}
	if b.NowLine.ChatPrompt != "" && kind != AttentionChat {
		// A terminal dialog stays alongside the selected Home command.
		remaining++
	}
	if b.Home.TurnAside {
		remaining++
	}
	if b.Home.BlockedChatAside {
		remaining++
	}
	a.Remaining = &remaining
	return a
}

func consoleOwnerTurn(b *Board) bool {
	if b.Waiting != nil && b.Waiting.Code == WaitOwner {
		return true
	}
	n := b.NowLine
	if n.FromYouArchitecture {
		return !b.Home.DeferredArchitecture
	}
	if !n.FromYouOK && n.FromYou != "" {
		return true
	}
	return !b.Home.DeferredArchitecture && (n.ArchitecturePending && !n.FromYouOK ||
		b.Top.State == "YOUR TURN" && !b.Home.AnswerPending && b.Home.OptionalMemory == 0)
}

// requestWaits reports a real request to the owner, which outranks a finished
// run. "What next?" alone, the questions about old worker records and imported memories, and notices about
// the result belong to that run.
func requestWaits(b Board, a *Attention) bool {
	if a == nil || a.Kind == AttentionOwner {
		return false
	}
	if a.Kind == AttentionDecision && b.Decision != nil && (b.Decision.Kind == "next" || b.Decision.Kind == "old-workers" || b.Decision.Kind == "imported-memories") {
		return a.Remaining != nil && *a.Remaining > 0
	}
	return true
}

func consoleRun(b Board, attention *Attention) RunState {
	if b.Top.State == "YOUR TURN" && (b.Home.AnswerPending || b.Home.DeferredArchitecture) && b.Home.StateAside != "" {
		b.Top.State = b.Home.StateAside
	}
	switch {
	case b.Home.OwnerGoalSent:
		return RunPlanning
	case b.Home.AmendmentResume:
		return RunPaused
	case b.Top.State == "PLANNING":
		// A new goal can precede retirement of the previous run.
		return RunPlanning
	case b.Top.State == "CANCELLED" || b.Top.State == "CLOSED · NOTHING DELIVERED" ||
		len(b.Plan.Stages) == 1 && b.Plan.Stages[0].State == "cancelled":
		return RunCancelled
	case b.Home.Undelivered || b.NowLine.NotDeliveredBranch != "" || b.Top.State == "CLOSED · NOT DELIVERED":
		return RunUndelivered
	case b.Top.State == "FAILED":
		return RunFailed
	case (b.LastRun || b.Top.State == "DONE" || b.NowLine.ManualDelivered) && !requestWaits(b, attention):
		if b.Home.DeliveryChecked || b.NowLine.ManualDelivered && b.NowLine.ManualDeliveryChecked {
			return RunDoneChecked
		}
		return RunDoneUnchecked
	case b.Home.RuntimeLimit || b.Home.QuotaPause || b.Paused != nil && b.Paused.Kind == "quota":
		return RunLimitPaused
	case b.Home.AwaitingUser || b.Home.OwnerPause || b.Paused != nil || b.Screen == ScreenPaused || b.Top.State == "PAUSED" || b.Waiting != nil && b.Waiting.Code == WaitPause:
		return RunPaused
	case attention != nil:
		return RunNeedsYou
	case b.Waiting != nil || b.Top.State == "NOT RUNNING" || b.Top.State == "BLOCKED":
		return RunBlocked
	case b.Top.State == "FIXING PLAN" || b.Screen == ScreenPlanning:
		return RunPlanning
	case b.Top.State == "CHECKING":
		return ""
	case b.Top.State == "READY" || b.Screen == ScreenReady:
		return RunReady
	case b.Screen == ScreenRunning || b.ManualAttemptRunning || b.Top.Finalization != "":
		return RunWorking
	}
	switch b.Top.State {
	case "RUNNING", "REVIEWING", "MERGING", "STARTING", "CONTINUING", "FINAL CHECK", "DELIVERING":
		return RunWorking
	}
	return ""
}
