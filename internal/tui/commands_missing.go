package tui

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// handleApprovals serves the approval queue and its decision history.
//
// The capability registry advertises /approvals and /approvals history, so both
// must resolve to real canonical reads rather than to the unknown-command
// branch.
func (h *CommandHandler) handleApprovals(ctx context.Context, args []string) (string, error) {
	if authority, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority); ok && authority != nil && authority.runtime != nil {
		return h.handleCanonicalApprovals(ctx, authority, args)
	}
	if h.ws.store == nil {
		return msgNoProjectData, nil
	}

	h.ws.mu.RLock()
	projectID := h.ws.state.ProjectID
	h.ws.mu.RUnlock()

	if len(args) > 0 && strings.ToLower(args[0]) == "history" {
		resolved, err := h.ws.store.ListResolvedApprovals(ctx, projectID, 50)
		if err != nil {
			return "", fmt.Errorf("list approval history: %w", err)
		}
		if len(resolved) == 0 {
			return "No approvals have been decided in this project.", nil
		}
		var b strings.Builder
		b.WriteString(fmt.Sprintf("APPROVAL HISTORY (%d most recent):\n", len(resolved)))
		for _, a := range resolved {
			decided := a.ApprovedBy
			if decided == "" {
				decided = "(unrecorded)"
			}
			b.WriteString(fmt.Sprintf("  %-16s %-9s %s on %s\n",
				a.ID, a.Status, a.Operation, orNone(a.Target)))
			b.WriteString(fmt.Sprintf("    decided by %s | requested by %s | %s\n",
				decided, a.RequestedBy, a.CreatedAt.Format(time.RFC3339)))
		}
		return b.String(), nil
	}

	pending, err := h.ws.store.ListPendingApprovals(ctx, projectID)
	if err != nil {
		return "", fmt.Errorf("list pending approvals: %w", err)
	}
	if len(pending) == 0 {
		return "No approvals are awaiting an operator decision.\nUse /approvals history to review past decisions.", nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("PENDING APPROVALS (%d):\n", len(pending)))
	for _, a := range pending {
		b.WriteString(fmt.Sprintf("  %-16s %s on %s\n", a.ID, a.Operation, orNone(a.Target)))
		b.WriteString(fmt.Sprintf("    scope %s | requested by %s | %s\n",
			a.Scope, a.RequestedBy, a.CreatedAt.Format(time.RFC3339)))
	}
	b.WriteString("\nDecision mutation is unavailable in TUI; use an authenticated runtime control surface. Inspect with /approval inspect <id>.")
	return b.String(), nil
}

// handleApproval inspects a single approval record, optionally showing the diff
// context the request carries.
func (h *CommandHandler) handleApproval(ctx context.Context, args []string) (string, error) {
	if h.ws.store == nil {
		return msgNoProjectData, nil
	}
	if len(args) < 2 {
		return "Usage: /approval [inspect|diff] <approval_id>", nil
	}

	sub := strings.ToLower(args[0])
	id := args[1]

	approval, err := h.ws.store.GetApproval(ctx, id)
	if err != nil {
		return "", fmt.Errorf("approval %s: %w", id, err)
	}

	switch sub {
	case "inspect":
		return renderApproval(approval), nil

	case "diff":
		// An approval names the commit it was requested against. Show that
		// binding plus the live working tree, rather than implying MARSHAL
		// stored a diff snapshot it does not keep.
		var b strings.Builder
		b.WriteString(fmt.Sprintf("APPROVAL DIFF CONTEXT — %s\n", approval.ID))
		b.WriteString(fmt.Sprintf("  Operation: %s\n", approval.Operation))
		b.WriteString(fmt.Sprintf("  Scope:     %s\n", approval.Scope))
		b.WriteString(fmt.Sprintf("  Target:    %s\n", orNone(approval.Target)))
		if approval.Commit == "" {
			b.WriteString("  Commit:    (none recorded on this approval)\n")
		} else {
			b.WriteString(fmt.Sprintf("  Commit:    %s\n", approval.Commit))
		}
		b.WriteString("\nWorking tree at this moment:\n")
		diff, derr := h.handleDiff(ctx)
		if derr != nil {
			b.WriteString(fmt.Sprintf("  (diff unavailable: %v)\n", derr))
		} else {
			b.WriteString(diff)
		}
		return b.String(), nil

	default:
		return "Usage: /approval [inspect|diff] <approval_id>", nil
	}
}

