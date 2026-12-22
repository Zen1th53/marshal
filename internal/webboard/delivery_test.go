package webboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

// Only the Board's own page acts, only on the conversation it shows, and a text
// with something hidden in it is neither given to an editor nor saved.
func TestConversationActionsAreTheOwnersAlone(t *testing.T) {
	s, _, _ := startActing(t, vm.Board{})
	src := ThreadSource{Session: "chat-1", Conversation: "chat-1", Secrets: []string{"private-value"}}
	s.ConfigureThread(func() (ThreadSource, bool) { return src, true })
	var did []control.SessionOperation
	var lost error
	queue := control.MessageQueue{Messages: []control.QueuedMessage{
		{ID: "plain", Revision: 1, State: "intent", Text: "hello"},
		{ID: "marked", Revision: 1, State: "intent", Text: "hello", Masked: true},
		{ID: "secret", Revision: 1, State: "intent", Text: "use private-value"},
	}}
	s.ConfigureConversation(ConversationControl{Do: func(_ context.Context, _, _ string, op control.SessionOperation) (control.SessionReply, error) {
		if _, ok := op.(control.ListQueue); ok {
			return control.SessionReply{Queue: &queue}, nil
		}
		did = append(did, op)
		if lost != nil {
			return control.SessionReply{}, lost
		}
		return control.SessionReply{State: control.Completed}, nil
	}})
	send := func(body, origin, bearer string) (int, string) {
		t.Helper()
		q, _ := http.NewRequest(http.MethodPost, "http://"+s.Addr()+conversationPath, strings.NewReader(body))
		q.Header.Set("Origin", origin)
		q.Header.Set("Authorization", "Bearer "+bearer)
		q.Header.Set("Content-Type", "application/json")
		r, err := noRedirect.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		data, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(data)
	}
	body := func(conversation, action, message string) string {
		data, _ := json.Marshal(map[string]any{"conversation": conversation, "action": action, "request": "r1", "message": message, "revision": 1, "text": "changed"})
		return string(data)
	}
	own := "http://" + s.Addr()
	for what, c := range map[string]struct {
		body, origin, bearer string
	}{
		"another origin":       {body("chat-1", "arrived", "plain"), "http://example.com", s.token},
		"no session":           {body("chat-1", "arrived", "plain"), own, "wrong"},
		"another conversation": {body("chat-2", "arrived", "plain"), own, s.token},
		"no such action":       {body("chat-1", "approve", "plain"), own, s.token},
		"text with a mask":     {body("chat-1", "text", "marked"), own, s.token},
		"saving over a mask":   {body("chat-1", "edit", "marked"), own, s.token},
		"saving over a secret": {body("chat-1", "edit", "secret"), own, s.token},
	} {
		if code, got := send(c.body, c.origin, c.bearer); code < 400 || strings.Contains(got, "private-value") {
			t.Errorf("%s: %d %s", what, code, got)
		}
	}
	if len(did) != 0 {
		t.Fatalf("a refused request reached the host: %+v", did)
	}
	if code, got := send(body("chat-1", "edit", "plain"), own, s.token); code != http.StatusOK || len(did) != 1 {
		t.Errorf("the owner's edit: %d %s, %d operations", code, got, len(did))
	}

	// A lost answer is not a refusal: the page would act a second time.
	lost = errors.New("the connection was reset")
	if code, got := send(body("chat-1", "arrived", "plain"), own, s.token); code != http.StatusOK || !strings.Contains(got, `"pending"`) {
		t.Errorf("a lost answer: %d %s", code, got)
	}
	did, lost = did[:1], nil

	reader := startTest(t, nil)
	reader.ConfigureThread(func() (ThreadSource, bool) { return src, true })
	reader.ConfigureConversation(*s.conversation.Load())
	s, own = reader, "http://"+reader.Addr()
	if code, _ := send(body("chat-1", "arrived", "plain"), own, s.token); code != http.StatusForbidden || len(did) != 1 {
		t.Errorf("a read-only Board answered %d", code)
	}
}

func TestConsoleDeliveryPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-delivery.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console delivery: %v\n%s", err, out)
	}
}
