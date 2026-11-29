//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// DecideReadProposal applies a reviewed read request through the host.
func (h *ExecutionHost) DecideReadProposal(ctx context.Context, req permission.Request, allow bool, source string) error {
	if req.Kind != "read" {
		return model.ErrInvalid
	}
	return h.DecideProposalPermission(ctx, req, allow, source)
}

// HostsProposalPermission reports whether a proposal has a terminal-independent
// canonical decision path. Launch and occurrence authority are checked on use.
func HostsProposalPermission(req permission.Request) bool {
	return req.ContinuationProvider == "" && (req.Kind == "read" || req.Kind == "memory" ||
		(req.Kind == "marshal-command" && (strings.HasPrefix(req.Object, "/marshal settings ") || strings.HasPrefix(req.Object, "/harness verify "))))
}

// DecideProposalPermission applies read, memory, setting and harness decisions and delivers their
// outcomes through the retained native receiver, independently of terminal clients.
// Continuations require separate composition. The context must carry the same
// authenticated local authority used by CommandPermission.
func (h *ExecutionHost) DecideProposalPermission(ctx context.Context, req permission.Request, allow bool, source string) error {
	principal, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != h.runtime || principal.ProjectID() != h.runtime.ProjectIdentity() {
		return authz.ErrDenied
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !HostsProposalPermission(req) || req.SourceLaunch == "" || req.ProposalID == "" || req.SourceOccurrence != req.ProposalID {
		return model.ErrInvalid
	}
	if err := h.lockPermissionDecision(ctx); err != nil {
		return err
	}
	defer h.unlockPermissionDecision()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return os.ErrClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	h.proposalDecisionCancel = cancel
	h.wg.Add(1)
	pending, pendingOK := h.permissions[req.Key()]
	decision, decided := h.proposalDecisions[req.ProposalID]
	h.mu.Unlock()
	defer func() {
		cancel()
		h.mu.Lock()
		h.proposalDecisionCancel = nil
		h.mu.Unlock()
		h.wg.Done()
	}()
	if decided {
		if decision.request != req || decision.allow != allow || decision.source != source {
			return model.ErrConflict
		}
		if decision.delivered {
			return decision.applicationErr
		}
	} else {
		if !pendingOK || pending != req {
			return model.ErrNotFound
		}
		// Serialize canonical application with launch revocation. Shutdown cancels
		// an in-flight probe; decision delivery below runs outside this lock.
		b := h.Brokers()
		b.mu.Lock()
		applyErr := func() error {
			transport, live := b.transports[req.SourceLaunch]
			if b.closed || !live {
				return model.ErrNotFound
			}
			p, err := h.runtime.store.MCPProposal(ctx, h.runtime.ProjectID(), req.ProposalID)
			if err != nil {
				return err
			}
			if p.Launch != req.SourceLaunch || p.Owner != transport.owner || p.Provider != transport.provider {
				return model.ErrConflict
			}
			launch := MCPLaunch{ID: p.Launch, Owner: p.Owner, Provider: p.Provider, Session: transport.transport.SessionID()}
			service := h.runtime.MCPService(nil)
			p, err = service.BeginProposalApplication(ctx, launch, req)
			if err != nil {
				return err
			}
			err = h.runtime.CommandPermission(ctx, req, allow, source)
			if err == nil && allow && req.Kind == "marshal-command" {
				if strings.HasPrefix(req.Object, "/harness verify ") {
					err = h.applyHarnessProposal(ctx, req, p.Payload)
				} else {
					err = h.applySettingProposal(ctx, req, p.Payload)
				}
			}
			finishErr := service.FinishProposalApplication(context.WithoutCancel(ctx), req, p, allow, err, "canonical application completed")
			if finishErr != nil {
				return errors.Join(err, finishErr)
			}
			decision = hostProposalDecision{request: req, allow: allow, source: source, owner: launch.Owner, provider: launch.Provider, session: launch.Session, applicationErr: err}
			h.mu.Lock()
			if h.proposalDecisions == nil {
				h.proposalDecisions = make(map[string]hostProposalDecision)
			}
			h.proposalDecisions[req.ProposalID] = decision
			h.mu.Unlock()
			return nil
		}()
		b.mu.Unlock()
		if applyErr != nil {
			return applyErr
		}
	}
	outcome := "declined"
	if allow {
		outcome = "applied"
	}
	if decision.applicationErr != nil {
		outcome = "failed"
	}
	turn := chattransport.Turn{ID: "decision:" + req.ProposalID, Text: fmt.Sprintf("## MARSHAL operator popup decision\n\n%s: %s\n", outcome, req.Object)}
	if decision.applicationErr != nil {
		turn.Text += redaction.RedactContent(hideBriefProtocol(decision.applicationErr.Error()), nil) + "\n"
	}
	if err := h.Brokers().DeliverBrokerTurn(ctx, req.SourceLaunch, decision.owner, decision.provider, decision.session, turn); err != nil {
		return err
	}
	decision.delivered = true
	h.mu.Lock()
	h.proposalDecisions[req.ProposalID] = decision
	h.mu.Unlock()
	h.ResolvePermission(req.Key())
	return decision.applicationErr
}

// applySettingProposal uses the admitted payload rather than parsing a command
// supplied by the decision surface. Dispatch already enforces the proposal key
// allowlist; revalidation prevents a changed durable binding from widening it.
func (h *ExecutionHost) applySettingProposal(ctx context.Context, req permission.Request, payload string) error {
	var p struct{ Action, Key, Value string }
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return err
	}
	if p.Action != "setting" || req.Object != "/marshal settings "+p.Key+" "+p.Value {
		return model.ErrConflict
	}
	if _, handled, err := h.preparePermissionProposal(ctx, json.RawMessage(payload)); !handled || err != nil {
		return errors.Join(model.ErrInvalid, err)
	}
	record, err := h.runtime.store.GetMarshalSettings(ctx, h.runtime.ProjectID())
	if err != nil {
		return err
	}
	next, err := settingscatalog.Apply(record.Value, p.Key, p.Value)
	if err != nil {
		return err
	}
	_, _, err = h.runtime.store.CommitMarshalSettings(ctx, h.runtime.ProjectID(), next, record.Revision, req.Who)
	return err
}

// applyHarnessProposal executes only the exact admitted verification request.
func (h *ExecutionHost) applyHarnessProposal(ctx context.Context, req permission.Request, payload string) error {
	var p struct{ Action, Provider, Model string }
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return err
	}
	object := "/harness verify " + p.Provider
	if p.Model != "" {
		object += " " + p.Model
	}
	if p.Action != "harness-verify" || req.Object != object {
		return model.ErrConflict
	}
	if _, handled, err := h.preparePermissionProposal(ctx, json.RawMessage(payload)); !handled || err != nil {
		return errors.Join(model.ErrInvalid, err)
	}
	var profile model.HarnessProfile
	var err error
	if privateAGYCanonical(p.Provider) == "agy" && AgyVerifiesNatively() {
		profile, err = h.runtime.VerifyNativeAgyWorker(ctx, p.Model)
	} else {
		profile, err = h.runtime.VerifyMarshalWorker(ctx, p.Provider, p.Model)
	}
	if err != nil {
		return err
	}
	_, err = h.runtime.RecordChatTransportQualification(ctx, p.Provider, profile.InstalledVersion, profile.ProbeEvidenceID)
	return err
}
