package app

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
)

// nextEvents reads until an event of the kind arrives.
func nextEvents(t *testing.T, v *HostChat, until chattransport.EventKind) (seen []chattransport.Event) {
	t.Helper()
	limit := time.After(20 * time.Second)
	for {
		select {
		case e, ok := <-v.Events():
			if !ok {
				t.Fatalf("the view ended before %s: %+v", until, seen)
			}
			if seen = append(seen, e); e.Kind == until {
				return seen
			}
		case <-limit:
			t.Fatalf("no %s: %+v", until, seen)
		}
	}
}

func eventKinds(events []chattransport.Event) (kinds []chattransport.EventKind) {
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}

func TestTwoTerminalsSeeOneConversation(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	launch := marshalTestLaunch(t, driver.factory())
	first, fresh, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil || !fresh {
		t.Fatalf("%v %v", fresh, err)
	}
	second, fresh, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil || fresh {
		t.Fatalf("%v %v", fresh, err)
	}
	first.Events()
	second.Events()

	// One terminal goes away in mid-answer. The turn, and a message through the
	// host's own interface, go on.
	if err := first.Send(t.Context(), chattransport.Turn{ID: "one", Text: "work", Owner: true}); err != nil {
		t.Fatal(err)
	}
	nextEvents(t, first, HostTurnBegan)
	chat := &hostChat{HostSession: second.Conversation(), t: t, host: h, driver: driver}
	chat.until("the provider gets the message", func() bool { return slices.Contains(chat.got(), "one") })
	driver.Say("half")
	_ = first.Close()
	send := hostedCommand(h, "two", second.ConversationID(), control.ChatSend{Session: second.ConversationID(), TurnID: "two", Text: "more"})
	for range 2 { // a lost answer is asked for again
		if _, err := h.Submit(h.owner, send); err != nil {
			t.Fatal(err)
		}
	}
	driver.Say("rest")
	driver.Finish()
	seen := nextEvents(t, second, chattransport.EventResult)
	seen = slices.DeleteFunc(seen, func(e chattransport.Event) bool { return e.Kind == chattransport.EventSession })
	if seen[0].Kind != HostTurnBegan || seen[0].Text != "work" || !slices.Contains(eventKinds(seen), chattransport.EventText) {
		t.Errorf("the second terminal saw %+v", seen)
	}
	if seen = nextEvents(t, second, HostTurnBegan); seen[len(seen)-1].TurnID != "two" {
		t.Errorf("then %+v", seen)
	}
	if turn, ok := second.Turn("two"); !ok || !turn.Owner || turn.Text != "more" {
		t.Errorf("the message is %+v", turn)
	}

	// A terminal that comes in the middle of a turn, and one that comes after it.
	late, _, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	nextEvents(t, late, HostTurnBegan)
	chat.received("two")
	driver.Finish()
	nextEvents(t, late, chattransport.EventResult)
	nextEvents(t, second, chattransport.EventResult)
	chat.idle()
	chat.receivedAre("one", "two")
	if len(driver.script.Launches()) != 1 {
		t.Errorf("providers started: %q", driver.script.Launches())
	}
	if h.nativeTransport.busy() {
		t.Error("an open conversation without work keeps the host up")
	}
}

// A window prepares its history between opening the view and reading it. A turn
// that ends meanwhile is still told; one that was over before is not.
func TestViewTellsATurnThatEndedBeforeItWasRead(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	launch := marshalTestLaunch(t, driver.factory())
	first, _, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: first.Conversation(), t: t, host: h, driver: driver}
	turn := func(id string) {
		t.Helper()
		if err := first.Send(t.Context(), chattransport.Turn{ID: id, Text: "work", Owner: true}); err != nil {
			t.Fatal(err)
		}
		chat.received(id)
	}
	turn("one")
	during, _, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	driver.Finish()
	chat.idle()
	after, _, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]*HostChat{"the first view": first, "a view made in mid-turn": during} {
		seen := nextEvents(t, v, chattransport.EventResult)
		if end := seen[len(seen)-1]; end.TurnID != "one" || !slices.Contains(eventKinds(seen), HostTurnBegan) {
			t.Errorf("%s saw %+v", name, seen)
		}
	}
	after.Events()
	turn("two")
	if seen := nextEvents(t, after, HostTurnBegan); seen[len(seen)-1].TurnID != "two" {
		t.Errorf("a later view was told an old turn: %+v", seen)
	}
}

