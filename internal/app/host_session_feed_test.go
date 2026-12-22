package app

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// The next host gives the whole conversation without starting its provider. What
// waits in the queue is masked, and only conversations can be read.
func TestConversationIsReadFromTheJournal(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	const secret = "tulip-harbour-seven"
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "chat", Provider: "fake", Driver: driver.factory(), Secrets: func() []string { return []string{secret} }})
	if err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: session, t: t, host: h, driver: driver}
	chat.say("one")
	chat.received("one")
	if _, err := chat.Send(t.Context(), HostMessage{ID: "two", Text: "the key is " + secret}); err != nil {
		t.Fatal(err)
	}
	read := func(h *servedHost, op control.ReadJournal) control.JournalPage {
		t.Helper()
		reply, err := h.operation("chat", op)
		if err != nil {
			t.Fatal(err)
		}
		return *reply.Journal
	}
	page := read(h, control.ReadJournal{})
	if page.Reset != control.JournalResetEpoch || len(page.Queue.Messages) != 2 && len(page.Queue.Messages) != 1 || page.Head == 0 {
		t.Fatalf("%+v", page)
	}
	if text, _ := json.Marshal(page); strings.Contains(string(text), secret) || !strings.Contains(string(text), "the key is") {
		t.Fatalf("the waiting message is sent as %s", text)
	}
	if reply, err := h.operation("chat", control.ListQueue{}); err != nil || strings.Contains(string(reply.Queue.Messages[len(reply.Queue.Messages)-1].Text), secret) {
		t.Fatalf("%+v %v", reply.Queue, err)
	}
	driver.Say("the answer")
	driver.Finish()
	chat.received("two")
	driver.FinishUsing(84, 2000)
	chat.idle()
	all := read(h, control.ReadJournal{})
	if end := all.Records[len(all.Records)-1]; end.Kind != "result" || end.Usage == nil || *end.Usage.OutputTokens != 84 || *end.Usage.ModelTime != 2*time.Second {
		t.Fatalf("what the driver measured is kept as %+v", end)
	}
	if more := read(h, control.ReadJournal{After: page.Next}); more.Reset != "" || len(more.Records) != int(all.Head-page.Next.Seq) {
		t.Fatalf("read on: %+v", more)
	}
	for _, name := range []string{hostSessionIndex, "another-chat"} {
		if _, err := h.operation(name, control.ReadJournal{}); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("%s can be read: %v", name, err)
		}
	}
	if _, err := h.SessionOperation(t.Context(), control.SessionCommand{ProjectID: h.runtime.ProjectIdentity(), Session: "chat", Operation: control.ReadJournal{}}); !errors.Is(err, model.ErrPolicyDenied) {
		t.Errorf("somebody else reads the conversation: %v", err)
	}
	h.end()

	h = serveTestHost(t, root)
	again := read(h, control.ReadJournal{After: all.Next})
	if all.Generation == 0 || again.Generation != all.Generation {
		t.Fatalf("process %d is %d after a restart", all.Generation, again.Generation)
	}
	if again.Reset != control.JournalResetEpoch || again.Head != all.Head || len(again.Records) != len(all.Records) {
		t.Fatalf("after a restart: %+v", again)
	}
	for i, r := range again.Records {
		if old := all.Records[i]; r.Seq != uint64(i)+1 || r.Text != old.Text || r.Kind != old.Kind || r.State != old.State || r.OtherModel != old.OtherModel || !reflect.DeepEqual(r.Usage, old.Usage) {
			t.Fatalf("record %d was %+v and is %+v", i, old, r)
		}
	}
	// Backwards, two at a time.
	seen := uint64(0)
	for before := uint64(math.MaxUint64); before > 1; {
		part := read(h, control.ReadJournal{Before: before, Limit: 2})
		if len(part.Records) == 0 || part.Next.Seq != part.Records[len(part.Records)-1].Seq {
			t.Fatalf("before %d: %+v", before, part)
		}
		seen, before = seen+uint64(len(part.Records)), part.Records[0].Seq
	}
	if seen != all.Head {
		t.Errorf("%d of %d records going back", seen, all.Head)
	}
	if n := len(driver.script.Launches()); n != 1 {
		t.Errorf("reading started the provider: %d launches", n)
	}
}

