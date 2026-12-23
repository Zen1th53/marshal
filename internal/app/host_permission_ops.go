package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// HostPermissionRules is what the Board of a host lends to the operations that
// show and answer the agent's permission requests.
type HostPermissionRules struct {
	// Decide carries out the owner's answer to a request that the Board holds.
	// It is the same path that an answer at the Board takes.
	Decide func(ctx context.Context, req permission.Request, allow bool, source string) error
	// AsRoot reports a tool call that would run something as root. Such a
	// request is never offered and never allowed.
	AsRoot func(ask chattransport.PermissionAsk) bool
	// SessionDecision identifies a Board copy of a hosted ask for display only.
	// An empty ID leaves the Board request independent.
	SessionDecision func(permission.Request) string
}

type hostPermissionBinding struct {
	HostPermissionRules
	mu        sync.Mutex
	answering map[control.Ref]bool
}

// hostPermissionRules is by *ExecutionHost. An entry goes when its host ends.
var hostPermissionRules sync.Map

// BindPermissionRules installs the rules of the host's Board. A Board that takes
// over from another one replaces its rules.
func (h *ExecutionHost) BindPermissionRules(rules HostPermissionRules) error {
	if rules.Decide == nil || rules.AsRoot == nil {
		return model.ErrInvalid
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return model.ErrUnavailable
	}
	if _, bound := hostPermissionRules.Swap(h, &hostPermissionBinding{HostPermissionRules: rules, answering: map[control.Ref]bool{}}); bound {
		return nil
	}
	go func() {
		<-h.done
		hostPermissionRules.Delete(h)
	}()
	return nil
}

func (h *ExecutionHost) permissionRules() (*hostPermissionBinding, error) {
	if value, ok := hostPermissionRules.Load(h); ok {
		return value.(*hostPermissionBinding), nil
	}
	return nil, fmt.Errorf("%w: this host cannot show permission requests yet", model.ErrUnavailable)
}

// PermissionRef names a request to a client. Its key is not for a client: it has
// the technical details that are never shown.
func PermissionRef(req permission.Request) control.Ref {
	return control.Ref("ask-" + decisionInputDigest([]byte("permission request"), []byte(req.Key())))
}

func init() {
	registerSessionOperation(func(_ context.Context, h *ExecutionHost, _ control.SessionCommand, _ control.ListPermissions) (control.SessionReply, error) {
		rules, err := h.permissionRules()
		if err != nil {
			return control.SessionReply{}, err
		}
		list := &control.PermissionList{Requests: []control.PermissionRequest{}}
		// A hosted chat also shares its asks with the Board. Keep the session
		// card, including any questions, only dropping a copy when that exact
		// decision is present in this reply.
		listed := make(map[string]bool)
		for _, open := range h.Sessions().openAsks(rules) {
			list.Requests = append(list.Requests, open.onWire())
			listed[open.Decision.ID] = true
		}
		for _, req := range h.toolPermissions(rules) {
			if rules.SessionDecision != nil && listed[rules.SessionDecision(req)] {
				continue
			}
			list.Requests = append(list.Requests, toolPermissionOnWire(req))
		}
		slices.SortFunc(list.Requests, func(a, b control.PermissionRequest) int { return strings.Compare(string(a.ID), string(b.ID)) })
		return control.SessionReply{Permissions: list}, nil
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, _ control.SessionCommand, op control.AnswerPermission) (control.SessionReply, error) {
		return control.SessionReply{}, h.answerPermission(ctx, op)
	})
}

// toolPermissions are the tool calls that wait at the Board. Other requests
// there have cards of their own.
func (h *ExecutionHost) toolPermissions(rules *hostPermissionBinding) []permission.Request {
	return slices.DeleteFunc(h.PendingPermissions(), func(req permission.Request) bool {
		tool, summary, _ := strings.Cut(req.Object, " ")
		return req.Kind != MarshalToolPermissionKind || rules.AsRoot(chattransport.PermissionAsk{ToolName: tool, Summary: summary})
	})
}

