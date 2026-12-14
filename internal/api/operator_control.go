package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

var _ control.Client = (*Client)(nil)

// Snapshot supports the copied observations exposed by the operator endpoint.
func (c *Client) Snapshot(ctx context.Context, query control.Query) (control.Snapshot, error) {
	switch q := query.(type) {
	case control.Runs:
		return c.OperatorSnapshot(ctx, "")
	case control.Run:
		return c.OperatorSnapshot(ctx, q.ID)
	case control.MarshalExecution:
		var snapshot control.Snapshot
		_, err := c.do(ctx, http.MethodGet, "/v1/operator/snapshot?execution="+url.QueryEscape(q.ID), nil, &snapshot)
		return snapshot, err
	default:
		return control.Snapshot{}, model.ErrInvalid
	}
}

// Submit preserves the bound command across IPC. The server's confinement
// credential gate remains authoritative, including for same-account clients.
func (c *Client) Submit(ctx context.Context, command control.Command) (control.Receipt, error) {
	if command.Operation == nil {
		return control.Receipt{}, model.ErrInvalid
	}
	wire := OperatorCommand{RequestID: command.RequestID, ProjectID: command.ProjectID, SessionID: command.SessionID, TargetID: command.TargetID, IdempotencyKey: command.IdempotencyKey, ExpectedRevision: command.ExpectedRevision, Operation: command.Operation.Name()}
	switch op := command.Operation.(type) {
	case control.MarshalApprove:
		wire.PlanApproval = op
	case control.MarshalAuthorizeDelivery:
		wire.Delivery = op
	case control.MarshalAmendDecide:
		wire.AmendDecision = op
	case control.MarshalAmend:
		wire.Amend = op
	case control.MarshalPlan:
		wire.Plan = op
	case control.ManualPlanning:
		wire.ManualPlanning = &op
	case control.MarshalStop:
		wire.AttemptID = op.AttemptID
	case control.MarshalUsePlan:
		if op != (control.MarshalUsePlan{}) {
			wire.UsePlan = &op
		}
	case control.MarshalResume:
		if op != (control.MarshalResume{}) {
			wire.Resume = &op
		}
	case control.MarshalRunAction:
		wire.RunAction = op
	case control.ApprovalDecide:
		wire.Decision = op
	case control.ChatDecide:
		wire.ChatDecision = op
	case control.ChatSend:
		wire.Chat = op
	}
	return c.OperatorSubmit(ctx, wire)
}

func (c *Client) Receipt(ctx context.Context, requestID string) (control.Receipt, error) {
	return c.OperatorReceipt(ctx, requestID)
}

type operatorSubscription struct {
	events chan control.Event
	cancel context.CancelFunc
	once   sync.Once
}

func (s *operatorSubscription) Events() <-chan control.Event { return s.events }
func (s *operatorSubscription) Close()                       { s.once.Do(s.cancel) }

func (c *Client) Subscribe(ctx context.Context, cursor control.Cursor) (control.Subscription, error) {
	ctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/v1/operator/events?epoch="+url.QueryEscape(cursor.HostEpoch), nil)
	if err != nil {
		cancel()
		return nil, err
	}
	response, err := c.HTTP().Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		return nil, fmt.Errorf("operator events: HTTP %d", response.StatusCode)
	}
	sub := &operatorSubscription{events: make(chan control.Event, 32), cancel: cancel}
	go func() {
		defer close(sub.events)
		defer sub.Close()
		defer response.Body.Close()
		scanner := bufio.NewScanner(response.Body)
		scanner.Buffer(make([]byte, 4096), 4<<20)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var event control.Event
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event) != nil {
				return
			}
			select {
			case sub.events <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	return sub, nil
}
