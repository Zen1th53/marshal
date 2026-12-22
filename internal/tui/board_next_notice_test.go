//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const runClosedNoticeWant = "[Marshal] The run closed: 3 of 4 tasks verified and merged to main. Tell the person briefly what was delivered and ask what is next; start nothing until they answer."

// noticePanel is a published panel for a run with three of four tasks merged
// to main, in state.
func noticePanel(state marshal.RunState) *MarshalPanel {
	p := closedPanel("RUN-1", state, 3, 4)
	p.run.TargetRef = "refs/heads/main"
	return p
}

// withDrawnChat opens a running Marshal chat on a fake provider.
func withDrawnChat(t *testing.T, w *Workspace) *fakeChatTransport {
	t.Helper()
	tr := newFakeChatTransport()
	w.attachNativeChat(tr, w.providerRoot(), nil, nil, nil, nil, "", false, "codex")
	t.Cleanup(w.stopNativeChat)
	return tr
}

// runtimeNotices is the run-closed notices sent so far, and whether each is
// labelled as from the runtime.
func runtimeNotices(w *Workspace) (texts []string, runtime []bool) {
	for _, e := range w.sayEchoList() {
		if strings.HasPrefix(e.Text, "[Marshal] The run closed") {
			texts = append(texts, e.Text)
			runtime = append(runtime, e.Runtime)
		}
	}
	return texts, runtime
}

// publishPanel runs the real publish path for the watched run, which calls
// noteRunClosed under the session lock.
func publishPanel(w *Workspace, m *marshalSession, p *MarshalPanel) {
	w.marshalPublish(m, p.RunID, p)
}

// The automatic close after verify (Verifying → Closed) and a close the
// person triggered (the run waits for them, then closes) each send the
// Marshal chat exactly one runtime notice with plain counts and the target
// branch; a re-publish of the closed run sends nothing more.
func TestRunClosedNoticeSentOnceOnClose(t *testing.T) {
	for _, tc := range []struct {
		name string
		prev marshal.RunState
	}{{"auto", marshal.Verifying}, {"manual", marshal.AwaitingUser}} {
		t.Run(tc.name, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			defer w.Close()
			withDrawnChat(t, w)
			m := &marshalSession{runID: "RUN-1"}
			publishPanel(w, m, noticePanel(tc.prev))
			publishPanel(w, m, noticePanel(marshal.Closed))
			chatWaitFor(t, "the run-closed notice", func() bool { n, _ := runtimeNotices(w); return len(n) == 1 })
			publishPanel(w, m, noticePanel(marshal.Closed))
			w.clearNext()
			w.noteRunClosed(noticePanel(tc.prev), noticePanel(marshal.Closed))
			time.Sleep(50 * time.Millisecond)
			texts, runtime := runtimeNotices(w)
			if len(texts) != 1 {
				t.Fatalf("notices sent: %q", texts)
			}
			if texts[0] != runClosedNoticeWant {
				t.Fatalf("notice text:\n got %q\nwant %q", texts[0], runClosedNoticeWant)
			}
			if !runtime[0] {
				t.Fatal("the notice is labelled as the owner's message")
			}
			if strings.Contains(texts[0], "RUN-1") {
				t.Fatal("the notice names the run id")
			}
		})
	}
}

// A run that stops (a delivery problem leaves it waiting for the person, or
// its execution ended with an error) sends no run-closed notice.
func TestRunClosedNoticeNotSentOnStoppedRun(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	withDrawnChat(t, w)
	m := &marshalSession{runID: "RUN-1"}
	publishPanel(w, m, noticePanel(marshal.Verifying))
	stopped := noticePanel(marshal.AwaitingUser)
	stopped.Stopped = true
	publishPanel(w, m, stopped)
	closedStopped := noticePanel(marshal.Closed)
	closedStopped.Stopped = true
	w.noteRunClosed(noticePanel(marshal.Verifying), closedStopped)
	time.Sleep(50 * time.Millisecond)
	if texts, _ := runtimeNotices(w); len(texts) != 0 {
		t.Fatalf("a stopped run sent the notice: %q", texts)
	}
}

// With no Marshal chat open nothing is sent; the what-next card still opens.
func TestRunClosedNoticeNotSentWithoutChat(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	m := &marshalSession{runID: "RUN-1"}
	publishPanel(w, m, noticePanel(marshal.Verifying))
	publishPanel(w, m, noticePanel(marshal.Closed))
	time.Sleep(50 * time.Millisecond)
	if len(w.sayEchoList()) != 0 {
		t.Fatalf("sent with no chat open: %+v", w.sayEchoList())
	}
	if w.currentNext() == nil {
		t.Fatal("the what-next card did not open")
	}
}

// In the docked native chat the notice reaches the provider once and the
// chat shows it as a runtime note, never as the owner's words.
func TestRunClosedNoticeNativeChatIsRuntimeNote(t *testing.T) {
	w, _, tr := boardWithNativeChat(t)
	w.noteRunClosed(noticePanel(marshal.Verifying), noticePanel(marshal.Closed))
	chatWaitFor(t, "the notice sent to the chat", func() bool {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		return len(tr.sent) == 1
	})
	tr.mu.Lock()
	sent := tr.sent[0]
	tr.mu.Unlock()
	if sent != runClosedNoticeWant {
		t.Fatalf("sent %q", sent)
	}
	// docs/board-and-keys.md: notices Marshal writes to the Marshal are
	// not chat messages; each is one Activity line ("Told the Marshal: …")
	// while the Marshal still receives the full text (sent above).
	w.chat.mu.Lock()
	entries := w.chat.view.Entries()
	w.chat.mu.Unlock()
	for _, e := range entries {
		if strings.Contains(e.Text, "The run closed:") {
			t.Fatalf("the notice shows in the chat as %q: %q", e.Role, e.Text)
		}
	}
	var found bool
	for _, n := range w.noteList() {
		if strings.HasPrefix(n.Text, "Told the Marshal: The run closed: 3 of 4 tasks verified and merged to main.") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the notice is not one Activity line: %+v", w.noteList())
	}
}

// Without a target branch the notice still states plain counts.
func TestRunClosedNoticeWithoutTarget(t *testing.T) {
	got := runClosedNoticeFor(2, 2, "", false)
	if !strings.HasPrefix(got, "[Marshal] The run closed: 2 of 2 tasks verified and merged. Tell the person") {
		t.Fatalf("notice %q", got)
	}
}
