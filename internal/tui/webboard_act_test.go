package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webPausedWorkspace is a run paused on one task by pause; the stop
// commands its keys run are recorded instead of run.
func webPausedWorkspace(t *testing.T, pause marshal.Pause) (*Workspace, *[]string) {
	t.Helper()
	return pausedWebBoard(t, NewWorkspace(nil, "project", "session"), pause)
}

func pausedWebBoard(t *testing.T, w *Workspace, pause marshal.Pause) (*Workspace, *[]string) {
	t.Helper()
	orig := boardStopHandle
	t.Cleanup(func() { boardStopHandle = orig })
	var ran []string
	boardStopHandle = func(_ *Workspace, _ context.Context, cmd string) (string, error) {
		ran = append(ran, cmd)
		return "ok", nil
	}
	w.screen = NewScreen(nil)
	t.Cleanup(w.Close)
	t.Cleanup(func() { v2Cards.Delete(w) })
	run := marshal.Run{
		State: marshal.AwaitingUser, PlanID: "PLAN-1", Settings: marshal.Settings{ReworkLimit: 2}, Pause: &pause,
		Tasks: []marshal.Task{{PlanTaskID: "T03", Title: "sub-view links", Worker: "codex", State: marshal.Escalated, Branch: "marshal/T03"}},
	}
	w.setMarshalPanel(newMarshalPanel("R-9", "codex", run, "paused"))
	return w, &ran
}

var leasePause = marshal.Pause{Reason: "codex failed 4 times in a row", Detail: "infra retry: task time ran out", Code: marshal.CodeInfraRetry, Action: marshal.PauseRetryTask, TaskID: "T03"}

// webCard is the card id and frame the page would see now.
func webCard(t *testing.T, w *Workspace) webboard.Frame {
	t.Helper()
	// The card settles once its background reads (the architecture's
	// sketch) land: the frame is taken when two reads agree.
	f := webboard.FromBoard(w.webBoardFrame())
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		time.Sleep(150 * time.Millisecond)
		next := webboard.FromBoard(w.webBoardFrame())
		if webboard.CardID(next) == webboard.CardID(f) {
			break
		}
		f = next
	}
	if f.Paused == nil && f.Decision == nil {
		t.Fatalf("no card on screen: %q", f.Screen)
	}
	return f
}

func webNoteHas(w *Workspace, text string) bool {
	for _, n := range w.noteList() {
		if strings.Contains(n.Text, text) {
			return true
		}
	}
	return false
}

// The paused card's main button from the web runs exactly what Enter runs
// in the terminal: the retry in a fresh session, then the resume.
func TestWebActPausedEnterIsTheKey(t *testing.T) {
	w, ran := webPausedWorkspace(t, leasePause)
	f := webCard(t, w)
	// v0.9.5 ("Continue works on the paused card"): the card's key is y.
	if f.Paused.Actions[0].Key != "y" || !strings.HasPrefix(f.Paused.Actions[0].Label, "retry T03") {
		t.Fatalf("actions %+v", f.Paused.Actions)
	}
	res := w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(f), Key: "y"}))
	if res.Status != "done" {
		t.Fatalf("result %+v", res)
	}
	want := []string{"/marshal retry T03 fresh-session", "continue"}
	if !slices.Equal(*ran, want) {
		t.Fatalf("web ran %q, want %q", *ran, want)
	}

	// The terminal key on a fresh, identical workspace runs the same.
	w2, ran2 := webPausedWorkspace(t, leasePause)
	if !w2.handleV2CardKey(KeyEvent{Type: KeyEnter}) || !slices.Equal(*ran2, *ran) {
		t.Fatalf("key ran %q, web ran %q", *ran2, *ran)
	}
	if !webNoteHas(w, "From the web: retry T03") {
		t.Fatalf("no web Activity line: %+v", w.noteList())
	}
}

