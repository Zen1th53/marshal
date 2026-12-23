package webboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

// providerPost sends one action of the page. A cancelled context stands for a
// host that did not answer in time.
func providerPost(ctx context.Context, s *Server, more map[string]any) (int, ProviderReply) {
	all := map[string]any{"conversation": "chat-1", "request": "request-1"}
	for k, v := range more {
		all[k] = v
	}
	data, _ := json.Marshal(all)
	q := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://"+s.Addr()+providerPath, bytes.NewReader(data))
	q.Header.Set("Origin", "http://"+s.Addr())
	q.Header.Set("Authorization", "Bearer "+s.token)
	q.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, q)
	var reply ProviderReply
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	return w.Code, reply
}

func providerServer(t *testing.T, do func(context.Context, string, string, control.SessionOperation) (control.SessionReply, error)) *Server {
	t.Helper()
	s, _, _ := startActing(t, vm.Board{})
	s.ConfigureThread(func() (ThreadSource, bool) {
		return ThreadSource{Session: "chat-1", Conversation: "chat-1"}, true
	})
	s.ConfigureProvider(ProviderControl{Do: do})
	return s
}

// Each action reaches the host as its own operation, with the page's request,
// and a pick is answered with the value that is in use now.
func TestProviderActionOperations(t *testing.T) {
	facts := &control.SessionFacts{
		Model: control.Choices{Current: "big"},
		Level: control.Choices{Current: "high"},
		Mode:  control.Choices{Current: "ask"},
	}
	for name, c := range map[string]struct {
		body          map[string]any
		want          control.SessionOperation
		current, text string
	}{
		"level":   {map[string]any{"action": "level", "value": "low"}, control.ChooseLevel{Level: "low"}, "high", ""},
		"mode":    {map[string]any{"action": "mode", "value": "free"}, control.ChooseMode{Mode: "free"}, "ask", ""},
		"command": {map[string]any{"action": "command", "value": "compact", "text": " keep the plan "}, control.RunProviderCommand{Command: "compact", Arguments: "keep the plan"}, "", "Sent as a command."},
		"stop":    {map[string]any{"action": "stop", "turn": "turn-1"}, control.StopTurn{Turn: "turn-1"}, "", "The reply was stopped."},
		"add":     {map[string]any{"action": "add", "turn": "turn-1", "text": " also this "}, control.AddToTurn{Turn: "turn-1", Message: "request-1", Text: "also this"}, "", "Added to the running turn."},
	} {
		t.Run(name, func(t *testing.T) {
			var got []control.SessionOperation
			s := providerServer(t, func(_ context.Context, conversation, request string, op control.SessionOperation) (control.SessionReply, error) {
				if conversation != "chat-1" || request != "request-1" {
					t.Errorf("sent to %q as %q", conversation, request)
				}
				got = append(got, op)
				return control.SessionReply{State: control.Completed, Facts: facts}, nil
			})
			code, reply := providerPost(t.Context(), s, c.body)
			if code != http.StatusOK || reply.Status != "done" || reply.Current != c.current || reply.Text != c.text {
				t.Errorf("answered %d %+v", code, reply)
			}
			if len(got) != 1 || got[0] != c.want {
				t.Errorf("the host got %+v, want %+v", got, c.want)
			}
		})
	}
}

// The page says what became of a message and never that an unsettled one arrived.
func TestProviderActionMessageStates(t *testing.T) {
	for name, c := range map[string]struct {
		state control.ReceiptState
		msg   *control.QueuedMessage
		code  int
		want  ProviderReply
	}{
		"sent":         {control.Completed, &control.QueuedMessage{State: "acknowledged"}, http.StatusOK, ProviderReply{Status: "done", Text: "Added to the running turn."}},
		"queued":       {control.Completed, &control.QueuedMessage{State: "intent"}, http.StatusOK, ProviderReply{Status: "done", Text: "It waits for its turn."}},
		"uncertain":    {control.Completed, &control.QueuedMessage{State: "uncertain"}, http.StatusOK, ProviderReply{Status: "done", Text: "It is not known whether this arrived. The conversation asks you about it."}},
		"refused":      {control.Completed, &control.QueuedMessage{State: "refused"}, http.StatusConflict, ProviderReply{Status: "refused"}},
		"not finished": {control.Accepted, nil, http.StatusOK, ProviderReply{Status: "pending", Text: "Not finished yet."}},
	} {
		t.Run(name, func(t *testing.T) {
			s := providerServer(t, func(context.Context, string, string, control.SessionOperation) (control.SessionReply, error) {
				return control.SessionReply{State: c.state, Message: c.msg}, nil
			})
			code, reply := providerPost(t.Context(), s, map[string]any{"action": "add", "turn": "turn-1", "text": "also this"})
			if c.want.Status == "refused" {
				if !strings.Contains(reply.Text, "refused") {
					t.Errorf("no reason for the refusal: %+v", reply)
				}
				reply.Text = ""
			}
			if code != c.code || reply.Status != c.want.Status || reply.Text != c.want.Text {
				t.Errorf("answered %d %+v, want %d %+v", code, reply, c.code, c.want)
			}
		})
	}
}

