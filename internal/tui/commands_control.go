package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/protocol"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// defaultApprovalWindow bounds how long an operator approval granted from the TUI
// stays valid. The approvals table forbids an approved record without an expiry,
// so a granted approval is always time boxed.
const defaultApprovalWindow = time.Hour

// handleStatus renders the same run facts shown in the Board header.
func (h *CommandHandler) handleStatus(ctx context.Context) (string, error) {
	if err := h.ws.RefreshState(ctx); err != nil {
		return "", fmt.Errorf("refresh status: %w", err)
	}
	// Read first: it also loads an open run the Board has not shown yet, so
	// the lines above it never say there is none.
	run, err := h.ws.marshalStatus(ctx)
	out := h.ws.plainStatus()
	// The Marshal run's own facts (tasks, criteria, what it waits for)
	// follow the workspace lines: /status is the one status, and
	// /marshal status is its alias.
	if err != nil {
		out = strings.Replace(out, noRunLine, "Run: could not be read just now.", 1)
		// The workspace lines still stand; say what could not be read.
		return out + "\n\nThe run's tasks could not be read just now (" + firstLine(err.Error()) + "); try /status again.", nil
	}
	if strings.TrimSpace(run) != "" && !strings.HasPrefix(run, "No Marshal run") {
		out += "\n\n" + h.ws.decorateMarshalStatus(ctx, run)
	}
	return out, nil
}

// noRunLine is /status's run line when the project has no run.
const noRunLine = "Run: none yet. Press s and tell the Marshal what to build."

func (w *Workspace) plainStatus() string {
	w.mu.RLock()
	state := w.state
	w.mu.RUnlock()
	p := state.Marshal
	var out strings.Builder
	folder := filepath.Base(w.providerRoot())
	fmt.Fprintf(&out, "Marshal %s · %s\n", BuildVersion, folder)
	if p == nil {
		out.WriteString(noRunLine)
		var waits []string
		for _, ask := range ownerAsks(w.flowInputs()) {
			if ask.inbox {
				waits = append(waits, "\n  "+w.redactedLabel(ask.line))
			}
		}
		if len(waits) > 0 {
			fmt.Fprintf(&out, "\nWaiting for you: %d — look at the inbox on the Board.%s", len(waits), strings.Join(waits, ""))
		}
		out.WriteString("\n" + w.telemetryLine())
		return out.String()
	}

	b := w.boardWithLiveReviews(p)
	b.Inbox = w.boardInbox()
	v := boardVisual{board: b, now: time.Now(), note: p.Note, runtimeOwns: w.stopVisual(p).runtimeOwns}
	v.manualWaits = len(manualInboxAsks(p.run, w.manualTurnNow(p.RunID, p.run, v)))
	v.gates = w.ownerGates(p)
	v.guard, _, _, _ = w.guardPaint()
	v.ask, v.req, v.change, v.next = w.currentAsk(), w.currentReq(), w.currentChange(), w.currentNext()
	title := firstLine(b.Run.Title)
	if title == "" {
		title = "current run"
	}
	_, word, _ := v.runWord()
	fmt.Fprintf(&out, "Run: %q — %s\n", title, word)
	fmt.Fprintf(&out, "Tasks: %d of %d done · %s", b.Run.Done, b.Run.Total, plainTaskWork(b))
	if count := v.inboxCount(); count > 0 {
		fmt.Fprintf(&out, "\nWaiting for you: %d — look at the inbox on the Board.", count)
	}
	dots := w.providerDots(time.Now())
	providers := []string{"codex", "claude", "agy", "opencode"}
	labels := make([]string, 0, len(providers))
	for _, provider := range providers {
		word := map[string]string{"●": "ready", "◐": "needs a check", "×": "at its limit", "○": "not checked"}[dots[provider]]
		labels = append(labels, app.ProviderDisplayName(provider)+" "+word)
	}
	fmt.Fprintf(&out, "\nProviders: %s", strings.Join(labels, " · "))
	out.WriteString("\n" + w.telemetryLine())
	return out.String()
}

