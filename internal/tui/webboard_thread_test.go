//go:build linux

package tui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webThreadPage is a browser tab on the workspace's real Web Board.
type webThreadPage struct {
	t             *testing.T
	base, session string
}

func openWebThreadPage(t *testing.T, w *Workspace) webThreadPage {
	t.Helper()
	server, err := w.webBoardServer()
	if err != nil {
		t.Fatal(err)
	}
	link, err := server.Link()
	if err != nil {
		t.Fatal(err)
	}
	return openWebLink(t, link)
}

// openWebLink opens the page of a Board that may run in another process.
func openWebLink(t *testing.T, link string) webThreadPage {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	p := webThreadPage{t: t, base: "http://" + u.Host}
	q, _ := http.NewRequest(http.MethodPost, p.base+"/api/session", nil)
	q.Header.Set("Origin", p.base)
	q.Header.Set("Authorization", "Bearer "+u.Query().Get("t"))
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var s struct{ Session string }
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil || s.Session == "" {
		t.Fatalf("session: %d %v", r.StatusCode, err)
	}
	p.session = s.Session
	return p
}

// connect opens a new event stream and returns its first frame, as a page
// does when it reconnects.
func (p webThreadPage) connect() (json.RawMessage, *webboard.Thread) {
	p.t.Helper()
	q, _ := http.NewRequestWithContext(p.t.Context(), http.MethodGet, p.base+"/api/events", nil)
	q.Header.Set("Authorization", "Bearer "+p.session)
	client := http.Client{Timeout: 20 * time.Second}
	r, err := client.Do(q)
	if err != nil {
		p.t.Fatal(err)
	}
	defer r.Body.Close()
	lines := bufio.NewReader(r.Body)
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			p.t.Fatalf("stream: %d %v", r.StatusCode, err)
		}
		if body, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
			var f webboard.Frame
			if err := json.Unmarshal(body, &f); err != nil {
				p.t.Fatal(err)
			}
			return bytes.TrimSpace(body), f.Thread
		}
	}
}

func (p webThreadPage) wait(what string, cond func(*webboard.Thread) bool) json.RawMessage {
	p.t.Helper()
	var body json.RawMessage
	chatWaitFor(p.t, what, func() bool {
		var thread *webboard.Thread
		body, thread = p.connect()
		return cond(thread)
	})
	return body
}

// A message sent from the page and the provider's reply reach the page's
// conversation through the running server: no chat, an open chat, a
// streaming reply, its end, and a reconnect that repeats the same rows.
func TestWebThreadShowsTheRealChat(t *testing.T) {
	w, runtime := receiptTestWorkspace(t, "web-thread")
	t.Cleanup(w.Close)
	seedMarshalRunForReceiptTest(t, w, "work", marshal.Run{State: marshal.Dispatching, PlanID: "plan-1", PlanVersion: 1,
		Tasks: []marshal.Task{{PlanTaskID: "one", Title: "One", Worker: "codex", State: marshal.Queued}}})
	w.mu.Lock()
	w.state.KnownSecrets = []string{"hidden-value-4821"}
	w.mu.Unlock()
	page := openWebThreadPage(t, w)
	none, thread := page.connect()
	if thread != nil {
		t.Fatalf("a conversation without a chat: %+v", thread)
	}

	fake := newFakeChatTransport()
	d := consoleThreadAttach(t, w, runtime.ProjectRoot(), fake)
	t.Cleanup(w.stopNativeChat)
	empty := page.wait("the open chat", func(th *webboard.Thread) bool { return th != nil && th.Available && len(th.Turns) == 0 })

	send := runTestAction(t, w, mustRunCapability(t, w, "run/chat.send"), "f0112233445566778899aabbccddeeff", webboard.SettingPayload{Text: "hello from the page"})
	if r := w.webWorkCommand(send); r.Status != "done" {
		t.Fatalf("send: %+v", r)
	}
	chatWaitFor(t, "the turn", func() bool { return len(consoleThreadTurns(w)) == 1 })
	turn := consoleThreadTurns(w)[0]
	fake.events <- chattransport.Event{Kind: chattransport.EventTextDelta, TurnID: turn, MessageID: "native-message", Text: "Looking at"}
	streaming := page.wait("the streaming reply", func(th *webboard.Thread) bool {
		return th != nil && len(th.Turns) == 1 && len(th.Turns[0].Blocks) == 1 && th.Turns[0].Blocks[0].Text == "Looking at"
	})

	board := page.base + "/?t=" + strings.Repeat("Ab3_", 10) + "xyz"
	fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: turn, MessageID: "native-message",
		Text: "Looking at it now. Board " + board + " and key hidden-value-4821 stay private."}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: turn, SessionID: "native-session"}
	done := page.wait("the finished reply", func(th *webboard.Thread) bool {
		return th != nil && len(th.Turns) == 1 && th.Turns[0].State == "complete"
	})
	again, second := page.connect()
	var f webboard.Frame
	if err := json.Unmarshal(done, &f); err != nil {
		t.Fatal(err)
	}
	a, b := f.Thread.Turns[0], second.Turns[0]
	if len(second.Turns) != 1 || a.ID != b.ID || len(b.Blocks) != 1 || a.Blocks[0] != b.Blocks[0] ||
		b.Prompt != "hello from the page" || !strings.HasPrefix(b.Blocks[0].Text, "Looking at it now.") || !strings.HasSuffix(b.Blocks[0].Text, "stay private.") {
		t.Fatalf("reconnect changed the rows:\n%+v\n%+v", a, b)
	}
	text, _ := json.Marshal(second)
	for _, leak := range []string{"hidden-value-4821", "Ab3_Ab3_", turn, "native-"} {
		if bytes.Contains(text, []byte(leak)) {
			t.Fatalf("the conversation shows %q:\n%s", leak, text)
		}
	}

	t.Run("page", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node is needed for page interaction checks")
		}
		frames, err := json.Marshal([]json.RawMessage{none, empty, streaming, done, again})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(node, "testdata/console-thread-source.cjs")
		cmd.Dir = filepath.Join("..", "webboard")
		cmd.Stdin = bytes.NewReader(frames)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("page conversation: %v\n%s", err, out)
		}
	})

	// A new chat starts its own rows: none of them is taken for an old one.
	w.stopNativeChat()
	_ = d.Close()
	page.wait("the closed chat", func(th *webboard.Thread) bool { return th == nil })
	next := newFakeChatTransport()
	consoleThreadAttach(t, w, runtime.ProjectRoot(), next)
	if w.sayToMarshal(t.Context(), "hello from the page") == 0 {
		t.Fatal("the second chat took no message")
	}
	page.wait("the second chat", func(th *webboard.Thread) bool {
		return th != nil && len(th.Turns) == 1 && th.Turns[0].Prompt == "hello from the page" && th.Turns[0].ID != a.ID
	})
}

