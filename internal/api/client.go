package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// ErrRuntimeNotRunning marks the case where no background service is listening
// on the project's runtime socket, so a plain message can be shown for it.
var ErrRuntimeNotRunning = errors.New("marshal runtime is not running")

// ErrNotSent is ErrRuntimeNotRunning when there was no connection at all, so
// that the request cannot have had any effect.
var ErrNotSent = fmt.Errorf("%w", ErrRuntimeNotRunning)

// ErrNoAnswer is ErrRuntimeNotRunning when the service was reached but its
// answer was lost, so that the request may have had its effect.
var ErrNoAnswer error = noAnswer{}

type noAnswer struct{}

func (noAnswer) Error() string {
	return "marshal runtime was reached but did not answer; the request may have been carried out"
}

func (noAnswer) Is(target error) bool { return target == ErrRuntimeNotRunning }

type Client struct {
	http       *http.Client
	operator   bool
	connection *operatorConnection
}

type operatorConnection struct {
	mu         sync.Mutex
	runtimeDir string
	endpoint   workerlaunch.OperatorEndpoint
	http       *http.Client
}

func NewClient(socket string) *Client {
	return &Client{http: unixHTTP(socket)}
}

func unixHTTP(socket string) *http.Client {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", socket)
	}}
	return &http.Client{Transport: transport, Timeout: 15 * time.Minute}
}

// NewOperatorClient connects only through the account's private operator directory.
func NewOperatorClient(runtimeDir string) (*Client, error) {
	endpoint, err := workerlaunch.FindOperatorEndpoint(runtimeDir)
	if err != nil {
		endpoint.Socket, err = workerlaunch.OperatorSocket(runtimeDir)
		if err != nil {
			return nil, err
		}
	}
	return &Client{operator: true, connection: &operatorConnection{
		runtimeDir: runtimeDir, endpoint: endpoint, http: unixHTTP(endpoint.Socket),
	}}, nil
}

