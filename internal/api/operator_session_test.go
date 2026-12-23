package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

type sessionSpy struct {
	operatorSubmitSpy
	calls int
	got   control.SessionCommand
	reply control.SessionReply
	err   error
}

func (s *sessionSpy) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	principal, ok := auth.LocalFromContext(ctx)
	s.calls, s.got, s.trusted = s.calls+1, c, ok && principal.ProjectID() == c.ProjectID
	return s.reply, s.err
}

// bearerTransport sends a client's requests to a test server.
type bearerTransport struct {
	operatorTestTransport
	bearer string
}

func (t bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	parsed, err := http.NewRequest(req.Method, t.target+req.URL.RequestURI(), req.Body)
	if err != nil {
		return nil, err
	}
	parsed.Header.Set("Authorization", t.bearer)
	return t.base.RoundTrip(parsed.WithContext(req.Context()))
}

func operatorSecret(t *testing.T) (*workerlaunch.Credential, string) {
	t.Helper()
	// A socket path has a short limit, so the folder is not t.TempDir.
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	credential, err := workerlaunch.EnsureOperator(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !credential.MutationsEnabled() {
		t.Fatalf("exclusion: %s", credential.ExclusionReason())
	}
	secret, err := workerlaunch.ReadOperator()
	if err != nil {
		t.Fatal(err)
	}
	return credential, "Bearer " + secret
}

func sessionTestClient(t *testing.T, handler http.Handler, bearer string) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &Client{http: &http.Client{Transport: bearerTransport{operatorTestTransport{http.DefaultTransport, server.URL}, bearer}}}
}

var sessionWireOperations = []control.SessionOperation{
	control.ReadJournal{After: control.JournalCursor{HostEpoch: "e", Seq: 4}, Limit: 10}, control.ListQueue{},
	control.MoveQueued{First: "a", Second: "b", FirstRevision: 1, SecondRevision: 1}, control.LabelSession{Pinned: new(bool)},
	control.EditQueued{Message: "m", Revision: 3, Text: "two\nlines"}, control.RemoveQueued{Message: "m", Revision: 3},
	control.SendQueuedNow{Message: "m", Revision: 3}, control.ContinueQueue{Held: []control.Ref{"m"}}, control.MessageArrived{Message: "m"},
	control.SendMessageAgain{Message: "m", NewID: "n"}, control.ReadFacts{},
	control.ChooseModel{Model: "vendor/model[1m]"}, control.ChooseLevel{Level: "high"}, control.ChooseMode{Mode: "plan"},
	control.RunProviderCommand{Command: "compact", Arguments: "keep the plan"}, control.StopTurn{Turn: "t"},
	control.AddToTurn{Turn: "t", Message: "m", Text: "also this"}, control.FindFiles{Query: "main", Limit: 5},
	control.NoteOrder{Said: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC), Text: "merge order-1", Answer: "Merged."},
	control.PutAttachment{FileName: "shot.png", MediaType: "image/png", Data: []byte{0, 1, 0xff}},
	control.ListSessions{Limit: 20}, control.NewSession{Provider: "codex"}, control.ResumeSession{}, control.CopySession{}, control.EndSession{},
	control.RewindSession{Turn: "t"}, control.ReadWorkerOutput{Worker: "w", Attempt: "2", After: 9, Limit: 100}, control.ReadOutput{Record: 7},
	control.OwnerCommand{Client: "c", Command: "run", RunID: "r", Attempt: "a", Revision: 7, Input: json.RawMessage(`{"Text":"go"}`)},
	control.AnswerCodexCard{Card: "c", Candidate: "som…@example.com", Choice: control.CodexCardSwitch},
	control.BeginSignIn{Client: "c", Provider: "claude"}, control.EndSignIn{Client: "c", Handover: "h", Finished: true},
	control.ClientJoined{Client: "c", Kind: control.ClientBrowser}, control.ClientLeft{Client: "c"},
	control.ListPermissions{}, control.AnswerPermission{ID: "p", Allow: true, Reason: "go on"},
}