// plainTaskWork says how many tasks a worker builds, how many are in review and
// how many are built and wait for the owner.
func plainTaskWork(b boardmodel.Board) string {
	working := 0
	for _, t := range b.Tasks {
		if t.State == boardmodel.TaskWorking {
			working++
		}
	}
	parts := []string{fmt.Sprintf("%d running", working)}
	counts := boardWorkCounts(b)
	for _, c := range []struct {
		n    int
		word string
	}{{counts.Reviewing, "in review"}, {counts.Built, "built"}, {counts.Failed, "with a failed check"}} {
		if c.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c.n, c.word))
		}
	}
	return strings.Join(parts, " · ")
}

// telemetryLineFor says whether anonymous telemetry is on; tests replace it.
var telemetryLineFor = app.TelemetryLine

// telemetryLine is /status's and the help's line about anonymous telemetry.
func (w *Workspace) telemetryLine() string { return telemetryLineFor(w.providerRoot()) }

func (h *CommandHandler) handleVerification(ctx context.Context, id string) (string, error) {
	if h.ws.store == nil {
		return msgNoProjectData, nil
	}
	session, err := h.ws.store.GetVerificationSession(ctx, id)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("VERIFICATION %s\n  State: %s\n  Version: %d\n  Goal: %s rev %d\n  Plan: %s v%d\n  Run: %s v%d\n  Tree: %s\n  Criteria: %d | Claims: %d | Evidence: %d | Blockers: %d", session.ID, session.State, session.Version, session.Binding.GoalID, session.Binding.GoalRevision, session.Binding.PlanID, session.Binding.PlanVersion, session.Binding.RunID, session.Binding.RunVersion, session.Binding.TreeDigest, len(session.Criteria), len(session.Claims), len(session.Evidence), len(session.KnownBlockers)), nil
}

// handleInspect resolves an identifier against canonical store records. The kind
// may be given explicitly, otherwise every supported record type is probed so the
// operator can paste an identifier without first knowing what it refers to.
func (h *CommandHandler) handleInspect(ctx context.Context, kind, id string) (string, error) {
	if h.ws.store == nil {
		return msgNoProjectData, nil
	}

	id = strings.TrimPrefix(id, "#")
	kind = strings.ToLower(strings.TrimSpace(kind))
	// Evidence is probed last because it searches the active claim set rather
	// than a standalone evidence table. A missing link is not a resolved record.
	order := []string{"claim", "checkpoint", "task", "handoff", "approval", "agent", "evidence"}
	if kind != "" {
		order = []string{kind}
	}

	var attempts []string
	for _, k := range order {
		out, err := h.inspectOne(ctx, k, id)
		if err == nil && out != "" && !(k == "evidence" && strings.Contains(out, ": NOT FOUND")) {
			return out, nil
		}
		if err != nil && !errors.Is(err, model.ErrNotFound) && !errors.Is(err, protocol.ErrHandoffNotFound) {
			return "", fmt.Errorf("inspect %s %s: %w; reopen the TUI and check /store", k, id, err)
		}
		attempts = append(attempts, k)
	}

	if kind != "" {
		return fmt.Sprintf("No %s found with identifier %q.", kind, id), nil
	}
	return fmt.Sprintf("No canonical record found for %q (searched: %s).",
		id, strings.Join(attempts, ", ")), nil
}