// operatorHTTP keeps the credential and the transport paired if the lifecycle
// owner restarts and publishes a socket under a different HOME.
func (c *Client) operatorHTTP() (*http.Client, string) {
	conn := c.connection
	if conn == nil {
		return c.http, ""
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if endpoint, err := workerlaunch.FindOperatorEndpoint(conn.runtimeDir); err == nil && endpoint != conn.endpoint {
		conn.http.CloseIdleConnections()
		conn.endpoint, conn.http = endpoint, unixHTTP(endpoint.Socket)
	}
	return conn.http, conn.endpoint.Credential
}

func (c *Client) HTTP() *http.Client {
	client, _ := c.operatorHTTP()
	return client
}

func (c *Client) Version(ctx context.Context) (Version, string, error) {
	var value Version
	id, err := c.do(ctx, http.MethodGet, "/v1/version", nil, &value)
	return value, id, err
}

func (c *Client) Status(ctx context.Context) (app.Status, string, error) {
	var value app.Status
	id, err := c.do(ctx, http.MethodGet, "/v1/status", nil, &value)
	return value, id, err
}

func (c *Client) RegisterAgent(ctx context.Context, input app.RegisterAgentRequest) (model.Agent, string, error) {
	var value model.Agent
	id, err := c.do(ctx, http.MethodPost, "/v1/agents", input, &value)
	return value, id, err
}

func (c *Client) Agents(ctx context.Context) ([]model.Agent, string, error) {
	var value []model.Agent
	id, err := c.do(ctx, http.MethodGet, "/v1/agents", nil, &value)
	return value, id, err
}

func (c *Client) ImportTasks(ctx context.Context, input []model.Task) (model.ImportResult, string, error) {
	var value model.ImportResult
	id, err := c.do(ctx, http.MethodPost, "/v1/tasks/import", input, &value)
	return value, id, err
}

func (c *Client) Tasks(ctx context.Context) ([]model.Task, string, error) {
	var value []model.Task
	id, err := c.do(ctx, http.MethodGet, "/v1/tasks", nil, &value)
	return value, id, err
}

func (c *Client) Task(ctx context.Context, taskID string) (model.Task, string, error) {
	var value model.Task
	id, err := c.do(ctx, http.MethodGet, "/v1/tasks/"+taskID, nil, &value)
	return value, id, err
}

func (c *Client) Claim(ctx context.Context, input app.ClaimRequest) (app.ClaimResult, string, error) {
	var value app.ClaimResult
	id, err := c.do(ctx, http.MethodPost, "/v1/tasks/"+input.TaskID+"/claim", input, &value)
	return value, id, err
}

func (c *Client) Release(ctx context.Context, input app.ReleaseRequest) (string, error) {
	return c.do(ctx, http.MethodPost, "/v1/tasks/"+input.TaskID+"/release", input, nil)
}

func (c *Client) Run(ctx context.Context, input app.RunRequest) (app.RunResult, string, error) {
	var value app.RunResult
	id, err := c.do(ctx, http.MethodPost, "/v1/tasks/"+input.TaskID+"/run", input, &value)
	return value, id, err
}

func (c *Client) Events(ctx context.Context) ([]model.Event, string, error) {
	var value []model.Event
	id, err := c.do(ctx, http.MethodGet, "/v1/events", nil, &value)
	return value, id, err
}

func (c *Client) Artifacts(ctx context.Context) ([]model.Artifact, string, error) {
	var value []model.Artifact
	id, err := c.do(ctx, http.MethodGet, "/v1/artifacts", nil, &value)
	return value, id, err
}

func (c *Client) Verify(ctx context.Context, input app.VerifyRequest) (app.VerifyResult, string, error) {
	var value app.VerifyResult
	id, err := c.do(ctx, http.MethodPost, "/v1/verify", input, &value)
	return value, id, err
}

func (c *Client) Reconcile(ctx context.Context, input app.ReconcileRequest) (app.ReconciliationReport, string, error) {
	var value app.ReconciliationReport
	id, err := c.do(ctx, http.MethodPost, "/v1/reconcile", input, &value)
	return value, id, err
}

func (c *Client) CancelTask(ctx context.Context, taskID string) (string, error) {
	return c.do(ctx, http.MethodPost, "/v1/tasks/"+taskID+"/cancel", nil, nil)
}

func (c *Client) do(ctx context.Context, method, path string, input, output any) (string, error) {
	var body bytes.Buffer
	if input != nil {
		if err := json.NewEncoder(&body).Encode(input); err != nil {
			return "", fmt.Errorf("encode API request: %w", err)
		}
		// The server stops reading such a body, and its reason could be lost
		// with the connection.
		limit := maxRequestBody
		if wire, ok := input.(sessionWire); ok && wire.Operation == (control.PutAttachment{}).Name() {
			limit = maxSessionBody
		}
		if body.Len() > limit {
			return "", tooLarge(limit)
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, &body)
	if err != nil {
		return "", fmt.Errorf("create API request: %w", err)
	}
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	client, credentialPath := c.operatorHTTP()
	if c.operator && (method == http.MethodPost || path == operatorBoardStatusPath || path == operatorBoardFailurePath || path == operatorCodexAccountPath || path == operatorProviderHomesPath) {
		readCredential := workerlaunch.ReadOperator
		if credentialPath != "" {
			readCredential = func() (string, error) { return workerlaunch.ReadOperatorAt(credentialPath) }
		}
		token, err := readCredential()
		if err != nil {
			return "", fmt.Errorf("%w: operator credential unavailable", model.ErrPolicyDenied)
		}
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		if op := (*net.OpError)(nil); errors.As(err, &op) && op.Op == "dial" {
			return "", fmt.Errorf("%w: %w: connect to local runtime: %v", model.ErrUnavailable, ErrNotSent, err)
		}
		return "", fmt.Errorf("%w: %w: connect to local runtime: %v", model.ErrUnavailable, ErrNoAnswer, err)
	}
	defer response.Body.Close()
	var envelope Envelope
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		return "", fmt.Errorf("decode API response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return envelope.RequestID, remoteError(envelope.Error)
	}
	if output != nil && len(envelope.Data) != 0 {
		if err := json.Unmarshal(envelope.Data, output); err != nil {
			return envelope.RequestID, fmt.Errorf("decode API result: %w", err)
		}
	}
	return envelope.RequestID, nil
}