// Normal recovery cards expose recovery actions. Stop lives in the toolbar.
// The frame carries the terminal card's keys, x included; the page draws no
// Stop on a card that is not a safety stop (app.js cardButtons, checked by
// testdata/decisions.cjs "the paused card still carries a second Stop"), and
// the server refuses that key and points to the toolbar's one Stop (v0.9.2).
func TestWebActDoesNotOfferStopOnRecoveryCard(t *testing.T) {
	w, ran := webPausedWorkspace(t, leasePause)
	frame := webCard(t, w)
	if frame.Paused == nil {
		t.Fatal("no recovery card")
	}
	if frame.Paused.Kind == pauseSafety {
		t.Fatalf("a lease pause became a safety stop: %+v", frame.Paused)
	}
	result := w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{
		Kind: "key", Card: webboard.CardID(frame), Key: "x", Confirmed: true,
	}))
	if result.Status != "refused" || result.Text != "Use Stop in the toolbar." || len(*ran) != 0 {
		t.Fatalf("stop from recovery card: %+v ran %q", result, *ran)
	}
	if webNoteHas(w, "From the web") {
		t.Fatalf("a refused card Stop wrote Activity: %+v", w.noteList())
	}
}

// d answers with the raw error, the text the terminal shows.
func TestWebActRawError(t *testing.T) {
	w, _ := webPausedWorkspace(t, leasePause)
	res := w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(webCard(t, w)), Key: "d"}))
	if res.Status != "done" || res.Text != "Raw error: infra retry: task time ran out" {
		t.Fatalf("d: %+v", res)
	}
}

// An action for another card, a key the card does not show, or quit is
// refused and runs nothing.
func TestWebActRefusals(t *testing.T) {
	w, ran := webPausedWorkspace(t, leasePause)
	card := webboard.CardID(webCard(t, w))
	for _, c := range []struct {
		name string
		a    webboard.Action
		want string
	}{
		{"stale card", namedTestAction(w, webboard.Action{Kind: "key", Card: "paused:000", Key: "⏎"}), "stale"},
		{"key not shown", namedTestAction(w, webboard.Action{Kind: "key", Card: card, Key: "r"}), "refused"},
		{"esc not on a paused card", namedTestAction(w, webboard.Action{Kind: "key", Card: card, Key: "esc"}), "refused"},
		{"typed text with nothing asking", namedTestAction(w, webboard.Action{Kind: "key", Card: card, Key: "⏎", Text: "R-9"}), "refused"},
		{"unknown kind", webboard.Action{Kind: "command", Card: card, Text: "/marshal stop"}, "refused"},
	} {
		if res := w.webBoardAct(t.Context(), c.a); res.Status != c.want {
			t.Errorf("%s: %+v", c.name, res)
		}
	}
	if len(*ran) != 0 {
		t.Fatalf("a refused action ran %q", *ran)
	}
}

// With no Marshal chat open a message is refused and nothing goes into the
// terminal's composer.
func TestWebSayWithoutChat(t *testing.T) {
	w, _ := webPausedWorkspace(t, leasePause)
	res := w.webBoardAct(t.Context(), webboard.Action{Kind: "say", Card: webboard.CardID(webCard(t, w)), Text: "/marshal stop"})
	if res.Status != "refused" || !strings.Contains(res.Text, "No Marshal chat is open") {
		t.Fatalf("say: %+v", res)
	}
	if w.composing() || w.composer.Text() != "" {
		t.Fatal("the web message landed in the terminal's composer")
	}
}

// The page's action goes through the input loop when there is one; a
// command the key starts off the loop (the retry and the resume) is waited
// for, so "done" means it ran. An action the loop never reached is not run
// later.
func TestWebActRunsOnTheInputLoop(t *testing.T) {
	w, ran := webPausedWorkspace(t, leasePause)
	card := webboard.CardID(webCard(t, w))
	w.uiEvents = make(chan func(), 4)
	stop := make(chan struct{})
	loop := make(chan struct{})
	go func() {
		defer close(loop)
		for {
			select {
			case fn := <-w.uiEvents:
				fn()
			case <-stop:
				return
			}
		}
	}()
	res := w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: card, Key: "⏎"}))
	if res.Status != "done" || res.Text != "ok" || w.commandBusy.Load() {
		t.Fatalf("loop: %+v busy=%v", res, w.commandBusy.Load())
	}
	if want := []string{"/marshal retry T03 fresh-session", "continue"}; !slices.Equal(*ran, want) {
		t.Fatalf("ran %q, want %q", *ran, want)
	}
	close(stop)
	<-loop

	orig := webActWait
	t.Cleanup(func() { webActWait = orig })
	webActWait = 0
	*ran = nil
	res = w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: card, Key: "⏎"}))
	if res.Status != "refused" {
		t.Fatalf("busy loop: %+v", res)
	}
	for len(w.uiEvents) > 0 {
		(<-w.uiEvents)()
	}
	if len(*ran) != 0 {
		t.Fatalf("a timed-out action ran later: %q", *ran)
	}
}

