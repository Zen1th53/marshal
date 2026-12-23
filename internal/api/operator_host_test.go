package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

const hostClientEnv = "MARSHAL_TEST_HOST_CLIENT"

type hostTestBoard struct{}

func (hostTestBoard) Link() (string, error) { return "", nil }
func (hostTestBoard) LinkReused() bool      { return false }
func (hostTestBoard) CommandFailure(*app.CommandFailureUpdate) app.CommandFailureState {
	return app.CommandFailureState{}
}
func (hostTestBoard) Done() <-chan struct{} { return nil }
func (hostTestBoard) Close()                {}

// The terminal of the test below: it sends a message, follows the events and
// waits to be killed.
func TestHostClientProcess(t *testing.T) {
	runtimeDir := os.Getenv(hostClientEnv)
	if runtimeDir == "" {
		t.Skip("only the other test starts it")
	}
	client, err := NewOperatorClient(runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.OperatorSubmit(t.Context(), OperatorCommand{RequestID: "r", IdempotencyKey: "r", TargetID: "chat", Operation: "chat/send",
		Chat: control.ChatSend{Session: "chat", TurnID: "one", Text: "a long task"}}); err != nil {
		t.Fatal(err)
	}
	transport, _ := client.operatorHTTP()
	response, err := transport.Get("http://marshal/v1/operator/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	_, _ = os.Stdout.WriteString("following\n")
	time.Sleep(time.Minute)
}

func TestConversationOutlivesAKilledClient(t *testing.T) {
	_, _ = operatorSecret(t) // a user folder with a credential
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	root := testgit.New(t).Path()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hosts, done := make(chan *app.ExecutionHost, 1), make(chan error, 1)
	go func() {
		var host *app.ExecutionHost
		done <- app.ServeHost(ctx, root, app.HostAdapters{
			StartBoard: func(_ context.Context, _ *app.Runtime, h *app.ExecutionHost) (app.HostBoard, error) {
				host = h
				return hostTestBoard{}, nil
			},
			ServeRuntime: func(ctx context.Context, _ *app.Runtime, _ string) error { <-ctx.Done(); return nil },
			ServeOperator: func(ctx context.Context, r *app.Runtime, h *app.ExecutionHost, credential *workerlaunch.Credential, _ app.HostBoard, socket string) error {
				return NewConfinedOperatorServer(r, h, credential).WithOnListening(func() { hosts <- host }).Serve(ctx, socket)
			},
		})
	}()
	var host *app.ExecutionHost
	select {
	case host = <-hosts:
	case err := <-done:
		t.Fatalf("the host ended: %v", err)
	case <-time.After(time.Minute):
		t.Fatal("the host does not start")
	}
	provider := sessiontest.NewProvider(chattransport.Capabilities{Resume: true})
	var driver *sessiontest.Driver
	if _, err := host.Sessions().Open(t.Context(), app.HostSessionStart{ID: "chat", Provider: "fake", Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		driver = provider.Driver(o)
		return driver, nil
	}}); err != nil {
		t.Fatal(err)
	}
	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}

	client := exec.Command(os.Args[0], "-test.run=^TestHostClientProcess$")
	client.Env = append(os.Environ(), hostClientEnv+"="+layout.RuntimeDir)
	out, err := client.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(out)
	for lines.Scan() && lines.Text() != "following" {
		t.Log(lines.Text())
	}
	connected := func() bool {
		return slices.ContainsFunc(host.StaysFor(t.Context()), func(why string) bool { return strings.Contains(why, "connected") })
	}
	if !connected() {
		t.Errorf("a terminal that follows does not count: %q", host.StaysFor(t.Context()))
	}
	_ = client.Process.Kill()
	_ = client.Wait()
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: never", what)
			}
		}
	}
	until("the host sees that the terminal is gone", func() bool { return !connected() })
	until("the provider gets the message", func() bool { return len(provider.Received()) > 0 })
	if got := provider.Received(); len(got) != 1 || got[0].Text != "a long task" {
		t.Fatalf("the provider got %+v", got)
	}
	driver.Say("done")
	driver.Finish()
	journal, err := host.Sessions().Journal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	until("the message is completed", func() bool {
		receipt, err := journal.Receipt(t.Context(), "one")
		return err == nil && receipt.State == hostlog.MessageCompleted
	})
	if launches := provider.Launches(); len(launches) != 1 {
		t.Errorf("%d providers were started", len(launches))
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

type phaseHost struct {
	control.Client
	phase app.HostPhase
	open  int
}

func (h *phaseHost) Phase() app.HostPhase { return h.phase }
func (h *phaseHost) ClientRequest() func() {
	h.open++
	return func() { h.open-- }
}

func TestOperatorVersionReply(t *testing.T) {
	runtime, _ := apiRuntime(t)
	host := &phaseHost{Client: &operatorSubmitSpy{}, phase: app.HostServing}
	read := func(server *Server) (OperatorVersionReply, string) {
		response := httptest.NewRecorder()
		server.operator.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/operator/version", nil))
		var reply struct{ Data OperatorVersionReply }
		if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil || response.Code != http.StatusOK {
			t.Fatalf("%d %s %v", response.Code, response.Body, err)
		}
		return reply.Data, response.Body.String()
	}
	server := NewConfinedOperatorServer(runtime, host, nil)
	want := OperatorVersionReply{Version: "v1", ProjectID: runtime.ProjectIdentity(), Build: buildversion.Version, StateFormat: store.LatestSchemaVersion, Edition: Edition()}
	if got, body := read(server); got != want || strings.Contains(body, "Draining") {
		t.Errorf("%s", body)
	}
	if host.open != 0 {
		t.Errorf("%d requests stay open", host.open)
	}
	for _, phase := range []app.HostPhase{app.HostDraining, app.HostLeaving} {
		host.phase = phase
		want.Draining = true
		if got, body := read(server); got != want {
			t.Errorf("%s: %s", phase, body)
		}
	}
	want.Version, want.Draining = OperatorBoardOnlyVersion, false
	if got, body := read(NewBoardOperatorServer(runtime, nil)); got != want {
		t.Errorf("%s", body)
	}
}

// A message without attachments has the form that an earlier host accepts.
func TestChatSendKeepsItsEarlierForm(t *testing.T) {
	data, err := json.Marshal(control.ChatSend{Launch: "l", Owner: "o", Provider: "p", Session: "s", TurnID: "t", Text: "x"})
	if want := `{"Launch":"l","Owner":"o","Provider":"p","Session":"s","TurnID":"t","Text":"x"}`; err != nil || string(data) != want {
		t.Errorf("%s %v", data, err)
	}
	spy := &operatorSubmitSpy{}
	runtime, _ := apiRuntime(t)
	credential, bearer := operatorSecret(t)
	client := sessionTestClient(t, NewConfinedOperatorServer(runtime, spy, credential).operator, bearer)
	op := control.ChatSend{Session: "chat", TurnID: "t", Text: "x", Attachments: "a,b"}
	if _, err := client.OperatorSubmit(t.Context(), OperatorCommand{RequestID: "r", IdempotencyKey: "r", TargetID: "chat", Operation: "chat/send", Chat: op}); err != nil || spy.command.Operation != control.Operation(op) {
		t.Errorf("%+v %v", spy.command, err)
	}
}

// A Manual step that a terminal asked for goes on when that terminal is gone,
// and still ends when the owner stops it.
func TestManualStepOutlivesTheTerminalThatAsked(t *testing.T) {
	runtime, _ := apiRuntime(t)
	st, id := runtime.Store(), runtime.ProjectID()
	settings, err := st.GetMarshalSettings(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.WorkMode = marshal.WorkModeManual
	if _, _, err := st.CommitMarshalSettings(t.Context(), id, settings.Value, settings.Revision, "owner"); err != nil {
		t.Fatal(err)
	}
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	steps := make(chan context.Context, 1)
	if err := host.BindManualPlanning(func(ctx context.Context, _ control.Command, _ control.ManualPlanning) (control.ManualPlanningResult, error) {
		steps <- ctx
		<-ctx.Done()
		return control.ManualPlanningResult{}, ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	credential, bearer := operatorSecret(t)
	client := sessionTestClient(t, NewConfinedOperatorServer(runtime, host, credential).operator, bearer)
	terminal, closeTerminal := context.WithCancel(t.Context())
	defer closeTerminal()
	asked := make(chan error, 1)
	go func() {
		_, err := client.Submit(terminal, control.Command{RequestID: "ask", IdempotencyKey: "ask", SessionID: "s", TargetID: "run", Operation: control.ManualPlanning{Stage: "architecture", Text: "x"}})
		asked <- err
	}()
	var step context.Context
	select {
	case step = <-steps:
	case err := <-asked:
		t.Fatalf("the step did not start: %v", err)
	}
	closeTerminal()
	<-asked
	select {
	case <-step.Done():
		t.Fatal("the step ended with the terminal")
	case <-time.After(300 * time.Millisecond):
	}
	receipt, err := client.Submit(t.Context(), control.Command{RequestID: "stop", IdempotencyKey: "stop", SessionID: "s", TargetID: "run", Operation: control.MarshalStop{AttemptID: "ask"}})
	if err != nil || receipt.State != control.Completed {
		t.Fatalf("stop: %+v %v", receipt, err)
	}
	select {
	case <-step.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the owner's stop did not reach the step")
	}

	// The end of the host ends a step too; nothing waits for it.
	go func() {
		_, err := client.Submit(t.Context(), control.Command{RequestID: "again", IdempotencyKey: "again", SessionID: "s", TargetID: "run", Operation: control.ManualPlanning{Stage: "architecture", Text: "x"}})
		asked <- err
	}()
	select {
	case <-steps:
	case err := <-asked:
		t.Fatalf("the second step did not start: %v", err)
	}
	ending, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := host.Shutdown(ending); err != nil {
		t.Fatalf("the host did not end while a step ran: %v", err)
	}
}
