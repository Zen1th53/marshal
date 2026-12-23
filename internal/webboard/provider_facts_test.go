package webboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

// Only the Board's own page picks for the owner, only in the conversation it
// shows, and a picture over the limit never reaches the host.
func TestProviderFunctionsAreTheOwnersAlone(t *testing.T) {
	src := ThreadSource{Session: "chat-1", Conversation: "chat-1", Secrets: []string{"private-value"}}
	var did []control.SessionOperation
	var sent []string
	host := ProviderControl{
		Do: func(_ context.Context, _, _ string, op control.SessionOperation) (control.SessionReply, error) {
			did = append(did, op)
			switch op.(type) {
			case control.FindFiles:
				return control.SessionReply{Files: &control.FileMatches{Files: []control.ProjectPath{"a.go", "private-value.go"}}}, nil
			case control.PutAttachment:
				return control.SessionReply{Attachment: &control.Attachment{ID: "pic-1"}}, nil
			}
			return control.SessionReply{State: control.Completed, Facts: &control.SessionFacts{Model: control.Choices{Current: "other"}}}, nil
		},
		Send: func(_ context.Context, conversation, request, text string, pictures []control.Ref) error {
			sent = append(sent, conversation+" "+request+" "+text+" "+fmt.Sprint(pictures))
			return nil
		},
		Here: func(context.Context) ProviderPlace {
			return ProviderPlace{Folder: "/home/someone/shop", Branch: "main"}
		},
	}
	s, _, _ := startActing(t, vm.Board{})
	reader := startTest(t, nil)
	for _, server := range []*Server{s, reader} {
		server.ConfigureThread(func() (ThreadSource, bool) { return src, true })
		server.ConfigureProvider(host)
	}
	post := func(s *Server, path, origin, bearer, kind string, body io.Reader) (int, string) {
		t.Helper()
		q, _ := http.NewRequest(http.MethodPost, "http://"+s.Addr()+path, body)
		q.Header.Set("Origin", origin)
		q.Header.Set("Authorization", "Bearer "+bearer)
		q.Header.Set("Content-Type", kind)
		r, err := noRedirect.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		data, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(data)
	}
	body := func(conversation, action string, more map[string]any) io.Reader {
		all := map[string]any{"conversation": conversation, "action": action, "request": "r1"}
		for k, v := range more {
			all[k] = v
		}
		data, _ := json.Marshal(all)
		return strings.NewReader(string(data))
	}
	const plain = "application/json"
	own := func(s *Server) string { return "http://" + s.Addr() }
	model := map[string]any{"value": "big"}
	for what, code := range map[string]int{
		"another origin":       first(post(s, providerPath, "http://example.com", s.token, plain, body("chat-1", "model", model))),
		"no session":           first(post(s, providerPath, own(s), "wrong", plain, body("chat-1", "model", model))),
		"another conversation": first(post(s, providerPath, own(s), s.token, plain, body("chat-2", "model", model))),
		"no such action":       first(post(s, providerPath, own(s), s.token, plain, body("chat-1", "approve", model))),
		"a read-only Board":    first(post(reader, providerPath, own(reader), reader.token, plain, body("chat-1", "model", model))),
		"its picture":          first(post(reader, picturePath+"?conversation=chat-1&request=r2", own(reader), reader.token, "image/png", strings.NewReader("x"))),
		"a picture too large":  first(post(s, picturePath+"?conversation=chat-1&request=r2", own(s), s.token, "image/png", strings.NewReader(strings.Repeat("x", control.MaxAttachmentBytes+1)))),
		"no picture":           first(post(s, picturePath+"?conversation=chat-1&request=r2", own(s), s.token, "text/html", strings.NewReader("x"))),
		"no words":             first(post(s, providerPath, own(s), s.token, plain, body("chat-1", "send", map[string]any{"pictures": []string{"pic-1"}}))),
		"a command":            first(post(s, providerPath, own(s), s.token, plain, body("chat-1", "send", map[string]any{"text": "/goal x"}))),
	} {
		if code < 400 {
			t.Errorf("%s was answered with %d", what, code)
		}
	}
	if len(did)+len(sent) != 0 {
		t.Fatalf("a refused request reached the host: %+v %v", did, sent)
	}
	for _, c := range []struct {
		path, kind string
		body       io.Reader
		want       string
	}{
		{providerPath, plain, body("chat-1", "model", model), `"current":"other"`},
		{providerPath, plain, body("chat-1", "files", nil), `"files":["a.go"]`},
		{providerPath, plain, body("chat-1", "here", nil), `"folder":"shop"`},
		{picturePath + "?conversation=chat-1&request=r3", "image/png", strings.NewReader("x"), `"picture":"pic-1"`},
		{providerPath, plain, body("chat-1", "send", map[string]any{"text": " look ", "pictures": []string{"pic-1"}}), `"status":"done"`},
	} {
		if code, got := post(s, c.path, own(s), s.token, c.kind, c.body); code != http.StatusOK || !strings.Contains(got, c.want) || strings.Contains(got, "/home/") {
			t.Errorf("%s: %d %s, want %s", c.path, code, got, c.want)
		}
	}
	if len(sent) != 1 || sent[0] != "chat-1 r1 look [pic-1]" {
		t.Errorf("the message with a picture was sent as %q", sent)
	}
}

func first(code int, _ string) int { return code }

func TestConsoleProviderPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-provider.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console provider: %v\n%s", err, out)
	}
}
