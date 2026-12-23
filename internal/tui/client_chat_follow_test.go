//go:build linux

package tui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// restartingHost is the host of an attached terminal that can go away and come
// back with another journal.
type restartingHost struct {
	control.Client

	mu        sync.Mutex
	hub       *control.Hub
	epoch     string
	away      bool
	tried     int // calls made while it was away
	records   []control.JournalRecord
	submitted []control.Command
	lose      int // answers that get lost
}

var errHostAway = errors.New("connection refused")

func (h *restartingHost) Subscribe(ctx context.Context, c control.Cursor) (control.Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hub.Subscribe(ctx, c)
}

func (h *restartingHost) Snapshot(context.Context, control.Query) (control.Snapshot, error) {
	return control.Snapshot{}, errHostAway
}

func (h *restartingHost) Submit(_ context.Context, c control.Command) (control.Receipt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.submitted = append(h.submitted, c)
	if h.lose > 0 {
		h.lose--
		return control.Receipt{}, errors.New("connection reset")
	}
	return control.Receipt{RequestID: c.RequestID, TargetID: c.TargetID, State: control.Accepted}, nil
}

func (h *restartingHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	read, ok := c.Operation.(control.ReadJournal)
	if !ok || c.Session != "chat-1" {
		return control.SessionReply{}, errors.New("not in this test")
	}
	if h.away {
		h.tried++
		return control.SessionReply{}, errHostAway
	}
	head := uint64(len(h.records))
	page := control.JournalPage{Head: head, Next: control.JournalCursor{HostEpoch: h.epoch, Seq: head}}
	from := read.After.Seq
	switch {
	case read.Before != 0:
		from = 0
	case read.After.HostEpoch != h.epoch:
		page.Reset, from = control.JournalResetEpoch, 0
	case from > head:
		page.Reset, from = control.JournalResetAhead, 0
	}
	page.Records = slices.Clone(h.records[from:])
	return control.SessionReply{Journal: &page}, nil
}

// add writes to the journal and says so.
func (h *restartingHost) add(records ...control.JournalRecord) {
	h.mu.Lock()
	h.append(records)
	hub := h.hub
	h.mu.Unlock()
	hub.Publish("chat-1", 0)
}

func (h *restartingHost) append(records []control.JournalRecord) {
	for _, r := range records {
		r.Seq = uint64(len(h.records)) + 1
		h.records = append(h.records, r)
	}
}

// replace has the host go on with another journal.
func (h *restartingHost) replace(epoch string, records []control.JournalRecord) {
	h.mu.Lock()
	h.epoch, h.records = epoch, nil
	h.append(records)
	hub := h.hub
	h.mu.Unlock()
	hub.Publish("chat-1", 0)
}

func (h *restartingHost) sent() []control.Command {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.submitted)
}

func saidTurn(id control.Ref, question, answer string) []control.JournalRecord {
	return []control.JournalRecord{
		{Turn: id, State: "running", Text: control.Text(question)},
		{Turn: id, Kind: "text", Message: "reply-" + id, Text: control.Text(answer)},
		{Turn: id, Kind: "result"},
	}
}

// restartingWindow is a terminal attached to a host that has these records.
func restartingWindow(t *testing.T, session string, records ...control.JournalRecord) (*Workspace, *restartingHost) {
	t.Helper()
	w, _ := realControlWorkspace(t, session)
	w.screen = NewScreen(nil)
	if err := saveChatBinding(w.providerRoot(), chatBinding{Provider: "codex", Conversation: "chat-1"}); err != nil {
		t.Fatal(err)
	}
	h := &restartingHost{hub: control.NewHub("one", 32), epoch: "one"}
	h.append(records)
	t.Cleanup(w.Close)
	w.AttachExecutionClient(h)
	return w, h
}

func onceEach(t *testing.T, w *Workspace, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if n := len(chatRoles(w, text)); n != 1 {
			t.Errorf("%q is on the screen %d times", text, n)
		}
	}
}