// A host that is slow gives "pending". The page asks again with the same
// request ID, under which the host carries out one effect.
func TestProviderActionSlowHost(t *testing.T) {
	var mu sync.Mutex
	effects, calls := map[string]int{}, 0
	entered, release := make(chan struct{}, 2), make(chan struct{})
	s := providerServer(t, func(_ context.Context, _, request string, _ control.SessionOperation) (control.SessionReply, error) {
		mu.Lock()
		calls++
		if effects[request] == 0 {
			effects[request]++
		}
		mu.Unlock()
		entered <- struct{}{}
		<-release
		return control.SessionReply{State: control.Completed, Facts: &control.SessionFacts{Model: control.Choices{Current: "small"}}}, nil
	})
	pick := map[string]any{"action": "model", "value": "small"}

	ctx, giveUp := context.WithCancel(t.Context())
	type answer struct {
		code  int
		reply ProviderReply
	}
	first := make(chan answer, 1)
	go func() {
		code, reply := providerPost(ctx, s, pick)
		first <- answer{code, reply}
	}()
	<-entered
	giveUp()
	if got := <-first; got.code != http.StatusOK || got.reply.Status != "pending" || got.reply.Current != "" {
		t.Fatalf("a slow host: %+v", got)
	}
	close(release)
	if code, reply := providerPost(t.Context(), s, pick); code != http.StatusOK || reply.Status != "done" || reply.Current != "small" {
		t.Fatalf("asked again: %d %+v", code, reply)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 2 || len(effects) != 1 || effects["request-1"] != 1 {
		t.Errorf("%d calls with the requests %v, want two with one request", calls, effects)
	}
}

func TestConversationNamesItsConnection(t *testing.T) {
	c := conversationForFrame(ThreadSource{Conversation: "chat-1", Facts: &control.SessionFacts{Provider: "codex", Connection: "ACP 2.17.0"}})
	if c == nil || c.Facts.Connection != "ACP 2.17.0" {
		t.Errorf("%+v", c)
	}
}

// A model of another engine goes to the engine change, also when the Board shows
// the next conversation by then. A new request from an old page is refused, and
// nothing else can name an engine.
func TestProviderActionOfAnotherEngine(t *testing.T) {
	shown := "chat-1"
	var done []string
	s, _, _ := startActing(t, vm.Board{})
	s.ConfigureThread(func() (ThreadSource, bool) { return ThreadSource{Session: shown, Conversation: shown}, true })
	s.ConfigureProvider(ProviderControl{
		Do: func(_ context.Context, _, _ string, op control.SessionOperation) (control.SessionReply, error) {
			done = append(done, string(op.(control.ChooseModel).Model))
			return control.SessionReply{State: control.Completed, Facts: &control.SessionFacts{}}, nil
		},
		Switch: func(_ context.Context, conversation, request, provider, model string, here bool) (ProviderReply, bool, error) {
			if conversation != "chat-1" || provider == "claude" || request != "request-1" && !here {
				return ProviderReply{}, false, nil
			}
			shown = "chat-2"
			return ProviderReply{Status: "done", Current: provider + " " + model}, true, nil
		},
	})
	pick := map[string]any{"action": "model", "value": "large", "provider": "codex"}
	for range 2 {
		if code, reply := providerPost(t.Context(), s, pick); code != http.StatusOK || reply.Current != "codex large" {
			t.Fatalf("another engine: %d %+v", code, reply)
		}
	}
	if code, reply := providerPost(t.Context(), s, map[string]any{"action": "model", "value": "large", "provider": "codex", "request": "request-2"}); code != http.StatusConflict || !strings.Contains(reply.Text, "another conversation") {
		t.Fatalf("from an old page: %d %+v", code, reply)
	}
	shown = "chat-1"
	if code, _ := providerPost(t.Context(), s, map[string]any{"action": "model", "value": "opus", "provider": "claude"}); code != http.StatusOK || len(done) != 1 || done[0] != "opus" {
		t.Fatalf("the engine that answers: %d %v", code, done)
	}
	if code, _ := providerPost(t.Context(), s, map[string]any{"action": "level", "value": "high", "provider": "codex"}); code != http.StatusBadRequest {
		t.Fatalf("a level of another engine: %d", code)
	}
}
