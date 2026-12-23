package app

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// roomHost is a host with a small journal and what it told the owner.
type roomHost struct {
	*servedHost
	t    *testing.T
	mu   sync.Mutex
	told []string
}

func newRoomHost(t *testing.T) *roomHost {
	t.Helper()
	hostTestHome(t)
	hostJournalBytes = 4 << 20
	t.Cleanup(func() { hostJournalBytes = 0 })
	h := &roomHost{servedHost: serveTestHost(t, diffTestRepo(t)), t: t}
	h.runtime.SetActivitySink(func(line string) { h.mu.Lock(); defer h.mu.Unlock(); h.told = append(h.told, line) })
	return h
}

func (h *roomHost) lines(with string) (n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, line := range h.told {
		if strings.Contains(line, with) {
			n++
		}
	}
	return n
}

// over is a conversation that was answered once, has so many bytes and is closed.
func (h *roomHost) over(id string, bytes int, more ...hostlog.Entry) {
	h.t.Helper()
	h.overAfter(id, "text of "+id, bytes, more...)
}

func (h *roomHost) overAfter(id, text string, bytes int, more ...hostlog.Entry) {
	h.t.Helper()
	chat := startHostChat(h.t, h.servedHost, id, chattransport.Capabilities{Resume: true})
	if _, err := chat.Send(h.t.Context(), HostMessage{ID: id + "-1", Text: text}); err != nil {
		h.t.Fatal(err)
	}
	chat.received(id + "-1")
	chat.driver.Finish()
	chat.idle()
	for range bytes / 100_000 {
		more = append(more, hostlog.Entry{Kind: "filler", Payload: make(hostlog.Payload, 100_000)})
	}
	for _, entry := range more {
		if _, err := chat.journal.Append(h.t.Context(), id, entry); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := h.Sessions().CloseSession(id); err != nil {
		h.t.Fatal(err)
	}
}

func (h *roomHost) wasCut(id string) bool {
	h.t.Helper()
	page, err := h.Sessions().feed(h.t.Context(), id, control.ReadJournal{})
	if err != nil {
		h.t.Fatal(err)
	}
	return page.CutThrough > 0
}

func (h *roomHost) used() float64 {
	h.t.Helper()
	used, limit, err := h.Sessions().journal.Room(h.t.Context())
	if err != nil {
		h.t.Fatal(err)
	}
	return float64(used) / float64(limit)
}

// Several old conversations give up their text in one go, oldest first, and no
// more of them than needed. The owner reads it in one line.
func TestOldConversationsMakeRoomUntilThereIsEnough(t *testing.T) {
	h := newRoomHost(t)
	var ids []string
	for i := 0; h.freshUse(ids) < hostRoomStart; i++ {
		id := fmt.Sprintf("talk-%02d", i)
		h.over(id, 200_000)
		ids = append(ids, id)
	}
	h.Sessions().tryMakeRoom(t.Context())
	cut := 0
	for i, id := range ids {
		if !h.wasCut(id) {
			break
		}
		cut = i + 1
	}
	for _, id := range ids[cut:] {
		if h.wasCut(id) {
			t.Errorf("%s was cut before an older one", id)
		}
	}
	if left := h.used(); cut < 2 || left >= hostRoomStop || left < hostRoomStop-0.08 {
		t.Errorf("%d of %d conversations were cut, %.2f of the journal is used", cut, len(ids), left)
	}
	if h.lines("removed the saved text") != 1 || h.lines(fmt.Sprintf("%d old conversations", cut)) != 1 {
		t.Errorf("the owner was told %q", h.told)
	}
}

func (h *roomHost) freshUse(ids []string) float64 {
	if len(ids) == 0 {
		return 0
	}
	return h.used()
}

// While nothing is being opened, the newest conversation keeps its text, however
// little room is left.
func TestNewestConversationKeepsItsText(t *testing.T) {
	h := newRoomHost(t)
	h.over("older", 200_000)
	h.over("newest", 3_500_000)
	h.Sessions().tryMakeRoom(t.Context())
	if !h.wasCut("older") || h.wasCut("newest") {
		t.Fatalf("cut: older %v, newest %v", h.wasCut("older"), h.wasCut("newest"))
	}
}

// A conversation that cannot be read is not removed. The owner reads it once, and
// a new conversation opens all the same.
func TestFailedCutIsToldAndHoldsNothingUp(t *testing.T) {
	h := newRoomHost(t)
	// The title is looked for in every turn, because the first message has none.
	h.overAfter("damaged", "[Marshal] a note", 200_000, hostlog.Entry{Kind: transcriptTurnKind, Payload: hostlog.Payload("{")})
	h.over("newest", 3_400_000)
	h.mu.Lock()
	h.told = nil
	h.mu.Unlock()
	h.Sessions().tryMakeRoom(t.Context())
	if n := h.lines("Marshal could not make room"); n != 1 || h.wasCut("newest") {
		t.Fatalf("told %d times: %q", n, h.told)
	}
	chat := startHostChat(t, h.servedHost, "fresh", chattransport.Capabilities{Resume: true})
	chat.say("fresh-1")
	chat.received("fresh-1")
}