func TestAttachedChatFollowsAHostThatComesBack(t *testing.T) {
	first, second := saidTurn("one", "first question", "first answer"), saidTurn("two", "second question", "second answer")
	for _, test := range []struct {
		name string
		away func(*testing.T, *Workspace, *restartingHost)
		back func(*restartingHost)
	}{
		{
			name: "another run of the host",
			away: func(t *testing.T, w *Workspace, h *restartingHost) {
				h.mu.Lock()
				h.away = true
				h.hub.Close()
				h.mu.Unlock()
				// Nothing is known to be wrong with what is on the screen.
				onceEach(t, w, "first question", "first answer")
			},
			back: func(h *restartingHost) {
				h.mu.Lock()
				h.away, h.epoch, h.hub = false, "two", control.NewHub("two", 32)
				h.append(second)
				h.mu.Unlock()
			},
		},
		{
			name: "the same run after reads that failed",
			away: func(t *testing.T, w *Workspace, h *restartingHost) {
				h.mu.Lock()
				h.away = true
				hub := h.hub
				h.mu.Unlock()
				hub.Publish("chat-1", 0)
				chatWaitFor(t, "the end of the view", func() bool { return !w.nativeChatActive() })
			},
			back: func(h *restartingHost) {
				h.mu.Lock()
				h.away = false
				h.mu.Unlock()
				h.add(second...)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			w, h := restartingWindow(t, "SESSION-host-back", first...)
			chatWaitFor(t, "the conversation", func() bool { return len(chatRoles(w, "first answer")) == 1 })
			test.away(t, w, h)
			test.back(h)
			chatWaitFor(t, "what was said meanwhile", func() bool { return len(chatRoles(w, "second answer")) == 1 })
			onceEach(t, w, "first question", "first answer", "second question")
			h.add(saidTurn("three", "third question", "third answer")...)
			chatWaitFor(t, "what is said now", func() bool { return len(chatRoles(w, "third answer")) == 1 })
			onceEach(t, w, "first answer", "second answer", "third question")
			if n := len(h.sent()); n != 0 {
				t.Errorf("the window sent %d messages by itself", n)
			}
		})
	}
}

// The journal starts again in the middle of a turn. The window shows what the
// new one has, and knows whether the turn still runs.
func TestAttachedChatReadsAResetJournalDuringATurn(t *testing.T) {
	begun := []control.JournalRecord{
		{Turn: "one", State: "running", Text: "the question"},
		{Turn: "one", Kind: "text", Message: "m1", Text: "a first part"},
		{Turn: "one", Kind: "text", Message: "m2", Text: "a removed part"},
	}
	for _, test := range []struct {
		name, epoch string
		records     []control.JournalRecord
		running     bool
	}{
		{"another run, the turn goes on", "two", begun[:2], true},
		{"another run, the turn was cut off", "two", append(slices.Clone(begun[:2]), control.JournalRecord{Turn: "one", State: "interrupted", Text: "the question"}), false},
		{"a shorter journal of the same run", "one", begun[:2], true},
	} {
		t.Run(test.name, func(t *testing.T) {
			w, h := restartingWindow(t, "SESSION-journal-reset", begun...)
			running := func() bool {
				w.chat.mu.Lock()
				defer w.chat.mu.Unlock()
				return w.chat.turnRunning
			}
			chatWaitFor(t, "the running turn", func() bool { return len(chatRoles(w, "a removed part")) == 1 && running() })
			h.replace(test.epoch, test.records)
			chatWaitFor(t, "the new journal", func() bool {
				return len(chatRoles(w, "a removed part")) == 0 && len(chatRoles(w, "a first part")) == 1 && running() == test.running
			})
			onceEach(t, w, "the question")
			if test.running {
				h.add(control.JournalRecord{Turn: "one", Kind: "text", Message: "m3", Text: "the last part"}, control.JournalRecord{Turn: "one", Kind: "result"})
				chatWaitFor(t, "the end of the turn", func() bool { return len(chatRoles(w, "the last part")) == 1 && !running() })
			}
			onceEach(t, w, "the question", "a first part")
		})
	}
}

// No answer of the host came through. The message may have arrived, so it is
// not sent again by itself, and the owner reads that nobody knows.
func TestAttachedMessageWithoutAnAnswerIsUncertain(t *testing.T) {
	w, h := restartingWindow(t, "SESSION-uncertain", saidTurn("one", "a question", "an answer")...)
	chatWaitFor(t, "the conversation", func() bool { return len(chatRoles(w, "an answer")) == 1 })
	h.mu.Lock()
	h.lose = clientChatRetry
	h.mu.Unlock()
	w.focusNativeChat(true)
	w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "typed here"})
	w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "the reason", func() bool { return slices.Contains(chatRoles(w, "connection reset"), chat.Error) })
	if text := w.composer.Text(); text != "typed here" {
		t.Errorf("the message is not back in the input: %q", text)
	}
	if roles := chatRoles(w, "Not sent"); len(roles) != 0 {
		t.Error("the window says that the message was not sent")
	}
	sent := h.sent()
	if len(sent) != clientChatRetry {
		t.Fatalf("%d commands were sent, want %d", len(sent), clientChatRetry)
	}
	for _, c := range sent[1:] {
		if c != sent[0] {
			t.Errorf("asked again with another command: %+v", c)
		}
	}
}