func (h *CommandHandler) inspectOne(ctx context.Context, kind, id string) (string, error) {
	switch kind {
	case "claim":
		claim, err := h.ws.store.GetClaim(ctx, id)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		b.WriteString(fmt.Sprintf("CLAIM %s\n", claim.ID))
		b.WriteString(fmt.Sprintf("  State:       %s\n", claim.State))
		b.WriteString(fmt.Sprintf("  Criticality: %s\n", claim.Criticality))
		b.WriteString(fmt.Sprintf("  Goal:        %s [rev %d]\n", claim.GoalID, claim.GoalRevision))
		b.WriteString(fmt.Sprintf("  Text:        %s\n", RedactContent(claim.NormalizedText, nil)))
		b.WriteString(fmt.Sprintf("  Supporting:  %d evidence item(s)\n", len(claim.SupportingEvidence)))
		for _, ev := range claim.SupportingEvidence {
			b.WriteString(fmt.Sprintf("    + %s (tool: %s)\n", ev.EvidenceID, ev.Tool))
		}
		b.WriteString(fmt.Sprintf("  Contradicting: %d evidence item(s)\n", len(claim.ContradictingEvidence)))
		for _, ev := range claim.ContradictingEvidence {
			b.WriteString(fmt.Sprintf("    - %s (tool: %s)\n", ev.EvidenceID, ev.Tool))
		}
		if transitions, err := h.ws.store.GetClaimTransitions(ctx, claim.ID); err == nil && len(transitions) > 0 {
			b.WriteString(fmt.Sprintf("  Transitions: %d recorded\n", len(transitions)))
		}
		return b.String(), nil

	case "evidence":
		return h.handleEvidence(ctx, id)

	case "checkpoint":
		cp, err := h.ws.store.GetHandoffCheckpoint(ctx, id)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("CHECKPOINT %s\n  Version:  %d\n  Session:  %s\n  Task:     %s\n  Goal:     %s [rev %d]\n  Role:     %s\n  Author:   %s (%s)\n  Reason:   %s\n  Created:  %s\n",
			cp.ID, cp.Version, cp.SessionID, cp.TaskID, cp.GoalID, cp.GoalRevision,
			cp.Role, cp.Author.AgentID, cp.Author.Harness,
			RedactContent(cp.Reason, nil), cp.CreatedAt.Format(time.RFC3339)), nil

	case "task":
		task, err := h.ws.store.GetTask(ctx, id)
		if errors.Is(err, model.ErrNotFound) {
			// The owner knows a task by its name in the run on the Board.
			if p := h.ws.marshalPanel(); p != nil {
				if t, ok := runTask(p.run, id); ok {
					return inspectRunTask(p.RunID, t), nil
				}
			}
		}
		if err != nil {
			return "", err
		}
		status := string(task.Status)
		if task.ControlState != "" {
			status = task.ControlState
		}
		return fmt.Sprintf("TASK %s\n  Title:    %s\n  Status:   %s\n  Risk:     %s\n  Revision: %d\n  Attempt:  %d\n", task.ID, RedactContent(task.Title, nil), status, task.Risk, task.Revision, task.Attempt), nil

	case "handoff":
		ho, err := h.ws.store.GetHandoff(ctx, protocol.HandoffID(id))
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("HANDOFF %s\n  Task:        %s\n  From agent:  %s\n  To role:     %s\n  Status:      %s\n  Evidence:    %d item(s)\n  Constraints: %d reference(s)\n",
			ho.ID, ho.TaskID, ho.FromAgent, ho.ToRole, ho.Status,
			len(ho.EvidenceIDs), len(ho.ConstraintRefs)), nil

	case "approval":
		approval, err := h.ws.store.GetApproval(ctx, id)
		if err != nil {
			return "", err
		}
		return renderApproval(approval), nil

	case "agent":
		id = strings.TrimPrefix(id, "@")
		var p *model.Participant
		h.ws.mu.RLock()
		for _, part := range h.ws.state.Participants {
			if strings.EqualFold(part.AgentID, id) {
				cp := part
				p = &cp
				break
			}
		}
		activeTurn := h.ws.state.ActiveTurn
		h.ws.mu.RUnlock()

		if p == nil {
			return "", fmt.Errorf("%w: agent %q not found in active team session", model.ErrNotFound, id)
		}

		stateStr := "AVAILABLE (execution not verified)"
		if !p.IsActive {
			stateStr = "UNAVAILABLE"
		} else if p.AgentID == activeTurn {
			stateStr = "ACTIVE TURN (execution not verified)"
		}

		modelStr := p.Model
		if modelStr == "" {
			modelStr = "UNKNOWN"
		}

		var b strings.Builder
		b.WriteString(fmt.Sprintf("AGENT %s\n", p.AgentID))
		b.WriteString(fmt.Sprintf("  Fixed Role:      %s\n", p.Role))
		b.WriteString(fmt.Sprintf("  State:           %s\n", stateStr))
		b.WriteString(fmt.Sprintf("  Harness:         %s\n", p.Harness))
		b.WriteString(fmt.Sprintf("  Model:           %s\n", modelStr))
		b.WriteString(fmt.Sprintf("  Provider:        %s\n", "UNKNOWN"))
		b.WriteString(fmt.Sprintf("  Native Mode:     %s\n", "UNKNOWN"))
		b.WriteString(fmt.Sprintf("  Active Task:     %s\n", "UNKNOWN"))
		b.WriteString(fmt.Sprintf("  Waiting On:      %s\n", "UNKNOWN"))
		b.WriteString(fmt.Sprintf("  Recent Handoffs: %s\n", "UNKNOWN"))
		b.WriteString(fmt.Sprintf("  Tokens / Cost:   %s\n", "UNKNOWN"))
		b.WriteString(fmt.Sprintf("  Routing Reason:  %s\n", "UNKNOWN"))
		return b.String(), nil
	}

	return "", fmt.Errorf("unsupported inspect kind %q", kind)
}

