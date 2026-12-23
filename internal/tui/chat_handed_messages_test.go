package tui

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// A message that the host has follows what the host says about it, and the line
// "queued and goes next" ends when nothing goes next.
func TestHandedMessageFollowsTheHost(t *testing.T) {
	for _, tc := range []struct {
		name  string
		queue []control.QueuedMessage
		state string // "" for no line any more
		next  bool
	}{
		{"it waits", []control.QueuedMessage{{ID: "m1", State: "intent"}}, sayQueued, true},
		{"it was changed on the page", []control.QueuedMessage{{ID: "m1", Revision: 2, State: "intent", Text: "other words"}}, sayQueued, true},
		{"it is held", []control.QueuedMessage{{ID: "m1", State: "intent", Held: true}}, sayQueued, false},
		{"it was removed", nil, "", false},
		{"another one is left", []control.QueuedMessage{{ID: "m2", State: "intent"}}, "", false},
		{"it was sent now", []control.QueuedMessage{{ID: "m1", State: "sending"}}, saySent, false},
		{"it arrived", []control.QueuedMessage{{ID: "m1", State: "acknowledged"}}, saySent, false},
		{"it was refused", []control.QueuedMessage{{ID: "m1", State: "refused"}}, sayFailed, false},
		{"nobody knows", []control.QueuedMessage{{ID: "m1", State: "uncertain"}}, sayFailed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := quitTestWorkspace(t)
			defer w.Close()
			w.sayNote(sayEcho{id: 1, turnID: "m1", Text: "go on", State: sayQueued, handed: true})
			w.memoryAnswer(sayWaitsNote, false)
			log := newConsoleThreadLog()
			log.queue = &control.MessageQueue{Messages: tc.queue}
			w.settleHanded(w.handedSaid(), log)
			state := ""
			if said := w.sayEchoList(); len(said) != 0 {
				state = said[0].State
			}
			if state != tc.state || (quitAnswer(w) == sayWaitsNote) != tc.next {
				t.Fatalf("state %q, footer %q", state, quitAnswer(w))
			}
		})
	}
}

// messagesHost keeps the messages of several conversations.
type messagesHost struct {
	control.Client
	waiting    map[string][]control.QueuedMessage
	unreadable map[string]bool
	noList     bool
	settled    []control.SessionOperation
	in         []string
}

func (h *messagesHost) Subscribe(context.Context, control.Cursor) (control.Subscription, error) {
	return nil, model.ErrUnavailable
}

func (h *messagesHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	session := c.Session
	switch op := c.Operation.(type) {
	case control.ListQueue:
		if h.unreadable[session] {
			return control.SessionReply{}, errors.New("the disk is full")
		}
		messages, ok := h.waiting[session]
		if !ok {
			return control.SessionReply{}, model.ErrNotFound
		}
		return control.SessionReply{State: control.Completed, Queue: &control.MessageQueue{Messages: messages}}, nil
	case control.ListSessions:
		if h.noList {
			return control.SessionReply{}, errors.New("the disk is full")
		}
		open := false
		return control.SessionReply{State: control.Completed, Sessions: &control.SessionList{Sessions: []control.SessionEntry{
			{Session: "chat-1", Title: "this one", Open: &open},
			{Session: "chat-2", Title: "an older one", Open: &open},
			{Session: "chat-3", Title: "ignored", OwnName: "my notes", Open: &open, Own: true},
			{Session: "chat-4", Title: "only the provider has it"},
		}}}, nil
	default:
		h.settled, h.in = append(h.settled, op), append(h.in, session)
		return control.SessionReply{State: control.Completed}, nil
	}
}

func messagesWorkspace(t *testing.T) (*Workspace, *messagesHost) {
	t.Helper()
	w, _ := realControlWorkspace(t, "SESSION-messages", false)
	h := &messagesHost{waiting: map[string][]control.QueuedMessage{
		"chat-1": {{ID: "here", Revision: 3, State: "intent", Text: "first words"}, {ID: "gone", State: "completed", Text: "answered"}},
		"chat-2": {{ID: "older", Revision: 5, State: "uncertain", Text: "second words"}},
		"chat-3": {{ID: "own", Revision: 7, State: "refused", Text: "third words"}},
		"chat-4": {{ID: "never", State: "intent"}},
	}}
	w.executionClient = h
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	t.Cleanup(func() {
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
	})
	return w, h
}

