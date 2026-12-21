package vm

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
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
	Remaining int
}

type TaskProgress struct {
	Done, Total   int
	Built, Failed int
}

// ConsoleStatus distinguishes missing measurements from measured zero.
// Engine, model, clock and provider details remain on Marshal, Top and Limits.
type ConsoleStatus struct {
	Tasks        *TaskProgress
	ContextPct   *int
	Tokens       *int64
	LimitsStale  bool
	ThermalGuard bool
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
	return c
}

func consoleAttention(b Board) *Attention {
	// The top count, inbox and approval list can describe the same work.
	// The collector already chose the primary decision (including resume).
	count := max(b.Inbox.Count, b.Top.Inbox)
	if b.Decision != nil && b.Decision.AnswerPending {
		// The ask is still counted until delivery but has no inbox line.
		count--
	}
	count = max(count, len(b.Inbox.Lines))
	approvals := 0
	for _, a := range b.Approvals {
		if a.Awaiting == "owner" && a.Status == "requested" && (a.ExpiresAt.IsZero() || !b.Now.IsZero() && a.ExpiresAt.After(b.Now)) {
			approvals++
		}
	}
	remaining := max(0, count-1, approvals-1)
	switch {
	case b.Decision != nil && !b.Decision.AnswerPending:
		return &Attention{AttentionDecision, remaining}
	case b.Paused != nil:
		// A stop is separate from the inbox.
		return &Attention{AttentionPause, max(count, approvals)}
	case b.NowLine.ChatAsked || b.NowLine.ChatPrompt != "":
		// A chat prompt is separate unless flowInbox supplied a single
		// fallback row for the same owner prompt.
		if count == 1 && len(b.Inbox.Lines) == 1 && b.Inbox.Lines[0] == b.NowLine.FromYou {
			count = 0
		}
		return &Attention{AttentionChat, max(count, approvals)}
	case approvals > 0:
		return &Attention{AttentionApproval, remaining}
	case count > 0:
		return &Attention{AttentionInbox, remaining}
	case b.Decision == nil && (b.NowLine.FromYouArchitecture || b.NowLine.ArchitecturePending && !b.NowLine.FromYouOK ||
		!b.NowLine.FromYouOK && b.NowLine.FromYou != "" || b.Top.State == "YOUR TURN" ||
		b.Waiting != nil && b.Waiting.Code == WaitOwner):
		return &Attention{Kind: AttentionOwner}
	}
	return nil
}

func consoleRun(b Board, attention *Attention) RunState {
	switch {
	case b.Top.State == "CANCELLED" || b.Top.State == "CLOSED · NOTHING DELIVERED" ||
		len(b.Plan.Stages) == 1 && b.Plan.Stages[0].State == "cancelled":
		return RunCancelled
	case b.NowLine.NotDeliveredBranch != "" || b.Top.State == "CLOSED · NOT DELIVERED":
		return RunUndelivered
	case b.Top.State == "FAILED":
		return RunFailed
	case b.LastRun || b.Top.State == "DONE" || b.NowLine.ManualDelivered:
		// flowRunWork appends this exact marker only for a verified
		// Manual delivery. Merges, reviews and worker claims aren't checks.
		delivery := "delivered"
		if branch := b.NowLine.DeliveryBranch; branch != "" {
			delivery += " to " + branch
		}
		if b.NowLine.ManualDelivered && b.NowLine.VerificationNext == "" &&
			strings.HasSuffix(b.NowLine.Work, " "+delivery+" · final check passed") {
			return RunDoneChecked
		}
		return RunDoneUnchecked
	case b.Paused != nil && b.Paused.Kind == "quota":
		return RunLimitPaused
	case b.Paused != nil || b.Screen == ScreenPaused || b.Top.State == "PAUSED" || b.Waiting != nil && b.Waiting.Code == WaitPause:
		return RunPaused
	case attention != nil:
		return RunNeedsYou
	case b.Waiting != nil || b.Top.State == "NOT RUNNING" || b.Top.State == "BLOCKED":
		return RunBlocked
	case b.Top.State == "PLANNING" || b.Top.State == "FIXING PLAN" || b.Screen == ScreenPlanning:
		return RunPlanning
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