func TestTurnBelongsToWhoeverWroteIt(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	view, _, err := h.LaunchNativeChat(t.Context(), marshalTestLaunch(t, driver.factory()))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	owner, before := map[string]bool{}, map[string]bool{}
	undone := make(chan struct{}, 1)
	view.Observe(HostChatObserver{TurnBegins: func(turn chattransport.Turn) func() {
		mu.Lock()
		defer mu.Unlock()
		owner[turn.ID] = turn.Owner
		before[turn.ID] = !slices.ContainsFunc(driver.script.Received(), func(got chattransport.Turn) bool { return got.ID == turn.ID })
		return func() { undone <- struct{}{} }
	}})
	chat := &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	// Orders behind a notice, and a notice behind an order.
	for _, turn := range []chattransport.Turn{{ID: "n1", Text: "a notice"}, {ID: "o1", Text: "an order", Owner: true}, {ID: "n2", Text: "a notice"}} {
		if err := view.Send(t.Context(), turn); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"n1", "o1", "n2"} {
		chat.received(id)
		mu.Lock()
		if len(owner) != i+1 || owner[id] != (id == "o1") || !before[id] {
			t.Errorf("at %s: owner %v, told before the provider %v", id, owner, before)
		}
		mu.Unlock()
		driver.Finish()
	}
	chat.idle()
	driver.script.Fail(sessiontest.StepSend, sessiontest.Refuse)
	if err := view.Send(t.Context(), chattransport.Turn{ID: "o2", Text: "refused", Owner: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-undone:
	case <-time.After(20 * time.Second):
		t.Fatal("a refused message still counts as the running turn")
	}
}

func TestAnswerOnOneSurfaceClosesTheOther(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Permissions: true})
	launch := marshalTestLaunch(t, driver.factory())
	closed := make(chan string, 2)
	views := make([]*HostChat, 2)
	for i := range views {
		view, _, err := h.LaunchNativeChat(t.Context(), launch)
		if err != nil {
			t.Fatal(err)
		}
		view.Observe(HostChatObserver{AskClosed: func(ask chattransport.PermissionAsk) { closed <- ask.ID }})
		views[i] = view
	}
	if err := views[0].Send(t.Context(), chattransport.Turn{ID: "one", Text: "work", Owner: true}); err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: views[0].Conversation(), t: t, host: h, driver: driver}
	chat.received("one")
	answer := driver.Ask("call")
	ask := <-views[0].Permissions()
	if other := <-views[1].Permissions(); other.ID != ask.ID {
		t.Fatalf("%+v and %+v", ask, other)
	}
	if err := views[0].Decide(t.Context(), ask, chattransport.Decision{Allow: true}); err == nil {
		t.Error("somebody who is not the owner answered")
	}
	if err := views[1].Decide(h.owner, ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := <-answer; !got.Allow {
		t.Errorf("the provider got %+v", got)
	}
	for range views {
		if id := <-closed; id != ask.ID {
			t.Errorf("closed %s", id)
		}
	}
	if err := views[0].Decide(h.owner, ask, chattransport.Decision{}); !errors.Is(err, chattransport.ErrRefused) {
		t.Errorf("a second answer: %v", err)
	}
}

func TestNextLaunchContinuesTheConversation(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	open := func(conversation, session string) string {
		t.Helper()
		driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
		launch := marshalTestLaunch(t, driver.factory())
		launch.Conversation, launch.ProviderSession = conversation, session
		view, fresh, err := h.LaunchNativeChat(t.Context(), launch)
		if err != nil || !fresh {
			t.Fatalf("%v %v", fresh, err)
		}
		id := view.ConversationID()
		if err := h.NativeTransport().StopNativeChat(); err != nil {
			t.Fatal(err)
		}
		if _, err := h.NativeTransport().NativeChat("claude"); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("after the stop: %v", err)
		}
		return id
	}
	first := open("", "session-1")
	if again := open(first, "session-1"); again != first {
		t.Error("the recorded conversation was not continued")
	}
	if again := open("", "session-1"); again != first {
		t.Error("the same session of the provider became another conversation")
	}
	if other := open(first, "session-2"); other == first {
		t.Error("another session of the provider got into the conversation")
	}
}