func TestSessionOperationsRoundTripAndNeedTheCredential(t *testing.T) {
	runtime, _ := apiRuntime(t)
	credential, bearer := operatorSecret(t)
	spy := &sessionSpy{}
	server := NewConfinedOperatorServer(runtime, spy, credential).operator
	client := sessionTestClient(t, server, bearer)
	stranger := sessionTestClient(t, server, "Bearer wrong")
	unproven := sessionTestClient(t, NewConfinedOperatorServer(runtime, spy, &workerlaunch.Credential{}).operator, bearer)

	covered := map[string]bool{}
	left := 40
	for _, op := range sessionWireOperations {
		covered[op.Name()] = true
		c := control.SessionCommand{RequestID: "request", ProjectID: runtime.ProjectIdentity(), Session: "chat", Operation: op}
		spy.calls, spy.err = 0, nil
		spy.reply = control.SessionReply{RequestID: "request", State: control.Completed, Facts: &control.SessionFacts{Helpers: []control.SessionHelper{},
			Signals: control.HostSignals{CodexCard: &control.CodexCard{ID: "x", Candidate: control.CodexCardAccount{Label: "b", Left: &left}, ResetsAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}}}}
		for name, refused := range map[string]*Client{"wrong credential": stranger, "unproven exclusion": unproven} {
			if _, err := refused.SessionOperation(t.Context(), c); !errors.Is(err, model.ErrPolicyDenied) || spy.calls != 0 {
				t.Fatalf("%s with %s: %v", op.Name(), name, err)
			}
		}
		foreign := c
		foreign.ProjectID = "another-project"
		if _, err := client.SessionOperation(t.Context(), foreign); !errors.Is(err, model.ErrPolicyDenied) || spy.calls != 0 {
			t.Fatalf("%s for another project: %v", op.Name(), err)
		}
		reply, err := client.SessionOperation(t.Context(), c)
		if err != nil || spy.calls != 1 || !spy.trusted || !reflect.DeepEqual(spy.got, c) || !reflect.DeepEqual(reply, spy.reply) {
			t.Fatalf("%s: calls=%d trusted=%t err=%v\nsent %+v\ngot  %+v\nreply %+v", op.Name(), spy.calls, spy.trusted, err, c, spy.got, reply)
		}
		spy.err = fmt.Errorf("%w: the message was changed", model.ErrConflict)
		if _, err := client.SessionOperation(t.Context(), c); !errors.Is(err, model.ErrConflict) || !strings.Contains(err.Error(), "the message was changed") {
			t.Fatalf("%s refusal: %v", op.Name(), err)
		}
	}
	for _, name := range control.SessionOperationNames() {
		if !covered[name] {
			t.Errorf("%s has no round trip", name)
		}
	}
}

func TestSessionOperationsReachTheRealHost(t *testing.T) {
	runtime, _ := apiRuntime(t)
	credential, bearer := operatorSecret(t)
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	client := sessionTestClient(t, NewConfinedOperatorServer(runtime, host, credential).operator, bearer)
	for _, op := range sessionWireOperations {
		_, err := client.SessionOperation(t.Context(), control.SessionCommand{RequestID: "request", Session: "chat", Operation: op})
		// Whether the host can carry it out is not the matter here.
		if errors.Is(err, model.ErrPolicyDenied) || err != nil && strings.Contains(err.Error(), "earlier version") {
			t.Errorf("%s: %v", op.Name(), err)
		}
	}
}

