//go:build linux

package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// journalHost is a host behind a socket that keeps one conversation.
type journalHost struct {
	control.Client
	hub *control.Hub

	mu      sync.Mutex
	epoch   string
	process uint64 // the newest of the provider
	records []control.JournalRecord
	queue   []control.QueuedMessage
	answers []control.Ref // the messages said to have arrived
}

func (h *journalHost) Snapshot(context.Context, control.Query) (control.Snapshot, error) {
	return control.Snapshot{}, model.ErrUnavailable
}

func (h *journalHost) Subscribe(ctx context.Context, c control.Cursor) (control.Subscription, error) {
	return h.hub.Subscribe(ctx, c)
}

func (h *journalHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if answer, ok := c.Operation.(control.MessageArrived); ok && c.Session == "chat-1" {
		h.mu.Lock()
		h.queue, h.answers = nil, append(h.answers, answer.Message)
		h.mu.Unlock()
		h.hub.Publish("chat-1", 0)
		return control.SessionReply{State: control.Completed}, nil
	}
	switch op := c.Operation.(type) {
	case control.ListQueue:
		h.mu.Lock()
		defer h.mu.Unlock()
		return control.SessionReply{Queue: &control.MessageQueue{Messages: slices.Clone(h.queue)}}, nil
	case control.EditQueued:
		h.mu.Lock()
		h.queue[0].Text, h.queue[0].Revision = control.Text(op.Text), op.Revision+1
		h.mu.Unlock()
		h.hub.Publish("chat-1", 0)
		return control.SessionReply{State: control.Completed}, nil
	}
	op, ok := c.Operation.(control.ReadJournal)
	if !ok || c.Session != "chat-1" {
		return control.SessionReply{}, model.ErrUnavailable
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	head := uint64(len(h.records))
	page := control.JournalPage{Head: head, Generation: h.process, Queue: &control.MessageQueue{Messages: slices.Clone(h.queue)}}
	from, to := op.After.Seq, min(op.After.Seq+uint64(op.Limit), head)
	if op.Before != 0 {
		to = min(op.Before-1, head)
		from = to - min(to, uint64(op.Limit))
	} else if op.After.HostEpoch != h.epoch {
		page.Reset, from, to = control.JournalResetEpoch, 0, min(uint64(op.Limit), head)
	}
	page.Records = slices.Clone(h.records[from:to])
	page.Next = control.JournalCursor{HostEpoch: h.epoch, Seq: to}
	return control.SessionReply{Journal: &page}, nil
}

func (h *journalHost) add(records ...control.JournalRecord) {
	h.mu.Lock()
	for _, r := range records {
		r.Seq = uint64(len(h.records)) + 1
		h.records = append(h.records, r)
	}
	h.mu.Unlock()
	h.hub.Publish("chat-1", 0)
}

func (h *journalHost) turn(n int) {
	id := control.Ref(fmt.Sprintf("m%d", n))
	h.add(control.JournalRecord{Turn: id, State: "running", Text: control.Text(fmt.Sprintf("question %d", n))},
		control.JournalRecord{Turn: id, Kind: "text", Message: "reply-" + id, Text: control.Text(fmt.Sprintf("answer %d", n))},
		control.JournalRecord{Turn: id, Kind: "result"})
}

// A short conversation is complete, though the provider's process started before
// the first message, and a sent message with a path in it is not "not sent".
func TestShortHostedConversationIsComplete(t *testing.T) {
	w, runtime := receiptTestWorkspace(t, "hosted-short")
	t.Cleanup(w.Close)
	h := &journalHost{hub: control.NewHub("one", 32), epoch: "one"}
	h.add(control.JournalRecord{Kind: "session"})
	h.turn(1)
	w.executionClient = h
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	c := w.newConsoleThread()
	painted := w.boardRevision.Load()
	log := w.consoleThreadCurrent()
	if c.quiet() || !log.snapshot().truncated && log.place() == (control.JournalCursor{}) {
		t.Error("a conversation that was not read yet looks empty")
	}
	chatWaitFor(t, "a repaint with the history", func() bool {
		return w.boardRevision.Load() != painted && strings.Contains(consoleThreadText(c, 80, 21), "answer 1")
	})
	if got := consoleThreadText(c, 80, 21); strings.Contains(got, "truncated") {
		t.Errorf("a complete conversation is shown as\n%s", got)
	}
	src, ok := w.webThreadSource()
	if !ok || src.Truncated || src.Conversation != "chat-1" {
		t.Errorf("the Web gets truncated=%t of %q", src.Truncated, src.Conversation)
	}
	mark := log.mark()
	text := "look at " + runtime.ProjectRoot() + "/main.go"
	if mark.took(text) {
		t.Error("nothing was sent yet")
	}
	h.add(control.JournalRecord{Turn: "m2", State: "running", Text: "look at main.go"})
	chatWaitFor(t, "the sent message", func() bool { return mark.took(text) })
}

type journalChat struct{ chattransport.Transport }

func (journalChat) ConversationID() string { return "chat-1" }

// A long conversation has the same end in the terminal and on the Web, goes on
// after another run of the host, and says when a message may not have arrived.
func TestHostedConversationIsTheSameInTerminalAndWeb(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "hosted-thread")
	t.Cleanup(w.Close)
	h := &journalHost{hub: control.NewHub("one", 32), epoch: "one"}
	for n := range 3000 {
		h.turn(n)
	}
	w.executionClient = h
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	page := openWebThreadPage(t, w)
	c := w.newConsoleThread()

	same := func(what, last string) *webboard.Thread {
		t.Helper()
		var web *webboard.Thread
		var terminal vm.Thread
		var a, b []string
		chatWaitFor(t, what, func() bool {
			_, web = page.connect()
			terminal = vm.ProjectThread(w.consoleThreadCurrent().snapshot().records)
			a, b = nil, nil
			if web != nil {
				for _, turn := range web.Turns {
					a = append(a, turn.Prompt)
					for _, block := range turn.Blocks {
						a = append(a, block.Text)
					}
				}
			}
			for _, turn := range terminal.Turns {
				b = append(b, turn.Prompt)
				for _, block := range turn.Blocks {
					b = append(b, block.Text)
				}
			}
			return slices.Equal(a, b) && len(a) > 0 && a[len(a)-1] == last
		})
		if len(web.Turns) != 16 || !web.Truncated || web.Resync || terminal.Resync {
			t.Fatalf("%s: %d turns, truncated %t, resync %t %t", what, len(web.Turns), web.Truncated, web.Resync, terminal.Resync)
		}
		if got := consoleThreadText(c, 80, 40); !strings.Contains(got, last) {
			t.Fatalf("%s: the terminal shows\n%s", what, got)
		}
		return web
	}
	before := same("the end of 9000 records", "answer 2999")
	log := w.consoleThreadCurrent()

	// More than the window holds: old rows leave, the others keep their names.
	for n := 3000; n < 3010; n++ {
		h.turn(n)
	}
	after := same("what followed", "answer 3009")
	if before.Turns[15].ID != after.Turns[5].ID || before.Turns[15].Blocks[0].ID != after.Turns[5].Blocks[0].ID {
		t.Error("a row got another key when older ones left")
	}

	h.mu.Lock()
	h.epoch = "two"
	h.queue = []control.QueuedMessage{{ID: "m3010", Revision: 1, State: "uncertain", Text: "question 3010"}}
	h.mu.Unlock()
	h.add(control.JournalRecord{Turn: "m3010", State: "running", Text: "question 3010"}, control.JournalRecord{Turn: "m3010", State: "interrupted", Text: "question 3010"})
	lost := same("the conversation in another host", "question 3010")
	if w.consoleThreadCurrent() != log {
		t.Error("the terminal lost its place")
	}
	if last := lost.Turns[15]; last.State != "interrupted" || last.Delivery != "uncertain" {
		t.Errorf("the lost message is %+v", last)
	}
	if n := c.notice(); !n.Failed || !strings.Contains(n.Text, "Not known whether your message arrived: question 3010") {
		t.Errorf("the terminal says %+v", n)
	}
}