func TestUncertainMessageIsReportedOnce(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	view, _, err := h.LaunchNativeChat(t.Context(), marshalTestLaunch(t, driver.factory()))
	if err != nil {
		t.Fatal(err)
	}
	unsent := make(chan hostlog.QueuedMessage, 4)
	view.Observe(HostChatObserver{Unsent: func(m hostlog.QueuedMessage) { unsent <- m }})
	view.Events()
	driver.script.Fail(sessiontest.StepReceived, sessiontest.Crash)
	if err := view.Send(t.Context(), chattransport.Turn{ID: "one", Text: "work", Owner: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-unsent:
		if m.ID != "one" || m.State != hostlog.MessageUncertain {
			t.Errorf("%+v", m)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("nobody was told")
	}
	if err := view.Send(t.Context(), chattransport.Turn{ID: "one", Text: "work", Owner: true}); err == nil || errors.Is(err, chattransport.ErrRefused) {
		t.Errorf("the same message again: %v", err)
	}
	if len(driver.script.Received()) != 1 || len(unsent) != 0 {
		t.Errorf("sent %d times, told %d times more", len(driver.script.Received()), len(unsent))
	}
}

// The owner changes the work mode in the middle of an answer. The conversation
// and the new one say that the answer was cut off, and the message that waited
// goes to the new agent, once.
func TestModeChangeCutsAnAnswerOffAndSaysSo(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	launch := marshalTestLaunch(t, driver.factory())
	view, _, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	old := &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	for _, id := range []string{"cut", "waits"} {
		if err := view.Send(t.Context(), chattransport.Turn{ID: id, Text: "text of " + id, Owner: true}); err != nil {
			t.Fatal(err)
		}
	}
	old.received("cut")
	driver.Say("half an answer")
	old.until("the text arrives", func() bool { return strings.Contains(old.transcriptText(), "half an answer") })

	if cut, err := h.NativeTransport().StopNativeChatForMode("auto"); err != nil || !cut {
		t.Fatalf("cut %v, %v", cut, err)
	}
	if state := old.receipt("cut"); state != hostlog.MessageCompleted {
		t.Errorf("the message of the cut answer is %q", state)
	}
	next, fresh, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil || !fresh || next.ConversationID() == view.ConversationID() {
		t.Fatalf("the next conversation: fresh %v, %v", fresh, err)
	}
	now := &hostChat{HostSession: next.Conversation(), t: t, host: h, driver: driver}
	now.until("the message that waited goes out", func() bool { return len(driver.script.Received()) == 2 })
	driver.Say("a whole answer")
	driver.Finish()
	now.idle()
	if got := driver.script.Received(); len(got) != 2 || importer.WithoutEarlier(got[1].Text) != "text of waits" || !strings.Contains(got[1].Text, "half an answer") {
		t.Errorf("the agents got %+v", got)
	}
	if open := old.open(); len(open) != 0 {
		t.Errorf("still waiting in the old conversation: %+v", open)
	}

	for _, c := range []*hostChat{old, now} {
		page, err := ReadSessionTranscript(t.Context(), c.journal, hostlog.TranscriptCursor{Session: c.ID()}, 200)
		if err != nil {
			t.Fatal(err)
		}
		cuts, text := 0, false
		for _, r := range page.Records {
			if r.Turn.ID == "cut" && r.State != TranscriptQueued && r.State != TranscriptRunning {
				if cuts++; r.State != TranscriptInterrupted || r.CutBy != "auto" || r.Carried != (c == now) {
					t.Errorf("the cut turn ends with %+v", r)
				}
			}
			text = text || strings.Contains(r.Event.Text, "half an answer")
		}
		if cuts != 1 || !text {
			t.Errorf("%d marks, partial text %v in %+v", cuts, text, page.Records)
		}
	}
}