func toolPermissionOnWire(req permission.Request) control.PermissionRequest {
	tool, summary, _ := strings.Cut(req.Object, " ")
	provider := req.Who
	if _, in, ok := strings.Cut(req.Who, "("); ok {
		provider = strings.TrimSuffix(in, ")")
	}
	out := control.PermissionRequest{ID: PermissionRef(req), Tool: maskDecisionText(tool), Summary: control.Text(maskDecisionText(summary)), Run: journalRef(req.RunID)}
	if control.Ref(provider).Valid() {
		out.Provider = control.Ref(provider)
	}
	return out
}

type hostOpenAsk struct {
	session *HostSession
	HostAsk
}

func (a hostOpenAsk) onWire() control.PermissionRequest {
	ask := a.Seen.Ask
	out := control.PermissionRequest{
		ID: control.Ref(a.Decision.ID), Session: control.Ref(a.session.id), Provider: journalRef(a.session.provider),
		Tool: chattransport.OneLine(maskDecisionText(ask.ToolName), 200),
	}
	input := maskToolInput(ask.Input, a.session.outbox.mask)
	out.Summary = control.Text(describeToolInput(input) + describeToolChanges(input))
	out.NeedsAnswers = len(a.Seen.Questions) > 0
	for _, q := range a.Seen.Questions {
		if !control.Ref(q.ID).Valid() {
			out.Questions = nil // an answer could not name it
			break
		}
		question := control.PermissionQuestion{ID: control.Ref(q.ID), Header: control.Text(q.Header), Text: control.Text(q.Text), Multiple: q.Multiple, FreeText: q.FreeText, Secret: q.Secret}
		for _, o := range q.Options {
			question.Options = append(question.Options, control.PermissionOption{Label: control.Text(o.Label), Description: control.Text(o.Description)})
		}
		out.Questions = append(out.Questions, question)
	}
	return out
}

// openAsks are the requests of the running conversations.
func (s *HostSessions) openAsks(rules *hostPermissionBinding) (asks []hostOpenAsk) {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	var open []*HostSession
	for _, c := range s.open {
		open = append(open, c)
	}
	s.mu.Unlock()
	for _, c := range open {
		for _, ask := range c.Asks() {
			if !rules.AsRoot(*ask.Seen.Ask) {
				asks = append(asks, hostOpenAsk{session: c, HostAsk: ask})
			}
		}
	}
	return asks
}

// answerPermission carries out the owner's answer, once. SessionOperation has
// checked that it is the owner's.
func (h *ExecutionHost) answerPermission(ctx context.Context, op control.AnswerPermission) error {
	rules, err := h.permissionRules()
	if err != nil {
		return err
	}
	rules.mu.Lock()
	if rules.answering[op.ID] {
		rules.mu.Unlock()
		return fmt.Errorf("%w: this permission is already being answered", model.ErrConflict)
	}
	rules.answering[op.ID] = true
	rules.mu.Unlock()
	defer func() {
		rules.mu.Lock()
		delete(rules.answering, op.ID)
		rules.mu.Unlock()
	}()

	for _, open := range h.Sessions().openAsks(rules) {
		if control.Ref(open.Decision.ID) != op.ID {
			continue
		}
		if len(open.Seen.Questions) > 0 && op.Allow {
			return fmt.Errorf("%w: this request asks questions; answer them in its conversation", model.ErrInvalid)
		}
		return hostSessionError(open.session.Decide(ctx, HostAnswer{ID: open.Decision.ID, Allow: op.Allow, Message: op.Reason, Surface: "terminal"}))
	}
	for _, req := range h.toolPermissions(rules) {
		if PermissionRef(req) != op.ID {
			continue
		}
		source := "operator terminal"
		if op.Reason != "" {
			source += "; reason=" + chattransport.OneLine(maskDecisionText(op.Reason), 200)
		}
		if err := rules.Decide(ctx, req, op.Allow, source); err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return errPermissionGone
			}
			return err
		}
		return nil
	}
	return errPermissionGone
}

var errPermissionGone = fmt.Errorf("%w: the Marshal no longer waits for this permission", model.ErrNotFound)