// What is not settled is listed for every conversation of the project: first
// the open one, then the others by name.
func TestOpenMessagesOfAllConversations(t *testing.T) {
	w, h := messagesWorkspace(t)
	open, err := w.openMessages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range open {
		got = append(got, string(m.ID)+"|"+m.conversation+"|"+m.elsewhere+"|"+m.what())
	}
	if want := []string{"here|chat-1||waits", "older|chat-2|an older one|may not have arrived", "own|chat-3|my notes|was refused"}; !slices.Equal(got, want) {
		t.Fatalf("listed %q", got)
	}
	// A part that cannot be read is said, and the rest stays in the list.
	for _, tc := range []struct {
		name   string
		damage func()
		lines  int
	}{
		{"another conversation", func() { h.unreadable = map[string]bool{"chat-2": true} }, 3},
		{"the list of conversations", func() { h.unreadable, h.noList = nil, true }, 3},
	} {
		tc.damage()
		lines := w.waitingLines(t.Context())
		if all := strings.Join(lines, "\n"); len(lines) != tc.lines || !strings.Contains(all, "first words") || !strings.Contains(all, "Not everything could be read") {
			t.Errorf("%s: %q", tc.name, lines)
		}
	}
}

// The owner's word about a message goes to its own conversation. Only one that
// may have arrived counts as arrived; any other is taken back.
func TestResolvingAMessageOfAnyConversation(t *testing.T) {
	w, h := messagesWorkspace(t)
	for _, tc := range []struct {
		id, in string
		op     control.SessionOperation
	}{
		{"here", "chat-1", control.RemoveQueued{Message: "here", Revision: 3}},
		{"older", "chat-2", control.MessageArrived{Message: "older"}},
		{"own", "chat-3", control.RemoveQueued{Message: "own", Revision: 7}},
	} {
		h.settled, h.in = nil, nil
		found, err := w.resolveWaiting(t.Context(), tc.id)
		if !found || err != nil || len(h.settled) != 1 || h.settled[0] != tc.op || h.in[0] != tc.in {
			t.Errorf("%s: found %v, %v, did %+v in %q", tc.id, found, err, h.settled, h.in)
		}
	}
	h.settled = nil
	if found, err := w.resolveWaiting(t.Context(), "gone"); found || err != nil || len(h.settled) != 0 {
		t.Errorf("a settled message: found %v, %v, did %+v", found, err, h.settled)
	}
}

// A window tells about messages that an earlier one left. What another window
// sends in the meantime, or saves only now, is not one of them.
func TestLeftoverMessagesAreToldOnce(t *testing.T) {
	for _, tc := range []struct {
		name            string
		before          int
		sent, savedLate int
		want            string
	}{
		{"nothing", 0, 0, 1, ""},
		{"another window sends it", 1, 1, 0, ""},
		{"one stays", 2, 1, 1, "1 earlier message of yours is not confirmed as sent."},
		{"two stay", 2, 0, 0, "2 earlier messages of yours are not confirmed as sent."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := quitTestWorkspace(t)
			w.workDir = t.TempDir()
			save := func(n int) (paths []string) {
				for range n {
					path, err := savePasteIntent(w.workDir, chattransport.NewTurn("some words"))
					if err != nil {
						t.Fatal(err)
					}
					paths = append(paths, path)
				}
				return paths
			}
			left := save(tc.before)
			synctest.Test(t, func(t *testing.T) {
				go w.noteLeftoverMessages(t.Context())
				time.Sleep(leftoverWait - time.Second)
				if got := quitAnswer(w); got != "" {
					t.Errorf("told before the other window had its time: %q", got)
				}
				removeFiles(t, left[:tc.sent])
				save(tc.savedLate)
				time.Sleep(2 * time.Second)
				synctest.Wait()
			})
			if got := quitAnswer(w); tc.want == "" && got != "" || !strings.HasPrefix(got, tc.want) {
				t.Fatalf("told %q", got)
			}
		})
	}
}

func removeFiles(t *testing.T, paths []string) {
	t.Helper()
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
	}
}