// A command that fails is "refused" with the Board's own reason, not
// "done", and writes no "From the web" line for a thing that did not happen.
func TestWebActFailedCommandIsRefused(t *testing.T) {
	w, ran := webPausedWorkspace(t, leasePause)
	res := w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(webCard(t, w)), Key: "x", Confirmed: true}))
	if res.Status != "refused" || res.Text != "Use Stop in the toolbar." {
		t.Fatalf("result %+v", res)
	}
	if len(*ran) != 0 {
		t.Fatalf("card x ran %q", *ran)
	}
	if webNoteHas(w, "From the web") {
		t.Fatalf("activity %+v", w.noteList())
	}
}

// fakeChat is a native Marshal chat that records the turns it is sent.
type fakeChat struct {
	chattransport.Transport
	sent   chan string
	events chan chattransport.Event
}

func (c *fakeChat) Send(_ context.Context, t chattransport.Turn) error {
	c.sent <- t.Text
	return nil
}

func (c *fakeChat) Start(context.Context, chattransport.Session) error { return nil }
func (c *fakeChat) Events() <-chan chattransport.Event                 { return c.events }
func (c *fakeChat) Permissions() <-chan chattransport.PermissionAsk    { return nil }
func (c *fakeChat) SessionID() string                                  { return "" }
func (c *fakeChat) Close() error                                       { return nil }