// The owner answers for a lost message with two keys, and the card closes in the
// terminal and on the Web. Scrolling on at the top loads what came before.
func TestDeliveryKeysAndEarlierTurns(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "hosted-delivery")
	t.Cleanup(w.Close)
	h := &journalHost{hub: control.NewHub("one", 32), epoch: "one"}
	h.add(control.JournalRecord{Kind: "session"})
	for n := range 40 {
		h.turn(n)
	}
	h.queue = []control.QueuedMessage{{ID: "m40", Revision: 1, State: "uncertain", Text: "question 40"}}
	h.add(control.JournalRecord{Turn: "m40", State: "interrupted", Text: "question 40"})
	w.executionClient = h
	w.boardSettings.workMode = "manual"
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.homeBoard, w.state.Marshal = true, &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	page := openWebThreadPage(t, w)
	if _, err := w.handleCommand(t.Context(), "/view console"); err != nil {
		t.Fatal(err)
	}
	shows := func(what, text string) {
		t.Helper()
		chatWaitFor(t, what, func() bool { return strings.Contains(mountedThreadFrame(w), text) })
	}
	shows("the card", "Not known whether your message arrived: question 40")
	w.focusNativeChat(false)
	if c := w.mountedConsole(); !c.keys {
		statusPress(t, w, "\t")
	}
	statusPress(t, w, "u")
	shows("the choice", "y it arrived / a send again")
	statusPress(t, w, "y")
	chatWaitFor(t, "the card to close on both", func() bool {
		raw, _ := page.connect()
		return !strings.Contains(mountedThreadFrame(w), "Not known whether") && strings.Contains(string(raw), `"queue":[]`)
	})
	h.mu.Lock()
	answers := slices.Clone(h.answers)
	h.mu.Unlock()
	if !slices.Equal(answers, []control.Ref{"m40"}) {
		t.Errorf("the host was told %q", answers)
	}

	// The Web reads the same earlier turns through its own server.
	_, thread := page.connect()
	turns := thread.Turns
	for range 10 {
		reply := page.conversation(map[string]any{"conversation": "chat-1", "request": "r", "action": "earlier", "turn": turns[0].ID})
		if reply.Status != "done" {
			t.Fatalf("an earlier part on the Web: %+v", reply)
		}
		turns = slices.Concat(reply.Turns, turns)
		if !reply.More {
			break
		}
	}
	for n, turn := range turns {
		if want := fmt.Sprintf("question %d", n); turn.Prompt != want {
			t.Fatalf("turn %d on the Web is %q", n, turn.Prompt)
		}
	}
	if len(turns) != 41 {
		t.Errorf("the Web has %d of 41 turns", len(turns))
	}

	w.focusNativeChat(true)
	c := w.homeThread()
	chatWaitFor(t, "the beginning of the conversation", func() bool {
		c.key(t.Context(), KeyEvent{Type: KeyPgUp})
		return strings.Contains(consoleThreadText(c, 80, 40), "question 0")
	})
	if got := c.pastNote(); got != "The conversation begins here." {
		t.Errorf("at the top the terminal says %q", got)
	}
	seen := map[string]bool{}
	for _, turn := range c.past.turns {
		if seen[turn.ID] || slices.ContainsFunc(c.past.live, func(l vm.ThreadTurn) bool { return l.ID == turn.ID }) {
			t.Errorf("turn %s is shown twice", turn.ID)
		}
		seen[turn.ID] = true
	}
	if n := len(c.past.turns) + len(c.past.live); n != 41 {
		t.Errorf("%d of 41 turns are shown", n)
	}
}

