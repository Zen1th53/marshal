//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

// preparePermissionProposal validates and dispatches permission and intake
// proposals without a Workspace callback. The returned function runs after SubmitProposal
// durably admits the occurrence under the authenticated launch lock.
// Other interactive actions remain with their composition adapter.
func (h *ExecutionHost) preparePermissionProposal(ctx context.Context, payload json.RawMessage) (func(string) error, bool, error) {
	var p struct {
		Action, Key, Value, Path, Provider, Model, Language string
		MemoryID                                            string `json:"id"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, true, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, err)
	}
	switch p.Action {
	case "read", "continue", "setting", "harness-verify", "memory", "intake":
	default:
		return nil, false, nil
	}
	invalid := func() (func(string) error, bool, error) {
		return nil, true, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, errors.New("invalid permission proposal"))
	}
	// Preserve the visible proposal parser's total line bound and text rules.
	if len(payload)+len("MARSHAL_PROPOSAL ") > proposalmcp.MaxProposalBytes {
		return invalid()
	}
	for _, value := range []string{p.Action, p.Key, p.Value, p.Path, p.Provider, p.Model, p.MemoryID, p.Language} {
		if strings.ContainsFunc(value, unicode.IsControl) {
			return invalid()
		}
	}
	if err := proposalmcp.ValidateProposal(payload); err != nil {
		return nil, true, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, err)
	}
	switch p.Action {
	case "intake":
		if strings.TrimSpace(p.Language) == "" || len(p.Language) > 100 {
			return invalid()
		}
		return func(id string) error {
			if err := h.runtime.SaveMarshalIntake(p.Language); err != nil {
				return err
			}
			return h.runtime.MCPService(nil).RecordProposalState(ctx, id, "applied", "")
		}, true, nil
	case "read", "continue":
		if !filepath.IsAbs(p.Path) || filepath.Clean(p.Path) != p.Path {
			return invalid()
		}
		if p.Action == "continue" && p.Provider != "codex" && p.Provider != "claude" {
			return invalid()
		}
	case "setting":
		valid := false
		switch p.Key {
		case "acceptance-mode":
			valid = p.Value == "marshal" || p.Value == "marshal-then-user" || p.Value == "user"
		case "execution-rights":
			valid = p.Value == "none" || p.Value == "read-only" || p.Value == "small-tasks"
		case "control":
			valid = p.Value == "free" || p.Value == "strict"
		case "rework-limit", "ultra-concurrency", "task-tokens", "plan-tokens", "task-money", "plan-money", "task-wall-seconds", "plan-wall-seconds":
			n, err := strconv.ParseInt(p.Value, 10, 64)
			valid = err == nil && n >= 0 && strconv.FormatInt(n, 10) == p.Value
			if p.Key == "ultra-concurrency" {
				valid = valid && n > 0
			}
			if p.Key == "ultra-concurrency" || p.Key == "rework-limit" {
				_, err = strconv.Atoi(p.Value)
				valid = valid && err == nil
			}
		}
		if !valid {
			return invalid()
		}
	case "harness-verify":
		if p.Provider == "" || len(p.Provider) > 100 || strings.ContainsFunc(p.Provider, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' }) {
			return invalid()
		}
		if len(p.Model) > 200 {
			return invalid()
		}
	case "memory":
		if p.MemoryID == "" || len(p.MemoryID) > 200 || strings.ContainsFunc(p.MemoryID, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '.'
		}) {
			return invalid()
		}
	}
	req := permission.Request{Who: "Marshal"}
	switch p.Action {
	case "read", "continue":
		req.Kind, req.Object, req.Scope = "read", p.Path, "this session only, read-only"
		req.Reason = "/permission read allow " + p.Path
		if p.Action == "continue" {
			req.ContinuationProvider = p.Provider
			req.Reason = "/continue " + p.Provider + " " + p.Path
		}
	case "setting":
		req.Kind, req.Object = "marshal-command", "/marshal settings "+p.Key+" "+p.Value
		req.Scope, req.Reason = "This project, from the next run.", "Change this setting as proposed."
	case "harness-verify":
		req.Kind, req.Object = "marshal-command", "/harness verify "+p.Provider
		if p.Model != "" {
			req.Object += " " + p.Model
		}
		req.Scope, req.Reason = "This project.", "Check this provider's setup."
	case "memory":
		if err := h.runtime.MCPService(nil).ValidateProposalMemory(ctx, p.MemoryID); err != nil {
			return nil, true, err
		}
		found := false
		for _, rec := range h.runtime.ContinuationCandidates() {
			if rec.ID == p.MemoryID {
				req = MemoryPermissionRequest(rec)
				req.Who = "Marshal"
				found = true
				break
			}
		}
		if !found {
			return nil, true, errors.New("memory candidate does not exist in the live runtime")
		}
	default:
		return nil, false, nil
	}
	return func(id string) error {
		req.ProposalID = id
		return h.QueuePermission(req)
	}, true, nil
}

// SubmitProposal dispatches supported permission, intake, question and Goal actions in the host.
// Composition supplies a fallback only for interactive actions not yet hosted.
func (h *ExecutionHost) SubmitProposal(ctx context.Context, launch MCPLaunch, raw json.RawMessage, fallback func(MCPProposalInput) (func(string) error, error)) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, os.ErrClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	submission := &hostProposalSubmission{cancel: cancel}
	if h.proposalSubmissions == nil {
		h.proposalSubmissions = make(map[*hostProposalSubmission]struct{})
	}
	h.proposalSubmissions[submission] = struct{}{}
	if h.proposalDispatches == nil {
		h.proposalDispatches = make(map[string]*hostProposalDispatch)
	}
	dispatch := h.proposalDispatches[launch.ID]
	if dispatch == nil {
		dispatch = &hostProposalDispatch{slot: make(chan struct{}, 1)}
		h.proposalDispatches[launch.ID] = dispatch
	}
	dispatch.users++
	h.wg.Add(1)
	h.mu.Unlock()
	defer func() {
		cancel()
		h.mu.Lock()
		delete(h.proposalSubmissions, submission)
		dispatch.users--
		if dispatch.users == 0 {
			delete(h.proposalDispatches, launch.ID)
		}
		h.mu.Unlock()
		h.wg.Done()
	}()
	// A detached broker need not have a Workspace lease mutex. Keep receipt
	// inspection, admission and application serialized for each launch here,
	// including composition fallbacks. Waiting submissions remain cancellable.
	select {
	case dispatch.slot <- struct{}{}:
		defer func() { <-dispatch.slot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return h.runtime.MCPService(h.QueuePermission).SubmitProposal(ctx, launch, raw, func(input MCPProposalInput) (func(string) error, error) {
		manual, err := h.runtime.ManualWorkMode(ctx)
		if err != nil {
			return nil, err
		}
		if manual && !ManualProposalAllowed(input.Action) {
			return nil, ErrManualStageRequiresOwner
		}
		apply, handled, err := h.preparePermissionProposal(ctx, input.Payload)
		if handled {
			return apply, err
		}
		if input.Action == "goal" {
			return h.prepareGoalProposal(ctx, launch, input.Payload)
		}
		if input.Action == "ask" {
			var p struct{ Question, Choices string }
			if err := json.Unmarshal(input.Payload, &p); err != nil {
				return nil, err
			}
			choices, err := ParseOwnerQuestionChoices(p.Choices)
			if err != nil || len(input.Payload)+len("MARSHAL_PROPOSAL ") > proposalmcp.MaxProposalBytes || strings.TrimSpace(p.Question) == "" || len(p.Question) > 300 || strings.ContainsFunc(p.Question+p.Choices, unicode.IsControl) {
				return nil, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, errors.New("invalid owner question"))
			}
			source := OwnerQuestionSource{Launch: launch.ID, Owner: launch.Owner, Provider: launch.Provider, Session: launch.Session}
			return func(id string) error {
				if err := h.openOwnerQuestion(ctx, source, id, p.Question, choices); err != nil {
					return err
				}
				if err := h.runtime.store.ResolveMarshalProposal(ctx, h.runtime.ProjectID(), id, "applied"); err != nil {
					return err
				}
				return h.runtime.MCPService(nil).RecordProposalState(ctx, id, "applied", "owner question opened")
			}, nil
		}
		if fallback == nil {
			return nil, model.ErrUnavailable
		}
		return fallback(input)
	})
}