func TestSessionOperationBodyIsStrictAndBounded(t *testing.T) {
	runtime, _ := apiRuntime(t)
	credential, bearer := operatorSecret(t)
	spy := &sessionSpy{}
	server := NewConfinedOperatorServer(runtime, spy, credential)
	post := func(path, body string) (int, string) {
		request := httptest.NewRequest("POST", path, strings.NewReader(body))
		request.Header.Set("Authorization", bearer)
		response := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		server.operator.ServeHTTP(response, request)
		return response.Code, response.Body.String()
	}
	for _, body := range []string{
		``, `{}`, `{"Operation":"shell"}`,
		`{"Operation":"client/left","RequestID":"r","Payload":{"Client":"c"},"Principal":"me"}`,
		`{"Operation":"client/left","RequestID":"r","Payload":{"Client":"c","Force":true}}`,
		`{"Operation":"client/left","RequestID":"r","Payload":{"Client":"c"}} {}`,
		`{"Operation":"client/left","Payload":{"Client":"c"}}`,
	} {
		if code, reply := post(operatorSessionPath, body); code != http.StatusBadRequest || spy.calls != 0 {
			t.Errorf("%s: %d %s", body, code, reply)
		}
	}
	if code, _ := post(operatorSessionPath, `{"Operation":"`+strings.Repeat("a", maxSessionBody)+`"}`); code != http.StatusBadRequest {
		t.Errorf("an endless request: %d", code)
	}
	largest, err := json.Marshal(sessionWire{RequestID: "r", Session: "chat", Operation: "attachment/put", Payload: mustJSON(t, control.PutAttachment{FileName: "a.png", MediaType: "image/png", Data: make([]byte, control.MaxAttachmentBytes)})})
	if err != nil {
		t.Fatal(err)
	}
	if code, reply := post(operatorSessionPath, string(largest)); code != http.StatusOK || spy.calls != 1 {
		t.Errorf("the largest attachment: %d %s", code, reply)
	}
	// The same body is too large for every other operation.
	other := strings.Replace(string(largest), "attachment/put", "turn/add", 1)
	for _, path := range []string{operatorSessionPath, "/v1/operator/submit"} {
		if code, reply := post(path, other); code != http.StatusBadRequest || !strings.Contains(reply, "at most 1 MiB") || spy.calls != 1 {
			t.Errorf("%s: a large body that is no attachment: %d %s", path, code, reply)
		}
	}
	if code, reply := post(operatorSessionPath, string(largest)+strings.Repeat(" ", maxSessionBody)); code != http.StatusBadRequest || !strings.Contains(reply, "at most 10 MiB") || spy.calls != 1 {
		t.Errorf("over the attachment limit: %d %s", code, reply)
	}

	// What a client of an earlier version sends keeps working as it was.
	spy.called = false
	old := `{"RequestID":"r","ProjectID":"","SessionID":"","TargetID":"launch","IdempotencyKey":"r","ExpectedRevision":0,"Operation":"chat/send","RunAction":{"Action":"","TaskID":"","Worker":"","Reason":"","TaskDigest":"","FreshSession":false,"SelfApproved":false},"Decision":{"Digest":"","Reason":"","Approve":false},"Chat":{"Launch":"launch","Owner":"o","Provider":"codex","Session":"s","TurnID":"t","Text":"go on"}}`
	if code, reply := post("/v1/operator/submit", old); code != http.StatusOK || !spy.called || spy.command.Operation != (control.ChatSend{Launch: "launch", Owner: "o", Provider: "codex", Session: "s", TurnID: "t", Text: "go on"}) {
		t.Errorf("an earlier client: %d %s %+v", code, reply, spy.command)
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSessionOperationOnAnEarlierHost(t *testing.T) {
	earlier := http.NewServeMux()
	earlier.HandleFunc("GET /v1/operator/version", func(http.ResponseWriter, *http.Request) {})
	client := sessionTestClient(t, earlier, "")
	_, err := client.SessionOperation(t.Context(), control.SessionCommand{Session: "chat", Operation: control.ReadFacts{}})
	if !errors.Is(err, model.ErrUnavailable) || !strings.Contains(err.Error(), "earlier version") {
		t.Fatal(err)
	}

	runtime, _ := apiRuntime(t)
	credential, bearer := operatorSecret(t)
	// Only the plain interface, without the conversations.
	plain := struct{ control.Client }{&operatorSubmitSpy{}}
	client = sessionTestClient(t, NewConfinedOperatorServer(runtime, plain, credential).operator, bearer)
	if _, err := client.SessionOperation(t.Context(), control.SessionCommand{Session: "chat", Operation: control.ReadFacts{}}); !errors.Is(err, model.ErrUnavailable) {
		t.Fatal(err)
	}
}
