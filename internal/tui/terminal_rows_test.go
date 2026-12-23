//go:build linux

package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// Home and End move in a long answer or a worker's output and leave it open.
func TestHomeAndEndScrollTheOpenAnswer(t *testing.T) {
	w := emptyBoardWorkspace(t)
	w.homeBoard = true
	w.setOutput(strings.Repeat("a line of output\n", 80), false)
	w.boardUI.answerMax = 40 // as the drawn frame leaves it
	for _, step := range []struct {
		key  KeyType
		want int
	}{{KeyEnd, 40}, {KeyHome, 0}, {KeyEnd, 40}} {
		if !w.handleBoardAnswerKey(KeyEvent{Type: step.key}) || w.boardUI.answerScroll != step.want || w.boardAnswerText() == "" {
			t.Fatalf("key %v: at %d, want %d, open=%v", step.key, w.boardUI.answerScroll, step.want, w.boardAnswerText() != "")
		}
	}
}

// A worker that outlived its Marshal is known only by its signs of life. Why it
// waits is read from the output of its run and task.
func TestWorkerOfAnEarlierMarshalShowsWhyItWaits(t *testing.T) {
	now := time.Now()
	w, _, _ := governedWorkspace(t, marshal.Dispatched, func() []app.WorkerBeat {
		return []app.WorkerBeat{{RunID: "R-80", TaskID: "browser-fixes", Worker: "codex", Started: now, Beat: now}}
	})
	w.workDir = t.TempDir()
	name := sha256.Sum256([]byte("R-80\x00browser-fixes"))
	dir := statepath.Path(w.workDir, "attempts", hex.EncodeToString(name[:]), fmt.Sprintf("1-%d-codex", now.UnixMilli()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stdout.0"), []byte(`{"type":"error","message":"Reconnecting... 2/5"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workers := w.boardWorkers("R-80")
	if len(workers) != 1 || workers[0].Wait != "codex is reconnecting (2/5)" {
		t.Errorf("the Board has %+v", workers)
	}
}

// A message can stand in the host and still in this window's own outbox, when
// the window ended between the two writes. It is listed once.
func TestMessageKeptTwiceIsListedOnce(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-kept-twice", false)
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := hostedFake(t, w)
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	if receipt := w.sendMarshalChat(t.Context(), w.chatNow(), chattransport.NewTurn("a notice")); receipt.State != app.ChatAccepted {
		t.Fatal(receipt.Err)
	}
	chatWaitFor(t, "the running turn", func() bool { return len(fake.sentTurns()) == 1 && w.marshalAnswering(w.chatNow()) })
	w.sayToMarshal(t.Context(), "merge order-1")
	var waiting []openMessage
	chatWaitFor(t, "the message in the host", func() bool {
		waiting, _ = w.openMessages(t.Context())
		return len(waiting) == 1 && len(w.handedSaid()) == 1
	})
	only := chattransport.NewTurn("only in the window")
	for _, turn := range []chattransport.Turn{{ID: string(waiting[0].ID), Text: "merge order-1"}, only} {
		if _, err := savePasteIntent(w.providerRoot(), turn); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := w.handleViewChat(t.Context(), []string{"pending"})
	if err != nil || strings.Count(listed, "merge order-1") != 1 || strings.Count(listed, only.Text) != 1 {
		t.Errorf("%v, listed:\n%s", err, listed)
	}
}

// closingHost is a host in which the conversation was closed by another window.
type closingHost struct {
	journalClient
	open bool
}

func (h *closingHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	switch c.Operation.(type) {
	case control.ReadJournal:
		return control.SessionReply{}, model.ErrNotFound
	case control.ReadFacts:
		if h.open {
			return control.SessionReply{Facts: &control.SessionFacts{}}, nil
		}
		return control.SessionReply{}, model.ErrUnavailable
	case control.ListPermissions:
		return control.SessionReply{Permissions: &control.PermissionList{}}, nil
	case control.ListSessions:
		return control.SessionReply{Sessions: &control.SessionList{Sessions: []control.SessionEntry{{Session: "own", Open: &h.open}}}}, nil
	}
	return control.SessionReply{}, model.ErrUnavailable
}

// The owner ends a conversation of their own in one window. The other window
// closes it too, but not over words that are not sent yet.
func TestConversationClosedElsewhereClosesHere(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "closed-elsewhere")
	h := &closingHost{open: true}
	closed := false
	s := &handSession{w: w, id: "own", name: "Claude", client: h, cancel: func() { closed = true }}
	w.hand.open, w.hand.shown = s, true
	s.refresh(t.Context())
	if w.handShown() != s {
		t.Fatal("an open conversation was closed")
	}
	h.open = false
	s.mu.Lock()
	s.view.SetDraft("half a thought", 0)
	s.mu.Unlock()
	s.refresh(t.Context())
	if w.handShown() != s || closed {
		t.Fatal("the draft was taken away")
	}
	s.mu.Lock()
	s.view.SetDraft("", 0)
	s.mu.Unlock()
	s.refresh(t.Context())
	if w.handShown() != nil || !closed {
		t.Error("the closed conversation is still shown")
	}
}
