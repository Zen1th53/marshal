package tui

import (
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// MarshalPanel is the live view of the active Marshal run. It is a snapshot
// taken from the run after each step, so painting never reads the store.
type MarshalPanel struct {
	RunID                string
	Provider             string
	State                marshal.RunState
	Budget               marshal.Budget
	Usage                marshal.Charge
	UnknownCostProviders []string
	Report               *app.MarshalCompletionReport
	Tasks                []MarshalTaskRow
	// Note is the latest thing the operator should know: what is happening,
	// or what the run is waiting for.
	Note    string
	Stopped bool // the run's execution ended with an error
	// Board is the same run as the Board read model: projected from the run
	// here, then tailed with the run's decision events when published.
	Board boardmodel.Board
	// run is the snapshot the Board is projected from, kept so the Board can
	// be projected again when its workers change without reading the store.
	run marshal.Run
	// The goal identity from the persisted plan of a closed Manual run.
	goalID       string
	goalRevision int64
	// approvals are the run's approvals awaiting an answer (or just
	// expired), read at publish so a frame never reads the store; hold is
	// the launch the dispatcher holds, nil for none.
	approvals     []app.ApprovalNoticeView
	hold          *app.DispatchAdmission
	manualReviews map[string]string
}

// MarshalTaskRow is one task as the panel shows it.
type MarshalTaskRow struct {
	Type           marshal.TaskType
	ID             string
	Worker         string
	Mode           marshal.WorkerMode
	ImportedResult *marshal.ImportedResult
	State          marshal.TaskState
	Returns        int
	Criteria       []string
	Files          []string
	Checks         []string
}

// newMarshalPanel snapshots a run for the panel.
func newMarshalPanel(runID, provider string, run marshal.Run, note string) *MarshalPanel {
	p := &MarshalPanel{RunID: runID, Provider: provider, State: run.State, Budget: run.Budget, Note: note, Board: boardmodel.Project(boardmodel.Snapshot{RunID: runID, Run: run}, nil), run: run}
	for _, t := range run.Tasks {
		returns := 0
		for _, n := range t.ReturnsByAgent {
			returns += n
		}
		row := MarshalTaskRow{Type: t.EffectiveType(), ID: t.PlanTaskID, Worker: t.Worker, Mode: t.Mode, ImportedResult: t.ImportedResult, State: t.State, Returns: returns, Criteria: append([]string(nil), t.Criteria...), Files: append([]string(nil), t.Files...)}
		for _, check := range t.Checks {
			row.Checks = append(row.Checks, check.Command)
		}
		p.Tasks = append(p.Tasks, row)
	}
	return p
}

// marshalSection paints the Marshal run: its state, each task with its
// worker, state and returns, and what the run is waiting for.
func marshalSection(s UIState, th *Theme, cols int) []string {
	p := s.Marshal
	if p == nil {
		return nil
	}
	out := []string{PadCell(fmt.Sprintf(" %s  %s",
		th.Colorize(th.Bold, "Marshal"),
		th.Colorize(th.Muted, fmt.Sprintf("%s · %s", shortRunID(p.RunID), p.State))), cols)}
	out = append(out, PadCell("   "+marshalBudgetText(p), cols))
	for _, t := range p.Tasks {
		glyph, color := marshalTaskGlyph(th, t.State)
		line := fmt.Sprintf("   %s %-12s %-10s %s %s", th.Colorize(color, glyph), t.ID, t.Worker, t.Mode, t.State)
		if t.Type != "" {
			line += " · " + string(t.Type)
		}
		if t.Returns > 0 {
			line += th.Colorize(th.Warning, fmt.Sprintf("  returned %d", t.Returns))
		}
		out = append(out, PadCell(line, cols))
	}
	if p.Note != "" {
		out = append(out, PadCell("   "+th.Colorize(th.Muted, p.Note), cols))
	}
	return out
}

func marshalTaskGlyph(th *Theme, state marshal.TaskState) (string, string) {
	switch state {
	case marshal.Merged, marshal.Accepted:
		return th.GlyphCheck, th.Success
	case marshal.Dispatched, marshal.HandedIn:
		return th.GlyphArrowR, th.Accent
	case marshal.Returned, marshal.Reassigned:
		return th.GlyphDotHalf, th.Warning
	case marshal.Escalated:
		return th.GlyphCross, th.Danger
	case marshal.Cancelled:
		return th.GlyphCross, th.Muted
	default:
		return th.GlyphDotEmpty, th.Muted
	}
}

func marshalBudgetText(p *MarshalPanel) string {
	amount := func(a marshal.Amount) string {
		if !a.Known {
			return "unknown"
		}
		return fmt.Sprint(a.Value)
	}
	money := "money " + amount(p.Usage.Money)
	if len(p.UnknownCostProviders) > 0 {
		money = "cost unknown for " + strings.Join(p.UnknownCostProviders, ", ")
	}
	return fmt.Sprintf("budget tokens %s (task %d / plan %d) · %s (task %d / plan %d) · wall %ds (task %d / plan %d)", amount(p.Usage.Tokens), p.Budget.Tokens.Task, p.Budget.Tokens.Plan, money, p.Budget.Money.Task, p.Budget.Money.Plan, int64(p.Usage.WallTime.Seconds()), p.Budget.WallTime.Task, p.Budget.WallTime.Plan)
}

// marshalStatusText is the plain-text form of the panel, the run part of /status.
func marshalStatusText(p *MarshalPanel) string {
	return marshalStatusTextWithDelivery(p, "")
}

func marshalStatusTextWithDelivery(p *MarshalPanel, notice string) string {
	if p == nil {
		return "No Marshal run. Start one with /goal <sentence>."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Marshal run %s — %s\n", p.RunID, p.State)
	in := flowIn{run: p.run, v: boardVisual{board: p.Board}}
	if manualDeliveryShown(in) {
		b.WriteString(flowWork(in) + "\n")
		if manualUnverifiedDelivery(p.run) {
			b.WriteString(firstSet(notice, manualVerifyDelivered) + "\n")
		}
	}
	for _, t := range p.Tasks {
		fmt.Fprintf(&b, "  %-12s %-10s %s %s", t.ID, t.Worker, t.Mode, t.State)
		if t.Type != "" {
			fmt.Fprintf(&b, " · %s", t.Type)
		}
		if t.Returns > 0 {
			fmt.Fprintf(&b, " (returned %d)", t.Returns)
		}
		b.WriteString("\n")
		if t.ImportedResult != nil {
			fmt.Fprintf(&b, "    imported: %s revision %d · base %s · result %s\n", t.ImportedResult.TaskID, t.ImportedResult.Revision, t.ImportedResult.BaseCommit, t.ImportedResult.ResultCommit)
		}
		if len(t.Criteria) > 0 {
			fmt.Fprintf(&b, "    criteria: %s\n", strings.Join(t.Criteria, "; "))
		}
		if len(t.Files) > 0 {
			fmt.Fprintf(&b, "    files: %s\n", strings.Join(t.Files, ", "))
		}
		if len(t.Checks) > 0 {
			fmt.Fprintf(&b, "    checks: %s\n", strings.Join(t.Checks, "; "))
		}
	}
	b.WriteString(marshalBudgetText(p) + "\n")
	if p.Note != "" {
		b.WriteString(p.Note)
	}
	if p.Report != nil && p.hasTaskResults() {
		b.WriteString("\ncompletion report:\n")
		if p.Report.ReviewLabel != "" {
			fmt.Fprintf(&b, "  review: %s\n", p.Report.ReviewLabel)
		}
		if p.Report.ChecksLabel != "" {
			fmt.Fprintf(&b, "  checks: %s\n", p.Report.ChecksLabel)
		}
		for _, criterion := range p.Report.Criteria {
			fmt.Fprintf(&b, "  %s / %s: %s", criterion.TaskID, criterion.Criterion, criterion.Status)
			if criterion.Mixed {
				b.WriteString(" (mixed pass/fail)")
			}
			if criterion.Incomplete {
				b.WriteString(" (incomplete)")
			}
			b.WriteString("\n")
		}
		for _, record := range p.Report.Verifiers {
			fmt.Fprintf(&b, "  verifier %s (%s session %s): %s · commit %s · input %s\n", record.Reviewer, record.Provider, record.SessionID, record.Verdict, record.Commit, record.InputDigest)
			if len(record.Findings) > 0 {
				fmt.Fprintf(&b, "    findings: %s\n", strings.Join(record.Findings, "; "))
			}
		}
		if len(p.Report.Untested) > 0 {
			b.WriteString("  not tested: " + strings.Join(p.Report.Untested, "; ") + "\n")
		}
		if len(p.Report.Risks) > 0 {
			b.WriteString("  risks: " + strings.Join(p.Report.Risks, "; ") + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (p *MarshalPanel) hasTaskResults() bool {
	if len(p.Tasks) == 0 {
		return true
	}
	for _, t := range p.Tasks {
		if t.ImportedResult != nil {
			return true
		}
		switch t.State {
		case marshal.HandedIn, marshal.Accepted, marshal.Merged, marshal.Returned:
			return true
		}
	}
	if p.Report != nil {
		for _, c := range p.Report.Criteria {
			if c.Status != "not tested" {
				return true
			}
		}
		if len(p.Report.Verifiers) > 0 {
			return true
		}
	}
	return false
}
