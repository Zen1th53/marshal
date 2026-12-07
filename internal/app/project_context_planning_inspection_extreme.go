//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

type ProjectPlanningInspection struct {
	Context       string                     `json:"context"`
	Contract      projectcontext.ContractRef `json:"contract"`
	GoalID        string                     `json:"goal_id"`
	GoalRevision  int64                      `json:"goal_revision"`
	PacketDigest  string                     `json:"packet_digest"`
	RequiredCount int                        `json:"required_count"`
	Qualified     bool                       `json:"qualified"`
}

// Trusted native-parent composition supplies principal/session. This is a
// complete current inspection packet, not an invocation or execution grant.
// Ordinary ranked Recall and paged reference reads cannot replace this packet.
func (r *Runtime) InspectProjectPlanningContext(ctx context.Context, principal authz.Principal, session string, maxBytes int) (ProjectPlanningInspection, error) {
	var zero ProjectPlanningInspection
	if err := r.authorizeProjectContractInspection(ctx, principal); err != nil {
		return zero, err
	}
	goal, err := r.store.GetActiveGoalContract(ctx, session)
	if err != nil {
		return zero, err
	}
	head, tree, err := r.readPlanningSource(ctx)
	if err != nil {
		return zero, err
	}
	audience, err := r.projectContractOwnerAudience(ctx, principal.ID)
	if err != nil {
		return zero, err
	}
	b := projectcontext.Binding{FormatVersion: projectcontext.FormatVersion, Project: r.ProjectContractBinding(), Principal: principal.ID, Session: session, GoalID: goal.ID, GoalRevision: goal.Revision, Base: head, Tree: tree}
	view, err := r.store.ReadProjectPlanningContext(ctx, store.ProjectPlanningContextRequest{Binding: b, Audience: audience, ByteCap: maxBytes, Now: time.Now().UTC()})
	if err != nil {
		return zero, err
	}
	if err := r.validatePlanningMemory(view); err != nil {
		return zero, err
	}
	if err := r.validatePlanningSource(ctx, head, tree); err != nil {
		return zero, err
	}
	return planningInspection(view), nil
}

func (r *Runtime) validatePlanningMemory(view store.ProjectPlanningContextSnapshot) error {
	if err := security.NewFirewall(security.FirewallConfig{}).ScanText(view.Packet.Text); err != nil {
		return err
	}
	grounding := &requiredProjectGroundingBudget{Hashes: map[string]string{}}
	for _, rec := range view.Snapshot.Records {
		inputs, err := requiredProjectFreshnessInputsBounded(r.ProjectRoot(), view.Binding.Base, rec, grounding)
		if err != nil {
			return err
		}
		if check := r.memoryService.EvaluateFreshness(rec, inputs); check.Classification != FreshnessFresh {
			return projectcontext.ChangedBecause("project_context_planning_inspection_extreme.go:67", fmt.Sprintf("required memory %s needs to be checked again (%s)", rec.ID, check.Reason))
		}
	}
	return nil
}

func (r *Runtime) validatePlanningSource(ctx context.Context, head, tree string) error {
	afterTree, err := r.readPlanningTree(ctx)
	if err != nil {
		return err
	}
	afterHead, err := r.readPlanningHead(ctx)
	if err != nil {
		return err
	}
	if afterHead != head {
		return projectcontext.ChangedBecause("project_context_planning_inspection_extreme.go:72", "the checked-out Git commit changed while the planning context was being read")
	}
	if afterTree != tree {
		return projectcontext.ChangedBecause("project_context_planning_inspection_extreme.go:76", "project files changed while the planning context was being read")
	}
	return nil
}

func planningInspection(view store.ProjectPlanningContextSnapshot) ProjectPlanningInspection {
	return ProjectPlanningInspection{Context: view.Packet.Text, Contract: view.Snapshot.CurrentContract, GoalID: view.Goal.ID, GoalRevision: view.Goal.Revision, PacketDigest: view.Packet.Digest, RequiredCount: len(view.Packet.Loaded)}
}

func (r *Runtime) readPlanningSource(ctx context.Context) (head, tree string, err error) {
	head, err = r.readPlanningHead(ctx)
	if err != nil {
		return "", "", err
	}
	tree, err = r.readPlanningTree(ctx)
	return head, tree, err
}

func (r *Runtime) readPlanningHead(ctx context.Context) (string, error) {
	head, err := runtimeProofGit(ctx, r.ProjectRoot(), "rev-parse", "HEAD")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("%w: %v", projectcontext.ChangedBecause("planning Git read", "the checked-out Git commit could not be read"), err)
	}
	return strings.TrimSpace(head), nil
}

func (r *Runtime) readPlanningTree(ctx context.Context) (string, error) {
	tree, err := execution.WorkspaceTreeDigestContext(ctx, r.ProjectRoot())
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		reason := "the project files could not be read consistently"
		var limit *execution.WorkspaceScanLimit
		var changed *execution.WorkspaceFileChanged
		var pathErr *os.PathError
		switch {
		case errors.As(err, &limit):
			return "", err
		case errors.As(err, &changed):
			reason = fmt.Sprintf("project file %q changed while it was being read", changed.Path)
		case errors.As(err, &pathErr):
			if relative, relErr := filepath.Rel(r.ProjectRoot(), pathErr.Path); relErr == nil {
				reason = fmt.Sprintf("project path %q could not be read consistently", relative)
			}
		}
		return "", fmt.Errorf("%w: %v", projectcontext.ChangedBecause("planning file read", reason), err)
	}
	return tree, nil
}