// Only the owner answers, once, and nothing that would run as root is offered.
func TestPermissionsOverTheWire(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	if _, err := h.operation("", control.ListPermissions{}); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("without the Board's rules: %v", err)
	}
	var decided []string
	var mirror permission.Request
	var decisionID string
	if err := h.BindPermissionRules(HostPermissionRules{
		SessionDecision: func(req permission.Request) string {
			if req == mirror {
				return decisionID
			}
			return ""
		},
		Decide: func(_ context.Context, req permission.Request, allow bool, source string) error {
			if !allow || !strings.HasPrefix(source, "operator") {
				t.Errorf("answer %t from %q", allow, source)
			}
			decided = append(decided, req.Object)
			h.ResolvePermission(req.Key())
			return nil
		},
		AsRoot: func(ask chattransport.PermissionAsk) bool {
			return strings.Contains(string(ask.Input)+ask.Summary, "sudo")
		},
	}); err != nil {
		t.Fatal(err)
	}
	held := permission.Request{Kind: MarshalToolPermissionKind, Object: "Bash make check", Who: "Marshal (claude)", Detail: "never shown", ApprovalBinding: "a"}
	root := permission.Request{Kind: MarshalToolPermissionKind, Object: "Bash sudo make install", Who: "Marshal (claude)", ApprovalBinding: "b"}
	h.mu.Lock()
	h.permissions = map[string]permission.Request{held.Key(): held, root.Key(): root}
	h.mu.Unlock()
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Permissions: true})
	chat.say("one")
	chat.received("one")
	answer := chat.driver.Ask("call")
	asked := chat.ask()
	// The Board mirrors the session ask. The independent request with the
	// same command must still have its own card.
	mirror = held
	mirror.ApprovalBinding = asked.Seen.Ask.ID
	decisionID = asked.Decision.ID
	h.mu.Lock()
	h.permissions[mirror.Key()] = mirror
	h.mu.Unlock()
	chat.see(chattransport.Observation{Generation: 1, Turn: "one", Call: "call-2",
		Ask: &chattransport.PermissionAsk{ID: "ask-root", Provider: "fake", ToolName: "Bash", Input: json.RawMessage(`{"command":"sudo reboot"}`)}})
	chat.until("both requests wait", func() bool { return len(chat.Asks()) == 2 })
	var asRoot control.Ref
	for _, a := range chat.Asks() {
		if a.Decision.ID != asked.Decision.ID {
			asRoot = control.Ref(a.Decision.ID)
		}
	}

	reply, err := h.operation("", control.ListPermissions{})
	if err != nil {
		t.Fatal(err)
	}
	text, _ := json.Marshal(reply.Permissions)
	if len(reply.Permissions.Requests) != 2 || strings.Contains(string(text), "sudo") || strings.Contains(string(text), "never shown") {
		t.Fatalf("offered: %s", text)
	}
	ids := map[control.Ref]bool{}
	for _, r := range reply.Permissions.Requests {
		ids[r.ID] = true
	}
	if !ids[PermissionRef(held)] || !ids[control.Ref(asked.Decision.ID)] {
		t.Fatalf("wrong permission identities: %v", ids)
	}
	for _, id := range []control.Ref{PermissionRef(root), asRoot, "ask-unknown"} {
		if _, err := h.operation("", control.AnswerPermission{ID: id, Allow: true}); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("%s was allowed: %v", id, err)
		}
	}
	yes := control.AnswerPermission{ID: PermissionRef(held), Allow: true}
	if _, err := h.SessionOperation(t.Context(), control.SessionCommand{RequestID: "r", ProjectID: h.runtime.ProjectIdentity(), Operation: yes}); !errors.Is(err, model.ErrPolicyDenied) || len(decided) != 0 {
		t.Fatalf("an answer that is not the owner's: %v %q", err, decided)
	}
	if _, err := h.operation("", yes); err != nil {
		t.Fatal(err)
	}
	if _, err := h.operation("", yes); !errors.Is(err, model.ErrNotFound) || len(decided) != 1 || decided[0] != held.Object {
		t.Errorf("a second answer: %v %q", err, decided)
	}
	if _, err := h.operation("", control.AnswerPermission{ID: control.Ref(asked.Decision.ID), Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := <-answer; !got.Allow {
		t.Errorf("the provider got %+v", got)
	}
	if d, err := h.Sessions().Decisions().log.Get(t.Context(), asked.Decision.ID); err != nil || d.State != hostlog.DecisionAnswered {
		t.Errorf("the answer is recorded as %+v %v", d, err)
	}
}