// A message from the web goes the way the Board's s composer sends it: to
// the Marshal chat as the owner's words, never run as a command, even when
// it starts with "/".
func TestWebSayReachesTheMarshalChat(t *testing.T) {
	w, ran := webPausedWorkspace(t, leasePause)
	c := &fakeChat{sent: make(chan string, 1)}
	w.chat.mu.Lock()
	w.chat.tr = c
	w.chat.mu.Unlock()
	t.Cleanup(func() { w.chat.mu.Lock(); w.chat.tr = nil; w.chat.mu.Unlock() })
	res := w.webBoardAct(t.Context(), webboard.Action{Kind: "say", Card: webboard.CardID(webCard(t, w)), Text: "/marshal stop"})
	if res.Status != "sent" {
		t.Fatalf("say: %+v", res)
	}
	select {
	case got := <-c.sent:
		if got != "/marshal stop" {
			t.Fatalf("the chat got %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the message never reached the chat")
	}
	if len(*ran) != 0 {
		t.Fatalf("the message ran as a command: %q", *ran)
	}
	if echo := w.sayEchoList(); len(echo) == 0 || echo[0].Text != "/marshal stop" || echo[0].Runtime {
		t.Fatalf("echo %+v", echo)
	}
	if !webNoteHas(w, "From the web: a message to the Marshal (sent)") {
		t.Fatalf("activity %+v", w.noteList())
	}
}

// webDecideNow sends a typed choice of the card the page sees now. It is in
// this untagged file because the inbox test below, built on every OS, uses it.
func webDecideNow(t *testing.T, w *Workspace, f webboard.Frame, id, value string, edit func(*webboard.Action)) webboard.Result {
	t.Helper()
	a := webboard.Action{Kind: "decide", Card: webboard.CardID(f), Choice: id, Value: value, Revision: f.Decision.Revision}
	if f.Decision.Plan != nil {
		a.Digest = f.Decision.Plan.Digest
	}
	if edit != nil {
		edit(&a)
	}
	return w.webBoardAct(t.Context(), a)
}

// Since v0.9.2 ("One question at a time") an inbox request is a From-you
// card: on the Web its Allow and Deny are the card's own named choices (the
// terminal's ⏎/y and n), so the old "a, then Enter" key is not on the card.
// Esc sets the card aside and leaves the request in the inbox.
func TestWebActInboxAllowIsTwoSteps(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	w.permissions.mu.Lock()
	w.permissions.inbox = []permission.Request{{Kind: "network", Object: "proxy.golang.org", Reason: "go mod download", RunID: "R-1", TaskID: "T03"}}
	w.permissions.mu.Unlock()
	f := webCard(t, w)
	if f.Decision == nil {
		t.Fatalf("no inbox card: %+v", f)
	}
	var allow, deny bool
	for _, c := range f.Decision.Choices {
		allow = allow || c.ID == fromYouChoice && c.Value == "allow" && c.Key == "⏎/y"
		deny = deny || c.ID == fromYouChoice && c.Value == "deny" && c.Key == "n"
	}
	if !allow || !deny {
		t.Fatalf("inbox card choices %+v", f.Decision.Choices)
	}
	res := w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(f), Key: "a"}))
	if res.Status != "refused" || w.inboxView.Confirming() {
		t.Fatalf("a: %+v confirming=%v", res, w.inboxView.Confirming())
	}
	res = w.webBoardAct(t.Context(), namedTestAction(w, webboard.Action{Kind: "key", Card: webboard.CardID(webCard(t, w)), Key: "esc"}))
	if res.Status != "done" || w.inboxView.Confirming() {
		t.Fatalf("esc: %+v confirming=%v", res, w.inboxView.Confirming())
	}
	w.permissions.mu.Lock()
	left := len(w.permissions.inbox)
	w.permissions.mu.Unlock()
	if left != 1 {
		t.Fatalf("setting the card aside changed the inbox: %d requests", left)
	}
	// The card's own Allow is the terminal's ⏎/y: it goes to the same
	// decision, which needs the run's runtime to record it. This workspace
	// has none, so the Web answers what the terminal answers
	// (TestDecisionCardForAnInboxItem) and the request stays pending.
	w2 := emptyBoardWorkspace(t)
	defer w2.Close()
	defer v2Cards.Delete(w2)
	w2.permissions.mu.Lock()
	w2.permissions.inbox = []permission.Request{{Kind: "network", Object: "proxy.golang.org", Reason: "go mod download", RunID: "R-1", TaskID: "T03"}}
	w2.permissions.mu.Unlock()
	f2 := webCard(t, w2)
	if f2.Decision == nil {
		t.Fatalf("no inbox card: %+v", f2)
	}
	if res := webDecideNow(t, w2, f2, fromYouChoice, "allow", nil); res.Status != "refused" || res.Text != errNoRuntime.Error() {
		t.Fatalf("allow: %+v", res)
	}
	w2.permissions.mu.Lock()
	left = len(w2.permissions.inbox)
	w2.permissions.mu.Unlock()
	if left != 1 {
		t.Fatalf("a refused Allow changed the inbox: %d requests", left)
	}
}

// With no card on screen, "Stop all workers" is Ctrl+X: /stop all, run the
// way the key runs it, after the page's second click; never the Marshal.
func TestWebScreenKeysWithoutRuntime(t *testing.T) {
	w, _ := webPausedWorkspace(t, leasePause)
	w.webBoard()
	state, _ := webBoards.Load(w)
	state.(*webBoardState).retry = "T03"
	if keys := w.webScreenKeys(); len(keys) != 0 {
		t.Fatalf("unsupported controls: %+v", keys)
	}
}

// namedTestAction builds the typed request for the button a terminal key names.
func namedTestAction(w *Workspace, a webboard.Action) webboard.Action {
	f := webboard.FromBoard(w.webBoardFrame())
	a.Kind, a.Revision = "decide", webboard.CardID(f)
	if f.Paused != nil {
		a.Choice = webboard.PauseOp(a.Key)
	} else if a.Key == "esc" {
		a.Choice = "card/dismiss"
	} else if f.Decision != nil {
		// A decision is bound to its own revision, whether or not the key
		// names a choice on it: a key the card does not offer is refused,
		// never stale, while the card stays the same.
		a.Revision = f.Decision.Revision
		if f.Decision.Plan != nil {
			a.Digest = f.Decision.Plan.Digest
		}
		for _, c := range f.Decision.Choices {
			if c.Key == a.Key {
				a.Choice, a.Value = c.ID, c.Value
				break
			}
		}
	}
	return a
}