// A message sent while a reply runs waits, on the Home page's box and on the
// chat's own action: both say so, and it goes in when the reply is done.
func TestWebMessageDuringAReplyWaitsAndSaysSo(t *testing.T) {
	w, runtime := receiptTestWorkspace(t, "web-busy")
	t.Cleanup(w.Close)
	seedMarshalRunForReceiptTest(t, w, "work", marshal.Run{State: marshal.Dispatching, PlanID: "plan-1", PlanVersion: 1,
		Tasks: []marshal.Task{{PlanTaskID: "one", Title: "One", Worker: "codex", State: marshal.Queued}}})
	tr := newFakeChatTransport()
	consoleThreadAttach(t, w, runtime.ProjectRoot(), tr)
	t.Cleanup(w.stopNativeChat)
	first := runTestAction(t, w, mustRunCapability(t, w, "run/chat.send"), "a0112233445566778899aabbccddeeff", webboard.SettingPayload{Text: "first"})
	if r := w.webWorkCommand(first); r.Status != "done" {
		t.Fatalf("first: %+v", r)
	}
	chatWaitFor(t, "the turn", func() bool { return len(consoleThreadTurns(w)) == 1 })

	const want = "Queued: the Marshal gets it when the current answer ends; Activity shows when it is in."
	again := runTestAction(t, w, mustRunCapability(t, w, "run/chat.send"), "a1112233445566778899aabbccddeeff", webboard.SettingPayload{Text: "second"})
	w.webWorkCommand(again)
	if r := runReceipt(t, w, again); r.Status != "applied" || r.Code != "queued_for_chat" || r.Result != want {
		t.Fatalf("chat action: %+v", r)
	}
	if r := w.webDeliverChat("third"); r.Status != "queued" || r.Text != want {
		t.Fatalf("Home box: %+v", r)
	}
	if got := tr.sentTurns(); len(got) != 1 {
		t.Fatalf("a message was sent into the running reply: %q", got)
	}
	for n := 2; n <= 3; n++ {
		endTurn(w, tr)
		chatWaitFor(t, "the next message", func() bool { return len(tr.sentTurns()) == n })
	}
	if got := tr.sentTurns(); !strings.HasSuffix(got[1], "second") || !strings.HasSuffix(got[2], "third") {
		t.Fatalf("order: %q", got)
	}
}

// The Console's message box opens in Manual on these three fields. The Board
// sends them without a run, with a saved goal and after a delivery.
func TestManualWebFrameTakesAnOrderBetweenRuns(t *testing.T) {
	for _, state := range []string{"no run", "saved goal", "delivered"} {
		t.Run(state, func(t *testing.T) {
			w, _ := receiptTestWorkspace(t, "web-manual-order")
			t.Cleanup(w.Close)
			enableManualPlanningForTest(t, w)
			switch state {
			case "saved goal":
				if _, err := w.manualPlanningCommand(t.Context(), "goal", "Document the interface", nil); err != nil {
					t.Fatal(err)
				}
			case "delivered":
				settings := marshal.DefaultSettings()
				settings.WorkMode = marshal.WorkModeManual
				seedMarshalRunForReceiptTest(t, w, "work", marshal.Run{State: marshal.Closed, Settings: settings, PlanID: "plan-1", PlanVersion: 1,
					Tasks: []marshal.Task{{PlanTaskID: "one", Title: "One", Worker: "codex", State: marshal.Merged}}})
			}
			body, _ := openWebThreadPage(t, w).connect()
			var f webboard.Frame
			if err := json.Unmarshal(body, &f); err != nil {
				t.Fatal(err)
			}
			if f.Console == nil || f.Console.Mode != "manual" || f.Act == nil || f.Act.Tokens["say"] == "" ||
				f.SettingsActions == nil || f.SettingsActions.ProjectID == "" {
				t.Fatalf("console %+v, settings %t, act %t", f.Console, f.SettingsActions != nil, f.Act != nil)
			}
			for _, c := range f.SettingsActions.Capabilities {
				if c.Op == "run/chat.send" {
					t.Fatalf("a chat capability without an open run: %+v", c)
				}
			}
		})
	}
}
