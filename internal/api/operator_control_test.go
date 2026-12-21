package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestOperatorControlPreservesMutationBindings(t *testing.T) {
	operations := []control.Operation{
		control.ChatDecide{Launch: "launch", Owner: "owner", Provider: "codex", Session: "native", AskID: "call", AskProvider: "codex", ToolName: "Read", Input: `{ "path": "file" }`, Summary: "read file", Allow: true, Message: "reviewed"},
		control.RunPause{}, control.RunResume{}, control.RunStop{}, control.TaskRetry{},
		control.MarshalPlan{Goal: "write file"},
		control.ManualPlanning{Stage: "architecture", Text: "write file"},
		control.ManualPlanning{Stage: "review", Text: "order-1", TaskDigest: "attempt", ReviewProvider: "codex"},
		control.MarshalAmendDecide{Digest: "reviewed-amendment", Approve: true},
		control.MarshalAmend{Reason: "a clarify scope"},
		control.MarshalAuthorizeDelivery{Digest: "reviewed-delivery"},
		control.MarshalApprove{Reviewed: control.PlanApprovalSnapshot{PackDigest: "reviewed", Revision: 3}},
		control.MarshalClose{}, control.MarshalUsePlan{}, control.MarshalExecute{}, control.MarshalResume{}, control.MarshalStop{}, control.MarshalStop{AttemptID: "manual-request"},
		control.MarshalRunAction{Action: "retry", TaskID: "task", Worker: "codex", Reason: "reviewed", TaskDigest: "attempt", FreshSession: true},
		control.ApprovalDecide{Digest: "reviewed-digest", Approve: true, Reason: "reviewed"},
		control.ChatSend{Launch: "launch", Owner: "owner", Provider: "codex", Session: "native", TurnID: "turn", Text: "continue"},
	}
	var received control.Command
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire OperatorCommand
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Error(err)
		}
		var err error
		received, err = wire.Command()
		if (wire.Operation == "marshal/manual") != (r.URL.Path == "/v1/operator/manual") {
			t.Errorf("unexpected endpoint %s for %s", r.URL.Path, wire.Operation)
		}
		if err != nil {
			t.Error(err)
		}
		data, _ := json.Marshal(control.Receipt{RequestID: wire.RequestID, State: control.Completed})
		json.NewEncoder(w).Encode(Envelope{Data: data})
	}))
	defer server.Close()
	client := &Client{http: server.Client()}
	// Route the normal client's fixed local URL to the test endpoint.
	client.http.Transport = operatorTestTransport{base: server.Client().Transport, target: server.URL}
	for _, op := range operations {
		command := control.Command{RequestID: "request", IdempotencyKey: "key", ProjectID: "project", SessionID: "session", TargetID: "target", ExpectedRevision: 7, Operation: op}
		receipt, err := client.Submit(t.Context(), command)
		if err != nil || received != command || receipt.RequestID != command.RequestID {
			t.Fatalf("%s: received=%+v receipt=%+v err=%v", op.Name(), received, receipt, err)
		}
	}
	if _, err := client.Submit(t.Context(), control.Command{}); !errors.Is(err, model.ErrInvalid) {
		t.Fatal(err)
	}
}

type operatorTestTransport struct {
	base   http.RoundTripper
	target string
}

func (t operatorTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	parsed, err := http.NewRequest(req.Method, t.target+req.URL.RequestURI(), req.Body)
	if err != nil {
		return nil, err
	}
	req.URL = parsed.URL
	return t.base.RoundTrip(req)
}

func TestOperatorControlSubscriptionCanDetachAndResync(t *testing.T) {
	runtime, _ := apiRuntime(t)
	host := control.NewHub("host", 4)
	server := httptest.NewServer(NewConfinedOperatorServer(runtime, &operatorEventClient{hub: host}, nil).operator)
	defer server.Close()
	client := &Client{http: &http.Client{Transport: operatorTestTransport{base: http.DefaultTransport, target: server.URL}}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for range 2 {
		sub, err := client.Subscribe(ctx, control.Cursor{})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case event := <-sub.Events():
			if event.Kind != control.ResyncRequired || event.Cursor.HostEpoch != "host" {
				t.Fatalf("%+v", event)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		sub.Close()
		host.Publish("run", 2)
	}
}

type operatorEventClient struct {
	control.Client
	hub *control.Hub
}

func (c *operatorEventClient) Subscribe(ctx context.Context, cursor control.Cursor) (control.Subscription, error) {
	return c.hub.Subscribe(ctx, cursor)
}