// handleRoute calculates an advisory plan only. Runtime does not consume this
// state, so the TUI must never present the result as an applied configuration.
func (h *CommandHandler) handleRoute(ctx context.Context, args []string) (string, error) {
	if h.ws.router == nil {
		return "Advisory router unavailable", nil
	}

	h.ws.mu.RLock()
	goal := h.ws.state.Goal
	claims := h.ws.state.Claims
	h.ws.mu.RUnlock()

	req := model.ULTRARouteRequest{
		GoalID:       goal.ID,
		GoalRevision: goal.Revision,
		FixedRole:    model.RoleDeveloper,
		Risk:         model.R1,
	}
	if goal.Risk != "" {
		req.Risk = goal.Risk
	}
	for _, c := range claims {
		if c.Criticality.IsCritical() {
			req.HasCriticalClaims = true
			break
		}
	}

	var overrides []string
	for _, arg := range args {
		key, value, ok := strings.Cut(arg, "=")
		if !ok {
			return routeUsage(), nil
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "role":
			role := model.Role(strings.ToLower(value))
			switch role {
			case model.RoleArchitect, model.RoleDeveloper, model.RoleQA, model.RoleAppSec:
				req.FixedRole = role
				overrides = append(overrides, "role="+value)
			default:
				return fmt.Sprintf("Invalid role %q. Supported: architect, developer, qa, appsec.", value), nil
			}
		case "harness":
			req.PreferredHarness = strings.ToLower(value)
			overrides = append(overrides, "harness="+value)
		case "risk":
			risk := model.Risk(strings.ToUpper(value))
			switch risk {
			case model.R0, model.R1, model.R2, model.R3:
				req.Risk = risk
				overrides = append(overrides, "risk="+value)
			default:
				return fmt.Sprintf("Invalid risk %q. Supported: R0, R1, R2, R3.", value), nil
			}
		default:
			return routeUsage(), nil
		}
	}

	plan, err := h.ws.router.Route(ctx, req)
	if errors.Is(err, model.ErrInvalid) {
		return fmt.Sprintf("Route not computed: %v.", err), nil
	}
	if err != nil {
		return "", fmt.Errorf("advisory route: %w", err)
	}
	modelLine, installedLine := h.routeResolution(ctx, plan.Harness)

	var b strings.Builder
	b.WriteString("ADVISORY ONLY — NOT APPLIED TO RUNTIME\n")
	if len(overrides) > 0 {
		b.WriteString(fmt.Sprintf("ADVISORY ROUTE RECOMPUTED (%s):\n", strings.Join(overrides, ", ")))
	} else {
		b.WriteString("ADVISORY ROUTE (current state):\n")
	}
	b.WriteString(fmt.Sprintf("  Role:         %s\n", plan.Role))
	b.WriteString(fmt.Sprintf("  Harness:      %s (%s)\n", plan.Harness, installedLine))
	if plan.PreferenceNote != "" {
		b.WriteString(fmt.Sprintf("  Preference:   %s\n", plan.PreferenceNote))
	}
	b.WriteString(fmt.Sprintf("  Model:        %s\n", modelLine))
	b.WriteString(fmt.Sprintf("  Native mode:  %s\n", orNone(plan.NativeMode)))
	b.WriteString(fmt.Sprintf("  Effort:       suggested %s (advisory; /effort sets what Codex runs request)\n", orNone(plan.ReasoningEffort)))
	b.WriteString(fmt.Sprintf("  Subagents:    %t\n", plan.UseSubagents))
	b.WriteString(fmt.Sprintf("  Tool policy:  %s\n", orNone(plan.ToolPolicy)))
	b.WriteString(fmt.Sprintf("  Context:      %s\n", orNone(plan.ContextStrategy)))
	b.WriteString(fmt.Sprintf("  Verification: %s\n", orNone(plan.VerificationPolicy)))
	b.WriteString(fmt.Sprintf("  Risk input:   %s (critical claims: %t)\n", req.Risk, req.HasCriticalClaims))
	if plan.Explanation != "" {
		b.WriteString(fmt.Sprintf("  Explanation:  %s\n", plan.Explanation))
	}
	request := "current state"
	if len(overrides) > 0 {
		request = strings.Join(overrides, ", ")
	}
	h.ws.mu.Lock()
	h.ws.lastRoute = &routeRecord{goalID: goal.ID, goalRevision: goal.Revision, request: request,
		explanation: fmt.Sprintf("Request: %s (risk %s, critical claims %t)\n%s\nHarness status: %s. Model: %s.",
			request, req.Risk, req.HasCriticalClaims, plan.Explanation, installedLine, modelLine)}
	h.ws.mu.Unlock()
	return b.String(), nil
}

