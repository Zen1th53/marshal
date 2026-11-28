//go:build !governed

package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/permission"
)

func (w *Runtime) MCPMemoryAuthor(ctx context.Context, req permission.Request) (string, bool) {
	if req.Kind != "memory" || req.Who != "Marshal" || req.SourceLaunch == "" || req.SourceOccurrence != req.ProposalID || !strings.HasPrefix(req.ProposalID, "mcp:") || w.store == nil {
		return "", false
	}
	c, err := w.store.MCPMemory(ctx, w.ProjectID(), req.ProposalID)
	if err != nil || c.Occurrence != req.ProposalID || c.Record.ID != req.Object || c.Record.ProjectID != w.ProjectID() || c.Record.Source.Kind != "live_mcp" {
		return "", false
	}
	if launch, _ := c.Record.ExtMeta["launch_id"].(string); launch != req.SourceLaunch {
		return "", false
	}
	p, err := w.store.MCPProposal(ctx, w.ProjectID(), req.ProposalID)
	if err != nil || p.Launch != req.SourceLaunch || p.Owner != c.Record.Source.Reference {
		return "", false
	}
	provider, _ := c.Record.ExtMeta["provider"].(string)
	return provider, true
}

// ExpireRunProposal settles only a proposal whose canonical run binding changed.
func (w *Runtime) ExpireRunProposal(ctx context.Context, req permission.Request) bool {
	if req.Kind != "marshal-command" || req.RunID == "" || req.ProposalID == "" || req.Object == "/marshal deliver" || w == nil || w.store == nil {
		return false
	}
	planVersion, revision, ok := parseRunProposalBinding(req.TaskID)
	if !ok {
		return false
	}
	service := w.Marshal()
	if service == nil {
		return false
	}
	record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, req.RunID)
	if err != nil || (record.Value.PlanVersion == planVersion && record.Revision == revision) {
		return false
	}
	if err := w.store.ResolveMarshalProposalRequest(context.WithoutCancel(ctx), w.ProjectID(), req.Key(), req.ProposalID, "expired"); err != nil {
		return false
	}
	return true
}
func parseRunProposalBinding(binding string) (planVersion, revision int64, ok bool) {
	parts := strings.SplitN(binding, ":", 3)
	if len(parts) < 2 {
		return 0, 0, false
	}
	planVersion, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	revision, err = strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return planVersion, revision, true
}

func (r *Runtime) bindPermissionProposalSource(ctx context.Context, req permission.Request) (permission.Request, bool, error) {
	if !strings.HasPrefix(req.ProposalID, "mcp:") {
		return req, false, nil
	}
	p, err := r.store.MCPProposal(ctx, r.ProjectID(), req.ProposalID)
	if err != nil {
		return req, false, err
	}
	req.SourceLaunch, req.SourceOccurrence = p.Launch, p.ID
	return req, p.State != "admitted" && p.State != "answer_accepted", nil
}
