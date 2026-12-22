package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

// The owner edits, removes, releases and sends the waiting messages over the
// wire, and a text that was shown masked is never saved with its mask.
func TestWaitingMessagesOverTheWire(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	const secret = "tulip-harbour-seven"
	driver := newHostChatDriver(chattransport.Capabilities{})
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "chat", Provider: "fake", Driver: driver.factory(), Secrets: func() []string { return []string{secret} }})
	if err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: session, t: t, host: h, driver: driver}
	chat.say("one")
	chat.received("one")
	chat.say("two")
	chat.say("three")
	exact := "the key is " + secret + "\nin " + h.runtime.ProjectRoot() + "/a.go"
	if _, err := chat.Send(t.Context(), HostMessage{ID: "four", Text: exact}); err != nil {
		t.Fatal(err)
	}
	queue := func() map[control.Ref]control.QueuedMessage {
		t.Helper()
		reply, err := h.operation("chat", control.ListQueue{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[control.Ref]control.QueuedMessage{}
		for _, m := range reply.Queue.Messages {
			out[m.ID] = m
		}
		return out
	}
	was := queue()
	if was["two"].Masked || !was["four"].Masked || strings.Contains(string(was["four"].Text), secret) {
		t.Fatalf("%+v", was)
	}

	reply, err := h.operation("chat", control.EditQueued{Message: "two", Revision: was["two"].Revision, Text: "two,\nchanged"})
	if err != nil || reply.Message.Text != "two,\nchanged" || reply.Message.Revision == was["two"].Revision {
		t.Fatalf("edit: %+v %v", reply.Message, err)
	}
	if _, err := h.operation("chat", control.EditQueued{Message: "two", Revision: was["two"].Revision, Text: "from an old page"}); !errors.Is(err, model.ErrConflict) {
		t.Errorf("an edit of what was not seen: %v", err)
	}

	four := was["four"]
	if _, err := h.operation("chat", control.EditQueued{Message: "four", Revision: four.Revision, Text: string(four.Text) + "!"}); !errors.Is(err, model.ErrPolicyDenied) || !strings.Contains(err.Error(), "hidden") {
		t.Errorf("a masked text was taken: %v", err)
	}
	if _, _, err := h.ExactWaiting(t.Context(), "chat", "four"); !errors.Is(err, model.ErrPolicyDenied) {
		t.Errorf("somebody else reads the exact text: %v", err)
	}
	if err := h.EditExactWaiting(t.Context(), "chat", "four", four.Revision, "x"); !errors.Is(err, model.ErrPolicyDenied) {
		t.Errorf("somebody else edits: %v", err)
	}
	text, revision, err := h.ExactWaiting(h.owner, "chat", "four")
	if err != nil || text != exact || revision != four.Revision {
		t.Fatalf("the owner at the host gets %q %d %v", text, revision, err)
	}
	if err := h.EditExactWaiting(h.owner, "chat", "four", revision, text+"!"); err != nil {
		t.Fatal(err)
	}
	if open := chat.open(); string(open[len(open)-1].Text) != exact+"!" {
		t.Errorf("saved as %q", open[len(open)-1].Text)
	}

	if reply, err := h.operation("chat", control.RemoveQueued{Message: "three", Revision: was["three"].Revision}); err != nil || reply.Message.State != string(hostlog.MessageWithdrawn) {
		t.Errorf("remove: %+v %v", reply.Message, err)
	}
	if _, err := h.operation("chat", control.SendQueuedNow{Message: "two", Revision: queue()["two"].Revision}); !errors.Is(err, model.ErrConflict) {
		t.Errorf("sent into a turn that takes nothing: %v", err)
	}

	if err := chat.Stop(t.Context()); err != nil && !errors.Is(err, chattransport.ErrUnsupported) {
		t.Fatal(err)
	}
	if now := queue(); !now["two"].Held || !now["four"].Held {
		t.Fatalf("after a stop: %+v", now)
	}
	if _, err := h.operation("chat", control.ContinueQueue{Held: []control.Ref{"two"}}); !errors.Is(err, model.ErrConflict) || !queue()["two"].Held {
		t.Errorf("released more than was seen: %v", err)
	}
	if reply, err := h.operation("chat", control.ContinueQueue{Held: []control.Ref{"two", "four"}}); err != nil || reply.Queue.Messages[len(reply.Queue.Messages)-1].Held {
		t.Errorf("continue: %+v %v", reply.Queue, err)
	}
	if _, err := h.operation("chat", control.MessageArrived{Message: "nothing"}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("an unknown message: %v", err)
	}
}

// Two surfaces answer "did this arrive?" at once, for a message that was edited
// and so sent under another ID than its own. One answer counts.
func TestOneAnswerForAnUncertainMessage(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true})
	chat.say("one")
	chat.received("one")
	chat.say("two")
	if _, err := h.operation("chat", control.EditQueued{Message: "two", Revision: 1, Text: "two again"}); err != nil {
		t.Fatal(err)
	}
	chat.driver.Finish()
	chat.received("two#2")
	if err := h.Sessions().CloseSession("chat"); err != nil {
		t.Fatal(err)
	}
	waits := func() control.QueuedMessage {
		t.Helper()
		reply, err := h.operation("chat", control.ListQueue{})
		if err != nil || len(reply.Queue.Messages) != 1 {
			t.Fatalf("%+v %v", reply.Queue, err)
		}
		return reply.Queue.Messages[0]
	}
	if m := waits(); m.ID != "two" || m.State != string(hostlog.MessageUncertain) {
		t.Fatalf("%+v", m)
	}
	if _, err := h.operation("chat", control.SendMessageAgain{Message: "two", NewID: "three"}); !errors.Is(err, model.ErrUnavailable) || waits().State != string(hostlog.MessageUncertain) {
		t.Fatalf("sent again without a provider: %v", err)
	}
	chat = chat.reopen(h)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, op := range []control.SessionOperation{control.MessageArrived{Message: "two"}, control.SendMessageAgain{Message: "two", NewID: "three"}} {
		wg.Add(1)
		go func() { defer wg.Done(); _, errs[i] = h.operation("chat", op) }()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), model.ErrConflict) {
		t.Fatalf("both answers: %v", errs)
	}
	if errs[1] == nil {
		chat.received("three")
	} else if _, err := h.operation("chat", control.MessageArrived{Message: "two"}); err != nil {
		t.Errorf("the same answer again: %v", err)
	}
	if _, err := h.operation("chat", control.SendMessageAgain{Message: "two", NewID: "four"}); !errors.Is(err, model.ErrConflict) {
		t.Errorf("an answer after the answer: %v", err)
	}
}