// routeRecord is the last advisory route and the goal revision it describes.
type routeRecord struct {
	goalID       string
	goalRevision int64
	request      string
	explanation  string
}

// routeResolution says which model the routed harness would actually run and
// whether it is installed. The router never names a model; the model comes
// from the execution preference future runs read, or the provider default.
func (h *CommandHandler) routeResolution(ctx context.Context, harnessName string) (string, string) {
	probe := map[string]string{"claude-code": "claude"}[harnessName]
	if probe == "" {
		probe = harnessName
	}
	installed := "NOT INSTALLED: dispatch to it would fail"
	for _, p := range ProbeHarnesses() {
		if p.HarnessName == probe && p.Installed {
			installed = "installed"
		}
	}
	modelLine := "provider default, resolved at dispatch"
	if probe == "codex" || probe == "claude" {
		if a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority); ok && a != nil && a.runtime != nil {
			if _, current, err := a.runtime.ModelPreferenceRevision(ctx, probe); err == nil && current != "" {
				modelLine = current + " (execution preference)"
			} else if err == nil {
				modelLine = "adapter default, resolved at dispatch (no /model select preference)"
			}
		}
	}
	return modelLine, installed
}

func routeUsage() string {
	return "Usage: /route [role=<architect|developer|qa|appsec>] [harness=<name>] [risk=<R0|R1|R2|R3>]"
}

func renderApproval(a model.Approval) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("APPROVAL %s\n", a.ID))
	b.WriteString(fmt.Sprintf("  Project:   %s\n", a.ProjectID))
	b.WriteString(fmt.Sprintf("  Operation: %s\n", a.Operation))
	b.WriteString(fmt.Sprintf("  Scope:     %s\n", a.Scope))
	b.WriteString(fmt.Sprintf("  Target:    %s\n", orNone(a.Target)))
	b.WriteString(fmt.Sprintf("  Requested: %s at %s\n", a.RequestedBy, a.CreatedAt.Format(time.RFC3339)))
	b.WriteString(fmt.Sprintf("  Status:    %s\n", a.Status))
	if a.ApprovedBy != "" {
		b.WriteString(fmt.Sprintf("  Decided:   %s\n", a.ApprovedBy))
	}
	if a.ExpiresAt != nil {
		b.WriteString(fmt.Sprintf("  Expires:   %s\n", a.ExpiresAt.Format(time.RFC3339)))
	}
	b.WriteString(fmt.Sprintf("  Revision:  %d\n", a.Revision))
	return b.String()
}

func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(none)"
	}
	return value
}

// inspectRunTask is what /inspect says about a task of the run on the Board.
func inspectRunTask(runID string, t marshal.Task) string {
	var b strings.Builder
	fmt.Fprintf(&b, "TASK %s\n  Title:    %s\n  Status:   %s\n", t.PlanTaskID, RedactContent(t.Title, nil), t.State)
	if t.Worker != "" {
		fmt.Fprintf(&b, "  Worker:   %s\n", t.Worker)
	}
	if len(t.Files) > 0 {
		fmt.Fprintf(&b, "  Files:    %s\n", RedactContent(strings.Join(t.Files, ", "), nil))
	}
	fmt.Fprintf(&b, "  Attempt:  %d\n", app.MarshalReviewAttempt(t))
	if t.ResultCommit != "" {
		fmt.Fprintf(&b, "  Result:   %s\n", t.ResultCommit)
	}
	fmt.Fprintf(&b, "  Run:      %s\n", runID)
	return b.String()
}
