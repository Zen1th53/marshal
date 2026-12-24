package webboard

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// listedConversations is a host with a conversation that is open, an earlier
// one, one the owner opened beside the Marshal's and one that cannot go back.
type listedConversations struct {
	did   []control.SessionOperation
	calls []string
	state control.ReceiptState
}

func (h *listedConversations) control() *ConversationControl {
	yes, no := true, false
	return &ConversationControl{
		Do: func(_ context.Context, conversation, _ string, op control.SessionOperation) (control.SessionReply, error) {
			if _, ok := op.(control.ListSessions); ok {
				return control.SessionReply{Sessions: &control.SessionList{More: true, Notes: []control.Text{"One of hunter2 is not listed"}, Sessions: []control.SessionEntry{
					{Session: "open", Provider: "claude", Title: "Fix hunter2 login", Rewind: &yes, Pinned: true, UpdatedAt: time.Unix(100, 0)},
					{Session: "earlier", Provider: "codex", Title: "First words", OwnName: "My name", Rewind: &no},
					{Session: "beside", Provider: "claude", Title: "Mine", Own: true, Rewind: &yes},
				}}}, nil
			}
			h.did, h.calls = append(h.did, op), append(h.calls, "do "+conversation)
			return control.SessionReply{State: h.state}, nil
		},
		Resume: func(_ context.Context, shown, target, provider, _ string) (control.SessionReply, error) {
			h.calls = append(h.calls, "resume "+shown+" "+target+" "+provider)
			return control.SessionReply{State: h.state}, nil
		},
		Messages: func(_ context.Context, conversation string) ([]PastMessage, error) {
			h.calls = append(h.calls, "messages "+conversation)
			return []PastMessage{{Turn: "t2", Text: "use hunter2 now", At: time.Unix(5, 0)}, {Turn: "t1", Text: "hello"}}, nil
		},
		Back: func(_ context.Context, shown string, before control.Ref, _ string) (control.SessionReply, error) {
			h.calls = append(h.calls, "back "+shown+" "+string(before))
			return control.SessionReply{State: h.state}, nil
		},
	}
}

var openSource = ThreadSource{Conversation: "open", Secrets: []string{"hunter2"}}

func TestListOfConversationsSaysWhatEachOffers(t *testing.T) {
	host := (&listedConversations{}).control()
	got, err := sessionAction(t.Context(), host, openSource, conversationRequest{Action: "sessions"})
	if err != nil || got.Status != "done" || !got.More || len(got.Sessions) != 3 {
		t.Fatalf("%+v, %v", got, err)
	}
	open, earlier, beside := got.Sessions[0], got.Sessions[1], got.Sessions[2]
	if strings.Contains(open.Title+strings.Join(got.Notes, ""), "hunter2") || !strings.HasPrefix(open.Title, "Fix ") {
		t.Errorf("a secret is in the list: %q %q", open.Title, got.Notes)
	}
	if earlier.Title != "My name" || earlier.UpdatedAt != nil || open.UpdatedAt == nil {
		t.Errorf("names and times: %+v %+v", open, earlier)
	}
	if !open.Back || earlier.Back || beside.Back || !beside.Own || !open.Pinned {
		t.Errorf("what is offered: %+v", got.Sessions)
	}
	host.Back = nil
	if got, err = sessionAction(t.Context(), host, openSource, conversationRequest{Action: "sessions"}); err != nil || got.Sessions[0].Back {
		t.Errorf("a host that cannot go back offers it: %+v %v", got.Sessions, err)
	}
	host.Do = func(context.Context, string, string, control.SessionOperation) (control.SessionReply, error) {
		return control.SessionReply{}, nil
	}
	if _, err = sessionAction(t.Context(), host, openSource, conversationRequest{Action: "sessions"}); !errors.Is(err, model.ErrUnavailable) {
		t.Errorf("a host without a list: %v", err)
	}
}