// Earlier pages of a history that was cut say so where it begins.
func TestEarlierPageStopsAtACut(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{})
	for _, id := range []string{"one", "two"} {
		chat.say(id)
		chat.received(id)
		chat.driver.Finish()
		chat.idle()
	}
	if err := h.Sessions().CloseSession("chat"); err != nil {
		t.Fatal(err)
	}
	read := func(before uint64) control.JournalPage {
		t.Helper()
		reply, err := h.operation("chat", control.ReadJournal{Before: before})
		if err != nil {
			t.Fatal(err)
		}
		return *reply.Journal
	}
	if page := read(1 << 40); page.CutHere || len(page.Records) == 0 {
		t.Fatalf("a whole history: %+v", page)
	}
	records, err := chat.journal.ReadTranscript(t.Context(), hostlog.TranscriptCursor{Session: "chat"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := chat.journal.Cut(context.Background(), "chat", records.Records[2].Seq, hostlog.Payload("summary")); err != nil {
		t.Fatal(err)
	}
	if page := read(1 << 40); !page.CutHere || page.Records[0].Seq != 4 {
		t.Errorf("down to the cut: %+v", page)
	}
	if page := read(3); !page.CutHere || len(page.Records) != 0 {
		t.Errorf("below the cut: %+v", page)
	}
}
