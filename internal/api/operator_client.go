package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// OperatorCommand is the versioned wire union. It accepts only named domain
// operations; arbitrary commands and caller-supplied principals are excluded.
type OperatorCommand struct {
	RequestID        string
	ProjectID        string
	SessionID        string
	TargetID         string
	IdempotencyKey   string
	ExpectedRevision int64
	Operation        string
	RunAction        control.MarshalRunAction
	Decision         control.ApprovalDecide
	Chat             control.ChatSend
	ChatDecision     control.ChatDecide
	AmendDecision    control.MarshalAmendDecide
	Amend            control.MarshalAmend
	Plan             control.MarshalPlan
	PlanApproval     control.MarshalApprove
	ManualPlanning   *control.ManualPlanning `json:",omitempty"`
	AttemptID        string                  `json:",omitempty"`
	Delivery         control.MarshalAuthorizeDelivery
	UsePlan          *control.MarshalUsePlan `json:",omitempty"`
	Resume           *control.MarshalResume  `json:",omitempty"`
}

func (w OperatorCommand) Command() (control.Command, error) {
	var op control.Operation
	switch w.Operation {
	case "run/pause":
		op = control.RunPause{}
	case "run/interrupt":
		op = control.RunInterrupt{}
	case "run/resume":
		op = control.RunResume{}
	case "run/stop":
		op = control.RunStop{}
	case "task/retry":
		op = control.TaskRetry{}
	case "marshal/approve":
		op = w.PlanApproval
	case "marshal/amend-decide":
		op = w.AmendDecision
	case "marshal/amend":
		op = w.Amend
	case "marshal/plan":
		op = w.Plan
	case "marshal/manual":
		if w.ManualPlanning == nil {
			return control.Command{}, model.ErrInvalid
		}
		op = *w.ManualPlanning
	case "marshal/use-plan":
		op = control.MarshalUsePlan{}
		if w.UsePlan != nil {
			op = *w.UsePlan
		}
	case "marshal/close":
		op = control.MarshalClose{}
	case "marshal/authorize-delivery":
		op = w.Delivery
	case "marshal/execute":
		op = control.MarshalExecute{}
	case "marshal/resume":
		op = control.MarshalResume{}
		if w.Resume != nil {
			op = *w.Resume
		}
	case "marshal/run-action":
		op = w.RunAction
	case "approval/decide":
		op = w.Decision
	case "chat/decide":
		op = w.ChatDecision
	case "chat/send":
		op = w.Chat
	case "marshal/stop":
		op = control.MarshalStop{AttemptID: w.AttemptID}
	default:
		return control.Command{}, fmt.Errorf("%w: unknown operator operation %q", model.ErrInvalid, w.Operation)
	}
	if w.RequestID == "" || w.IdempotencyKey == "" || w.TargetID == "" || w.ExpectedRevision < 0 {
		return control.Command{}, fmt.Errorf("%w: incomplete operator command", model.ErrInvalid)
	}
	return control.Command{RequestID: w.RequestID, ProjectID: w.ProjectID, SessionID: w.SessionID, TargetID: w.TargetID, IdempotencyKey: w.IdempotencyKey, ExpectedRevision: w.ExpectedRevision, Operation: op}, nil
}

func (c *Client) OperatorSnapshot(ctx context.Context, runID string) (control.Snapshot, error) {
	var value control.Snapshot
	_, err := c.do(ctx, http.MethodGet, "/v1/operator/snapshot?run="+url.QueryEscape(runID), nil, &value)
	return value, err
}

// OperatorMarshalExecution reads the host's admitted execution. An empty ID
// selects the latest admission without creating or resuming any work.
func (c *Client) OperatorMarshalExecution(ctx context.Context, runID string) (control.MarshalExecutionState, error) {
	var value control.Snapshot
	_, err := c.do(ctx, http.MethodGet, "/v1/operator/snapshot?execution="+url.QueryEscape(runID), nil, &value)
	return value.MarshalExecution, err
}

func (c *Client) OperatorSubmit(ctx context.Context, command OperatorCommand) (control.Receipt, error) {
	if _, err := command.Command(); err != nil {
		return control.Receipt{}, err
	}
	path := "/v1/operator/submit"
	if command.Operation == "marshal/manual" {
		path = "/v1/operator/manual"
	}
	var value control.Receipt
	_, err := c.do(ctx, http.MethodPost, path, command, &value)
	return value, err
}

func (c *Client) OperatorReceipt(ctx context.Context, requestID string) (control.Receipt, error) {
	var value control.Receipt
	_, err := c.do(ctx, http.MethodGet, "/v1/operator/receipt/"+url.PathEscape(requestID), nil, &value)
	return value, err
}

func (c *Client) OperatorBoardLink(ctx context.Context) (string, error) {
	if _, err := c.do(ctx, http.MethodGet, "/v1/operator/version", nil, nil); err != nil {
		return "", err
	}
	var value struct{ URL string }
	_, err := c.do(ctx, http.MethodPost, "/v1/operator/board/link", nil, &value)
	return value.URL, err
}

// OperatorBoardLinkReused reads the host's replay notice without spending a link.
func (c *Client) OperatorBoardLinkReused(ctx context.Context) (bool, error) {
	var value struct{ LinkReused bool }
	_, err := c.do(ctx, http.MethodGet, operatorBoardStatusPath, nil, &value)
	return value.LinkReused, err
}

// OperatorBoardFailure reads or updates the host's transient Board status.
func (c *Client) OperatorBoardFailure(ctx context.Context, update *app.CommandFailureUpdate) (app.CommandFailureState, error) {
	var state app.CommandFailureState
	if update == nil {
		_, err := c.do(ctx, http.MethodGet, operatorBoardFailurePath, nil, &state)
		return state, err
	}
	_, err := c.do(ctx, http.MethodPost, operatorBoardFailurePath, update, &state)
	return state, err
}

// OperatorVersion probes readiness without issuing a browser token or mutating state.
func (c *Client) OperatorVersion(ctx context.Context) (struct{ Version, ProjectID string }, error) {
	var value struct{ Version, ProjectID string }
	_, err := c.do(ctx, http.MethodGet, "/v1/operator/version", nil, &value)
	return value, err
}

// OperatorCodexAccount reads the dispatch account, or sets a listed label.
func (c *Client) OperatorCodexAccount(ctx context.Context, label string) (app.OperatorCodexState, error) {
	var state app.OperatorCodexState
	if label == "" {
		_, err := c.do(ctx, http.MethodGet, operatorCodexAccountPath, nil, &state)
		return state, err
	}
	_, err := c.do(ctx, http.MethodPost, operatorCodexAccountPath, struct{ Label string }{label}, &state)
	return state, err
}