// Going back, and the messages to go back to, belong to the conversation that
// is open here. Everything that is refused reaches nobody.
func TestConversationActionsKeepToTheirConversation(t *testing.T) {
	for _, c := range []struct {
		req  conversationRequest
		off  bool // the host has none of these
		want error
	}{
		{conversationRequest{Action: "messages", Target: "earlier"}, false, model.ErrUnavailable},
		{conversationRequest{Action: "messages", Target: "beside"}, false, model.ErrUnavailable},
		{conversationRequest{Action: "messages", Target: "open"}, true, model.ErrUnavailable},
		{conversationRequest{Action: "back", Target: "earlier", Message: "t1"}, false, model.ErrUnavailable},
		{conversationRequest{Action: "back", Target: "open", Message: "t1"}, true, model.ErrUnavailable},
		{conversationRequest{Action: "resume", Target: "beside"}, false, model.ErrUnavailable},
		{conversationRequest{Action: "resume", Target: "earlier"}, true, model.ErrUnavailable},
		{conversationRequest{Action: "resume", Target: "gone"}, false, model.ErrConflict},
		{conversationRequest{Action: "pin", Target: "gone"}, false, model.ErrConflict},
		{conversationRequest{Action: "rename", Target: "open", Text: "about hunter2"}, false, model.ErrPolicyDenied},
		{conversationRequest{Action: "delete", Target: "open"}, false, model.ErrInvalid},
	} {
		h := &listedConversations{}
		host := h.control()
		if c.off {
			host.Messages, host.Back, host.Resume = nil, nil, nil
		}
		if got, err := sessionAction(t.Context(), host, openSource, c.req); !errors.Is(err, c.want) || got.Status != "" || len(h.calls) != 0 {
			t.Errorf("%s %s: %+v, %v, reached %q", c.req.Action, c.req.Target, got, err, h.calls)
		}
	}
}

func TestConversationActionsReachTheHost(t *testing.T) {
	yes, no, name := true, false, "Login work"
	for _, c := range []struct {
		req  conversationRequest
		call string
		op   control.SessionOperation
	}{
		{conversationRequest{Conversation: "open", Action: "resume", Target: "earlier"}, "resume open earlier codex", nil},
		{conversationRequest{Action: "back", Target: "open", Message: "t1"}, "back open t1", nil},
		{conversationRequest{Action: "pin", Target: "beside"}, "do beside", control.LabelSession{Pinned: &yes}},
		{conversationRequest{Action: "unpin", Target: "open"}, "do open", control.LabelSession{Pinned: &no}},
		{conversationRequest{Action: "rename", Target: "earlier", Text: name}, "do earlier", control.LabelSession{OwnName: &name}},
	} {
		h := &listedConversations{}
		got, err := sessionAction(t.Context(), h.control(), openSource, c.req)
		if err != nil || got.Status != "done" || len(h.calls) != 1 || h.calls[0] != c.call {
			t.Errorf("%s: %+v, %v, %q", c.req.Action, got, err, h.calls)
		}
		if c.op != nil && (len(h.did) != 1 || !reflect.DeepEqual(h.did[0], c.op)) {
			t.Errorf("%s: %+v", c.req.Action, h.did)
		}
		h = &listedConversations{state: control.Accepted}
		if got, err := sessionAction(t.Context(), h.control(), openSource, c.req); err != nil || got.Status != "pending" {
			t.Errorf("%s under way: %+v, %v", c.req.Action, got, err)
		}
	}
	h := &listedConversations{}
	got, err := sessionAction(t.Context(), h.control(), openSource, conversationRequest{Action: "messages", Target: "open"})
	if err != nil || len(got.Past) != 2 || got.Past[0].ID != "t2" || got.Past[0].At == nil || got.Past[1].At != nil || strings.Contains(got.Past[0].Text, "hunter2") {
		t.Errorf("the messages: %+v, %v", got.Past, err)
	}
}