// What the owner types into a waiting message, or presses in the list of them,
// never answers a permission card that stands beside it.
func TestDeliveryKeysNeverAnswerACard(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "hosted-editor")
	t.Cleanup(w.Close)
	h := &journalHost{hub: control.NewHub("one", 32), epoch: "one"}
	h.turn(1)
	h.queue = []control.QueuedMessage{{ID: "m2", Revision: 1, State: "intent", Text: "wait"}}
	w.executionClient = h
	w.boardSettings.workMode = "manual"
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.homeBoard, w.state.Marshal = true, &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	if _, err := w.handleCommand(t.Context(), "/view console"); err != nil {
		t.Fatal(err)
	}
	w.focusNativeChat(false)
	c := w.mountedConsole()
	if !c.keys {
		statusPress(t, w, "\t")
	}
	shows := func(text string) {
		t.Helper()
		chatWaitFor(t, text, func() bool { return strings.Contains(mountedThreadFrame(w), text) })
	}
	shows("1 message waits.")
	statusPress(t, w, "u")
	shows("n send now / e edit")
	dvInbox(w, "one.example")
	mountedThreadFrame(w)
	statusPress(t, w, "y")
	if c.attention.arm.armed {
		t.Fatal("a key of the list armed the permission card")
	}
	statusPress(t, w, "e")
	shows("Enter saves")
	at := time.Now()
	for i, r := range " yes y" {
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyRune, Rune: r, Burst: true, At: at.Add(time.Duration(i) * time.Millisecond)})
	}
	statusPress(t, w, "\r")
	shows("Saved.")
	h.mu.Lock()
	defer h.mu.Unlock()
	if got := h.queue[0].Text; got != "wait yes y" {
		t.Errorf("the message says %q", got)
	}
	if c.attention.arm.armed || len(w.boardInbox()) != 1 {
		t.Error("typed text answered the permission card")
	}
}

func (p webThreadPage) conversation(body map[string]any) (reply webboard.ConversationReply) {
	p.t.Helper()
	data, _ := json.Marshal(body)
	q, _ := http.NewRequestWithContext(p.t.Context(), http.MethodPost, p.base+"/api/conversation", bytes.NewReader(data))
	q.Header.Set("Origin", p.base)
	q.Header.Set("Authorization", "Bearer "+p.session)
	q.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		p.t.Fatal(err)
	}
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(&reply); err != nil {
		p.t.Fatal(err)
	}
	return reply
}
