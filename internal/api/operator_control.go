package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

var (
	_ control.Client        = (*Client)(nil)
	_ control.SessionClient = (*Client)(nil)
)

// sessionWire is a session operation on the socket. The payload is decoded by
// the operation's name, so a new operation changes nothing for the others.
type sessionWire struct {
	RequestID string `json:",omitempty"`
	ProjectID string `json:",omitempty"`
	Session   string `json:",omitempty"`
	Operation string
	Payload   json.RawMessage `json:",omitempty"`
}

func decodeSessionCommand(body []byte) (control.SessionCommand, error) {
	var wire sessionWire
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return control.SessionCommand{}, fmt.Errorf("%w: malformed JSON", model.ErrInvalid)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return control.SessionCommand{}, fmt.Errorf("%w: trailing JSON", model.ErrInvalid)
	}
	// The operation is known only now, after the body was read up to maxSessionBody.
	if len(body) > maxRequestBody && wire.Operation != (control.PutAttachment{}).Name() {
		return control.SessionCommand{}, fmt.Errorf("%w: the request is too large: it has at most %d MiB", model.ErrInvalid, maxRequestBody>>20)
	}
	op, err := control.DecodeSessionOperation(wire.Operation, wire.Payload)
	if err != nil {
		return control.SessionCommand{}, err
	}
	return control.SessionCommand{RequestID: wire.RequestID, ProjectID: wire.ProjectID, Session: wire.Session, Operation: op}, nil
}

// SessionOperation sends one operation on a hosted conversation. It is always
// a POST, because a read needs the operator credential as well.
func (c *Client) SessionOperation(ctx context.Context, command control.SessionCommand) (control.SessionReply, error) {
	if err := command.Validate(); err != nil {
		return control.SessionReply{}, err
	}
	payload, err := json.Marshal(command.Operation)
	if err != nil {
		return control.SessionReply{}, fmt.Errorf("encode session operation: %w", err)
	}
	wire := sessionWire{RequestID: command.RequestID, ProjectID: command.ProjectID, Session: command.Session, Operation: command.Operation.Name(), Payload: payload}
	var reply control.SessionReply
	_, err = c.do(ctx, http.MethodPost, operatorSessionPath, wire, &reply)
	// A host of an earlier version answers with a plain "404 page not found",
	// which begins with a number where the reply has an object.
	var notReply *json.UnmarshalTypeError
	if errors.As(err, &notReply) && notReply.Value == "number" && notReply.Field == "" {
		return control.SessionReply{}, fmt.Errorf("%w: %w: the running host is an earlier version without %s", model.ErrUnavailable, control.ErrNoSessionOperations, wire.Operation)
	}
	if err != nil {
		return control.SessionReply{}, err
	}
	return reply, nil
}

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