func TestStructuredChatFailureRestoresOwnerInput(t *testing.T) {
	w, runtime := receiptTestWorkspace(t, "SESSION-structured-failure")
	fake := &fakeChat{sent: make(chan string, 4), events: make(chan chattransport.Event, 4)}
	durable, err := chattransport.Persisted(fake, statepath.Path(runtime.ProjectRoot(), "chat-outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.chat.mu.Lock()
	w.chat.tr = durable
	w.chat.mu.Unlock()
	turn := chattransport.NewTurn("Keep my full message.\nIncluding its second line.")
	turn.Owner = true
	if err := durable.Send(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	fake.events <- chattransport.Event{Kind: chattransport.EventExit, IsError: true, TurnID: turn.ID, Text: "startup failed"}
	select {
	case e := <-durable.Events():
		w.applyChatEvent(e)
	case <-time.After(time.Second):
		t.Fatal("no structured exit event")
	}
	if got := w.composer.Text(); got != turn.Text || !w.say.open.Load() {
		t.Fatalf("restored input = %q", got)
	}
	if pending := durable.Pending(); pending == nil || *pending != turn {
		t.Fatalf("pending intent = %+v", pending)
	}
	if len(fake.sent) != 1 {
		t.Fatal("uncertain message was replayed")
	}
}

func TestBoardEnterAndWebSendOpenMarshalChat(t *testing.T) {
	for _, action := range []string{"Enter", "Web Send"} {
		t.Run(action, func(t *testing.T) {
			w, runtime := receiptTestWorkspace(t, "SESSION-open-chat")
			root := runtime.ProjectRoot()
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(roleCLI("codex-cli 0.171.0")+"exit 0\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			checkRoleFixture(t, w, "codex", "codex-cli 0.171.0")
			t.Setenv("CODEX_HOME", t.TempDir())
			t.Setenv("TMUX", "fixture,1,0")
			t.Setenv("MARSHAL_MCP_BINARY", "/usr/bin/true")
			w.tmuxPath = "/usr/bin/true"
			if err := saveDefaultProvider(root, "codex"); err != nil {
				t.Fatal(err)
			}
			if err := saveChatView(root, "native"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error { return nil }))
			fake := &fakeChat{sent: make(chan string, 4), events: make(chan chattransport.Event, 4)}
			probe, transport := nativeChatProbe, nativeChatTransport
			nativeChatProbe = func(context.Context, string, string) error { return nil }
			nativeChatTransport = func(string) (chattransport.Transport, error) { return fake, nil }
			t.Cleanup(func() {
				w.stopNativeChat()
				nativeChatProbe, nativeChatTransport = probe, transport
			})

			switch action {
			case "Enter":
				w.screen = NewScreen(nil)
				w.homeBoard = true
				if !w.handleBoardKey(KeyEvent{Type: KeyEnter}) || !w.nativeChatFocused() {
					t.Fatalf("Enter did not open and focus the chat: %s", w.GetUIState().LastOutput)
				}
			case "Web Send":
				result := w.webSay("Please review this.")
				if result.Status != "sent" {
					t.Fatalf("Web Send did not open chat: %+v", result)
				}
				deadline := time.After(5 * time.Second)
				for {
					select {
					case text := <-fake.sent:
						if text == "Please review this." {
							return
						}
					case <-deadline:
						t.Fatal("the chat did not receive the web message")
					}
				}
			}
		})
	}
}

type workModeChatFixture struct {
	*fakeChat
	started chan chattransport.Session
}

func (c *workModeChatFixture) Start(_ context.Context, s chattransport.Session) error {
	c.started <- s
	return nil
}

func installWorkModeChats(t *testing.T, w *Workspace, root string) func() []*workModeChatFixture {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(roleCLI("codex-cli 0.171.0")+"exit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	checkRoleFixture(t, w, "codex", "codex-cli 0.171.0")
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("TMUX", "fixture,1,0")
	t.Setenv("MARSHAL_MCP_BINARY", "/usr/bin/true")
	w.tmuxPath = "/usr/bin/true"
	if err := saveDefaultProvider(root, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := saveChatView(root, "native"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error { return nil }))
	var mu sync.Mutex
	var chats []*workModeChatFixture
	probe, transport := nativeChatProbe, nativeChatTransport
	nativeChatProbe = func(context.Context, string, string) error { return nil }
	nativeChatTransport = func(string) (chattransport.Transport, error) {
		c := &workModeChatFixture{
			fakeChat: &fakeChat{sent: make(chan string, 8), events: make(chan chattransport.Event, 4)},
			started:  make(chan chattransport.Session, 1),
		}
		mu.Lock()
		chats = append(chats, c)
		mu.Unlock()
		return c, nil
	}
	t.Cleanup(func() {
		w.stopNativeChat()
		nativeChatProbe, nativeChatTransport = probe, transport
	})
	return func() []*workModeChatFixture {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(chats)
	}
}

// Choosing Manual on the Web Board restarts an open chat. The default
// edition drops the Auto conversation ID and leaves the chat ready for input.
func TestWorkModeChoiceRestartsAnOpenChat(t *testing.T) {
	w, runtime := receiptTestWorkspace(t, "SESSION-mode-chat")
	root := runtime.ProjectRoot()
	opened := installWorkModeChats(t, w, root)
	if !w.workModeChoicePending(t.Context()) {
		t.Fatal("fixture project has its work mode already")
	}
	if !w.handleHomeKey(KeyEvent{Type: KeyEnter}) || !w.nativeChatActive() {
		t.Fatalf("Enter did not open the chat: %s", w.GetUIState().LastOutput)
	}
	opened()[0].events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: "from-auto"}
	for deadline := time.Now().Add(5 * time.Second); loadChatBinding(root).SessionID != "from-auto"; {
		if time.Now().After(deadline) {
			t.Fatal("Auto conversation was not recorded")
		}
		time.Sleep(20 * time.Millisecond)
	}
	state := w.webSettingsStateContext(t.Context())
	var revision int64
	for _, cap := range state.Capabilities {
		if cap.Op == "settings/set" && cap.Target.ID == "work-mode" {
			revision = cap.Revision
		}
	}
	i := store.WebIntent{ProjectEpoch: webboard.SettingsEpoch(state.Fence), ProjectID: state.ProjectID,
		Owner: "owner", Session: "session", RequestID: "00112233445566778899aabbccddeef0", Digest: "work-mode-manual",
		Op: "settings/set", Key: "work-mode", Value: "manual", Revision: revision}
	if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	if r := w.webSetting(webboard.Action{Kind: "cmd", Command: &i, Commit: func(f func() webboard.Result) webboard.Result { return f() }}); r.Status != "done" {
		t.Fatalf("set Manual on Web Board: %+v", r)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		n := len(opened())
		if n >= 2 && w.nativeChatActive() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the open chat was not restarted after the choice (%d starts)", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	chats := opened()
	started := <-chats[1].started
	wantSession := "from-auto"
	if editionExtreme {
		wantSession = ""
	}
	if started.SessionID != wantSession {
		t.Fatalf("Manual started with session %q, want %q", started.SessionID, wantSession)
	}
	for _, c := range chats {
		for len(c.sent) > 0 {
			if text := <-c.sent; strings.Contains(text, "work-mode") {
				t.Fatalf("the choice was sent to the chat: %q", text)
			}
		}
	}
}

func TestWebContinueDefaultWorkspace(t *testing.T) {
	st, _ := webSettingsTestStore(t)
	w, ran := pausedWebBoard(t, NewWorkspace(st, "project", "default-session"), leasePause)
	webCard(t, w)
	srv, err := w.webBoardServer()
	if err != nil {
		t.Fatal(err)
	}
	link, err := srv.Link()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal("invalid board link")
	}
	origin := "http://" + u.Host
	request := func(method, path, bearer string, body []byte, out any) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, origin+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Origin", origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		srv.Handler().ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", path, resp.Code)
		}
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	var auth struct{ Session string }
	request("POST", "/api/session", u.Query().Get("t"), nil, &auth)
	var frame webboard.Frame
	request("GET", "/api/board", auth.Session, nil, &frame)
	if frame.Paused == nil || frame.Act == nil {
		t.Fatal("no paused card")
	}
	const choice = "pause/continue"
	card := frame.Act.Card
	body, err := json.Marshal(map[string]string{"action": "decide", "choice": choice, "card": card, "cardRevision": card, "token": frame.Act.Tokens[webboard.ChoiceToken(choice, "")]})
	if err != nil {
		t.Fatal(err)
	}
	var result webboard.Result
	request("POST", "/api/act", auth.Session, body, &result)
	if result.Status != "done" || !slices.Equal(*ran, []string{"/marshal retry T03 fresh-session", "continue"}) {
		t.Fatalf("Continue status %q, commands %q", result.Status, *ran)
	}
	events, err := st.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range events {
		if e.Type == "BOARD_CONTINUE_REQUESTED" {
			count++
			if e.ProjectID != "project" || e.SessionID != "" || e.Data["source"] != "web" || e.Data["actor"] != "owner" {
				t.Fatal("wrong Continue audit record")
			}
		}
	}
	if count != 1 {
		t.Fatalf("got %d Continue events", count)
	}
}

func TestWebWorkModeAutoPlanningWaitsForPublication(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "SESSION-auto-publication")
	opened := installWorkModeChats(t, w, rt.ProjectRoot())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	rec, err := w.store.GetMarshalSettings(ctx, rt.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	rec.Value.WorkMode = marshal.WorkModeManual
	revision, err := w.store.SetMarshalSettings(ctx, rt.ProjectID(), rec.Value, rec.Revision)
	if err != nil {
		t.Fatal(err)
	}
	w.refreshBoardSettings(ctx)
	if err := w.ensureMarshalChat(ctx); err != nil || !w.nativeChatActive() {
		t.Fatal("Manual chat did not open", err)
	}
	manual := opened()[0]
	state := w.webSettingsStateContext(ctx)
	i := store.WebIntent{ProjectEpoch: webboard.SettingsEpoch(state.Fence), ProjectID: state.ProjectID,
		Owner: "owner", Session: "session", RequestID: "00112233445566778899aabbccddeef1", Digest: "work-mode-auto",
		Op: "settings/set", Key: "work-mode", Value: "auto", Revision: revision}
	if _, err := w.store.AdmitWebSetting(ctx, i); err != nil {
		t.Fatal(err)
	}
	const request = "Plan the documentation update"
	done := make(chan error, 1)
	action := webboard.Action{Kind: "cmd", Command: &i, Commit: func(effect func() webboard.Result) webboard.Result {
		result := effect()
		if savedManual, err := w.manualMode(ctx); err != nil || savedManual || result.Status != "done" {
			t.Fatal("Auto was not committed", result, err)
		}
		// Hold the commit return until a planning request has reached the
		// publication barrier. A cancelled waiter must not send a turn.
		short, stop := context.WithTimeout(ctx, 250*time.Millisecond)
		defer stop()
		if _, err := w.startAutoGoalPlanning(short, "Cancelled plan"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("planner passed the unpublished change: %v", err)
		}
		go func() {
			_, err := w.startAutoGoalPlanning(ctx, request)
			done <- err
		}()
		return result
	}}
	if result := w.webSetting(action); result.Status != "done" {
		t.Fatal(result)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("planning never resumed")
	}
	chats := opened()
	if len(chats) != 2 {
		t.Fatalf("expected one Manual and one Auto launch, got %d", len(chats))
	}
	select {
	case got := <-manual.sent:
		t.Fatalf("Manual chat received %q", got)
	case got := <-chats[1].sent:
		if got != request {
			t.Fatalf("Auto chat received %q", got)
		}
	case <-ctx.Done():
		t.Fatal("Auto chat did not receive the request")
	}
}
