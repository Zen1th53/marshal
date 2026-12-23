package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// The host died with its journal full. The next one still closes what was open:
// the answer under way is cut off and the conversation can be tried again.
func TestCrashWithAFullJournalIsSettled(t *testing.T) {
	const limit = 4 << 20
	hostTestHome(t)
	hostJournalBytes = limit
	t.Cleanup(func() { hostJournalBytes = 0 })
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	finishTurnOf(startHostChat(t, h, "chat", crashCaps), "one")
	leaveCrashed(t, h, func(journal *hostlog.Store) {
		transcript, err := OpenSessionTranscript(t.Context(), journal, "chat", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := transcript.RecordTurn(t.Context(), 1, transcriptOwner("two"), TranscriptRunning); err != nil {
			t.Fatal(err)
		}
		for {
			used, _, err := journal.Room(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if used >= limit {
				return
			}
			size := 100_000
			if limit-used < 200_000 {
				size = 1000
			}
			if _, err := journal.Append(t.Context(), "chat", hostlog.Entry{Kind: "filler", Payload: make(hostlog.Payload, size)}); err != nil {
				t.Fatal(err)
			}
		}
	}, "chat")

	h = serveTestHost(t, root)
	if len(h.told) != 0 {
		t.Errorf("the owner reads %q", h.told)
	}
	if got := onlyConversation(t, h).Recovery.State; got != HostRecoveryLost {
		t.Errorf("the conversation is %q", got)
	}
	page, err := h.Sessions().feed(t.Context(), "chat", control.ReadJournal{})
	if err != nil {
		t.Fatal(err)
	}
	last := ""
	for _, r := range page.Records {
		if r.Turn == "two" && r.State != "" {
			last = r.State
		}
	}
	if last != string(TranscriptInterrupted) {
		t.Errorf("the answer under way is %q", last)
	}
}

// The list of permission requests has what the running provider asks. A provider
// that ended takes its request with it, and the next one's request is another.
func TestPermissionListFollowsTheProvider(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	if err := h.BindPermissionRules(HostPermissionRules{
		Decide: func(_ context.Context, req permission.Request, allow bool, source string) error { return nil },
		AsRoot: func(chattransport.PermissionAsk) bool { return false },
	}); err != nil {
		t.Fatal(err)
	}
	list := func() (ids []control.Ref) {
		t.Helper()
		reply, err := h.operation("", control.ListPermissions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range reply.Permissions.Requests {
			ids = append(ids, r.ID)
		}
		return ids
	}
	chat := startHostChat(t, h, "chat", crashCaps)
	chat.say("one")
	chat.received("one")
	chat.driver.Ask("call")
	chat.ask()
	first := list()
	if again := list(); len(first) != 1 || len(again) != 1 || again[0] != first[0] {
		t.Fatalf("listed %q, then %q", first, again)
	}
	if err := h.Sessions().CloseSession("chat"); err != nil {
		t.Fatal(err)
	}
	if left := list(); len(left) != 0 {
		t.Fatalf("the ended provider still asks: %q", left)
	}
	next := chat.reopen(h)
	if next.State().Conversation.Generation < 2 {
		t.Fatalf("the provider was not started again: %+v", next.State())
	}
	// The first message's end is unknown and holds the queue until the owner says.
	if _, err := h.operation("chat", control.MessageArrived{Message: "one"}); err != nil {
		t.Fatal(err)
	}
	next.say("two")
	next.received("two")
	answer := next.driver.Ask("call")
	next.ask()
	second := list()
	if len(second) != 1 || second[0] == first[0] {
		t.Fatalf("listed %q after %q", second, first)
	}
	if _, err := h.operation("", control.AnswerPermission{ID: first[0], Allow: true}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("the old request was answered: %v", err)
	}
	if _, err := h.operation("", control.AnswerPermission{ID: second[0], Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := <-answer; !got.Allow {
		t.Errorf("the provider got %+v", got)
	}
	if left := list(); len(left) != 0 {
		t.Errorf("an answered request is listed: %q", left)
	}
}
