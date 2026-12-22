package vm

import "github.com/Zen1th53/marshal/internal/marshal"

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

type TaskProgress struct {
	Done, Total   int
	Built, Failed int
}

// ConsoleStatus distinguishes missing measurements from measured zero.
// Engine, model, clock and provider details remain on Marshal, Top and Limits.
type ConsoleStatus struct {
	Tasks          *TaskProgress
	ContextPct     *int
	Tokens         *int64
	LimitsStale    bool
	ThermalGuard   bool
	CoreCopyNotice string `json:",omitempty"`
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
	if b.Plan.TokensKnown && b.Plan.Tokens >= 0 {
		tokens := b.Plan.Tokens
		c.Status.Tokens = &tokens
	}
	if pct := b.Marshal.ContextPct; b.Marshal.ContextWindow > 0 && pct >= 0 && pct <= 100 {
		c.Status.ContextPct = &pct
	}
	c.Status.LimitsStale = b.Marshal.LimitsStale
	c.Status.ThermalGuard = b.System.ThermalGuard
	c.Status.CoreCopyNotice = b.Home.ChangedCoreCopy.notice()
	return c
}

// CoreCopy identifies a project mirror reported as changed by the runtime.
// Only exact names of embedded defaults can appear in status.
type CoreCopy string

const (
	CoreCapabilities   CoreCopy = "CAPABILITIES.yaml"
	CorePackVersion    CoreCopy = "PACK-VERSION.yaml"
	CoreRuntimeVersion CoreCopy = "RUNTIME-VERSION.yaml"
)

func (file *CoreCopy) notice() string {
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
	case b.NowLine.NotDeliveredBranch != "" || b.Top.State == "CLOSED · NOT DELIVERED":
		return RunUndelivered
	case b.Top.State == "FAILED":
		return RunFailed
	case b.LastRun || b.Top.State == "DONE" || b.NowLine.ManualDelivered:
		if b.NowLine.ManualDelivered && b.NowLine.ManualDeliveryChecked {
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
