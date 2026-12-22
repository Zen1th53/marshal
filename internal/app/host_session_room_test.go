package app

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// A nearly full journal gives up the saved text of the oldest conversation that is
// over, and that one can still go on. What is open or waits for the owner stays.
func TestOldConversationMakesRoom(t *testing.T) {
	hostTestHome(t)
	hostJournalBytes = 4 << 20
	t.Cleanup(func() { hostJournalBytes = 0 })
	h := serveTestHost(t, diffTestRepo(t))
	s := h.Sessions()
	var mu sync.Mutex
	var told []string
	h.runtime.SetActivitySink(func(line string) { mu.Lock(); told = append(told, line); mu.Unlock() })
	caps := chattransport.Capabilities{Resume: true}
	drivers := map[string]*hostChatDriver{}
	talk := func(id string, bytes int) *hostChat {
		t.Helper()
		drivers[id] = newHostChatDriver(caps)
		chat := openHostChat(t, h, id, drivers[id])
		chat.say(id + "-1")
		chat.received(id + "-1")
		drivers[id].Finish()
		chat.idle()
		for range bytes / 100_000 {
			if _, err := chat.journal.Append(t.Context(), id, hostlog.Entry{Kind: "filler", Payload: make(hostlog.Payload, 100_000)}); err != nil {
				t.Fatal(err)
			}
		}
		return chat
	}
	closed := func(id string) {
		t.Helper()
		if err := s.CloseSession(id); err != nil {
			t.Fatal(err)
		}
	}
	cutThrough := func(id string) uint64 {
		t.Helper()
		page, err := s.feed(t.Context(), id, control.ReadJournal{})
		if err != nil {
			t.Fatal(err)
		}
		return page.CutThrough
	}

	// The oldest one has a question that waits for the owner.
	talk("asks", 800_000)
	if _, err := s.Decisions().AskOwner(h.owner, SessionDecisionRequest{ID: "q", Session: "asks", Revision: "1", Tree: "t",
		Subject: []byte("subject"), Question: "Go on?", Choices: []string{"yes", "no"}}); err != nil {
		t.Fatal(err)
	}
	closed("asks")
	old := talk("old", 1_200_000)
	if err := s.noteLaunch(t.Context(), "old", hostLaunchedAs{Role: HostRoleSession, Model: "m"}); err != nil {
		t.Fatal(err)
	}
	choices, _ := json.Marshal([]chattransport.Choice{{Option: chattransport.OptionModel, Value: "m"}})
	if _, err := old.journal.Append(t.Context(), "old", hostlog.Entry{Kind: hostChoicesKind, Payload: choices}); err != nil {
		t.Fatal(err)
	}
	closed("old")
	talk("stays-open", 1_500_000)
	talk("last", 300_000)
	closed("last")

	talk("new", 0)
	for id, want := range map[string]bool{"asks": false, "old": true, "stays-open": false, "last": false, "new": false} {
		if got := cutThrough(id) > 0; got != want {
			t.Errorf("%s was cut: %v, want %v", id, got, want)
		}
	}
	mu.Lock()
	if len(told) != 1 || !strings.Contains(told[0], `removed the saved text of an old conversation ("text of old-1")`) {
		t.Errorf("the owner was told %q", told)
	}
	mu.Unlock()
	entry, said, err := s.entry(t.Context(), mustKnow(t, s, "old"))
	if err != nil || !said || entry.Title != "text of old-1" || entry.UpdatedAt.IsZero() {
		t.Errorf("in the list it is %+v, %v, %v", entry, said, err)
	}
	if as, err := s.launchedAs(t.Context(), "old"); err != nil || as.Role != HostRoleSession || as.Model != "m" {
		t.Errorf("it was opened as %+v, %v", as, err)
	}
	if got, err := s.savedChoices(t.Context(), "old"); err != nil || len(got) != 1 || got[0].Value != "m" {
		t.Errorf("its choices are %+v, %v", got, err)
	}
	if _, err := s.shown(t.Context(), "old"); !errors.Is(err, ErrTranscriptCut) {
		t.Errorf("a copy of it: %v", err)
	}

	// It goes on with what the provider has.
	closed("stays-open") // the scripted providers all give their sessions one name
	closed("new")
	again := openHostChat(t, h, "old", &hostChatDriver{script: drivers["old"].script, sent: map[string][]chattransport.Attachment{}})
	again.say("old-2")
	again.received("old-2")
	if text := again.transcriptText(); !strings.Contains(text, "old-2") || strings.Contains(text, "old-1") {
		t.Errorf("it shows %q", text)
	}
}

func mustKnow(t *testing.T, s *HostSessions, id string) HostConversation {
	t.Helper()
	c, ok := s.conversation(id)
	if !ok {
		t.Fatalf("%s is not known", id)
	}
	return c
}
