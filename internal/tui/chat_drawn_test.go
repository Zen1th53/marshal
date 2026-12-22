//go:build linux

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

func marshalSwitchEnvironment(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	for name, version := range map[string]string{"codex": "codex-cli 0.159.2", "claude": "2.1.286 (Claude Code)", "agy": "1.2.7"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(roleCLI(version)+"exit 0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	t.Setenv("TMUX", "/tmp/tmux-test/default,1,0")
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
}

func confinedChatArgs(t *testing.T, w *Workspace, provider, root string) []string {
	t.Helper()
	args, err := confineMarshalChat(provider, root, nil, w.marshalExecutionRights(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	return args
}

// drawnChats replaces the provider of every chat with a fake transport and
// returns the ones started so far.
func drawnChats(t *testing.T, w *Workspace) func() []*fakeChatTransport {
	t.Helper()
	withChatHost(t, w)
	t.Setenv("MARSHAL_MCP_BINARY", "/usr/bin/true")
	t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error { return nil }))
	var mu sync.Mutex
	var started []*fakeChatTransport
	standInProvider(t, func(string) (chattransport.Transport, error) {
		tr := newFakeChatTransport()
		mu.Lock()
		started = append(started, tr)
		mu.Unlock()
		return tr, nil
	})
	t.Cleanup(w.stopNativeChat)
	return func() []*fakeChatTransport {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(started)
	}
}

// followDrawnChat opens a drawn Codex chat in the conversation sessionID,
// with watch as its history.
func followDrawnChat(t *testing.T, w *Workspace, watch *nativeHistoryWatch, sessionID string) *fakeChatTransport {
	t.Helper()
	root := w.providerRoot()
	tr := newFakeChatTransport()
	if err := tr.Start(t.Context(), chattransport.Session{SessionID: sessionID}); err != nil {
		t.Fatal(err)
	}
	if err := saveChatBinding(root, chatBinding{Provider: "codex", SessionID: sessionID}); err != nil {
		t.Fatal(err)
	}
	w.attachNativeChat(tr, root, nil, watch, nil, nil, "", false, "codex")
	t.Cleanup(w.stopNativeChat)
	return tr
}

func typeInChat(t *testing.T, w *Workspace, text string) {
	t.Helper()
	w.focusNativeChat(true)
	if !w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: text}) || !w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyEnter}) {
		t.Fatal("the chat did not take the keys")
	}
}

func drawnEntries(w *Workspace) []chat.Entry {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.view.Entries()
}

func chatShows(w *Workspace, role chat.Role, text string) bool {
	return slices.ContainsFunc(drawnEntries(w), func(e chat.Entry) bool { return e.Role == role && strings.Contains(e.Text, text) })
}

type failingChat struct {
	*fakeChatTransport
	err error
}

func (f *failingChat) Send(ctx context.Context, turn chattransport.Turn) error {
	_ = f.fakeChatTransport.Send(ctx, turn)
	return f.err
}

// A send that may have arrived is never repeated. One that was certainly
// refused goes back into the chat's input for the owner to send again.
func TestOwnerMessageAfterFailedSend(t *testing.T) {
	for name, c := range map[string]struct {
		err       error
		uncertain bool
	}{
		"uncertain": {errors.New("broken pipe"), true},
		"refused":   {chattransport.Refuse(errors.New("the provider is closed")), false},
	} {
		t.Run(name, func(t *testing.T) {
			w, runtime := realControlWorkspace(t, "SESSION-failed-send", false)
			w.screen = NewScreen(nil)
			fake := &failingChat{newFakeChatTransport(), c.err}
			durable, err := chattransport.Persisted(fake, statepath.Path(runtime.ProjectRoot(), "chat-outbox.json"))
			if err != nil {
				t.Fatal(err)
			}
			w.attachNativeChat(durable, runtime.ProjectRoot(), nil, nil, nil, nil, "", false)
			t.Cleanup(w.stopNativeChat)
			typeInChat(t, w, "ship it")
			chatWaitFor(t, "the failure in the chat", func() bool {
				return slices.ContainsFunc(drawnEntries(w), func(e chat.Entry) bool { return e.Role == chat.Error })
			})
			time.Sleep(50 * time.Millisecond)
			if sent := fake.sentTurns(); len(sent) != 1 {
				t.Fatalf("sent %q, want one attempt", sent)
			}
			w.chat.mu.Lock()
			input := w.chat.view.Text()
			w.chat.mu.Unlock()
			if pending := durable.Pending(); (pending != nil) != c.uncertain || (input == "ship it") == c.uncertain {
				t.Fatalf("pending %+v, chat input %q", pending, input)
			}
			if c.uncertain {
				if err := durable.Send(t.Context(), *durable.Pending()); err == nil || len(fake.sentTurns()) != 1 {
					t.Fatalf("the uncertain message was sent again (%v)", err)
				}
			}
		})
	}
}

// oldChatRecord writes what an earlier version left behind: the conversation
// bound to a pane, and that pane's process.
func oldChatRecord(t *testing.T, w *Workspace, pid int) string {
	t.Helper()
	root := w.providerRoot()
	if err := saveChatBinding(root, chatBinding{Provider: "codex", SessionID: "old-conversation", PaneID: "%41", TmuxSession: w.tmuxSession, RunID: "RUN-1"}); err != nil {
		t.Fatal(err)
	}
	if err := app.SaveNativeAgentRecord(root, w.tmuxSession, app.NativeAgentRecord{ID: "marshal-chat", Role: "marshal-chat", Provider: "codex", Pane: "%41", PanePID: pid}); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(app.NativeAgentRecord{Namespace: statepath.DirName, Session: w.tmuxSession, ID: "marshal-chat", Role: "marshal-chat", Provider: "codex", Pane: "%41", PanePID: pid})
	if err != nil {
		t.Fatal(err)
	}
	path := app.NativeAgentRecordPath(root, "%41")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestOldChatWindowNeverSharesAConversation(t *testing.T) {
	launch := func(t *testing.T, w *Workspace, root string) error {
		_, err := w.launchNativeChat(context.Background(), "codex", root, "codex", marshalChatArgs(t, w, "codex"), nil, nil, nil)
		return err
	}
	for name, choose := range map[string]func(string) error{"new": forgetChatConversation, "closed": forgetOldChatWindow} {
		t.Run("open window, owner chooses "+name, func(t *testing.T) {
			w, _ := realControlWorkspace(t, "SESSION-old-window", false)
			w.screen = NewScreen(nil)
			started := drawnChats(t, w)
			root := oldChatRecord(t, w, os.Getpid())
			err := launch(t, w, root)
			if err == nil || !strings.Contains(err.Error(), "/view chat new") || strings.Contains(err.Error(), "marshal report") {
				t.Fatalf("a live old window did not stop the start: %v", err)
			}
			if len(started()) != 0 || loadChatBinding(root).SessionID != "old-conversation" {
				t.Fatal("the refused start changed something")
			}
			if err := choose(root); err != nil {
				t.Fatal(err)
			}
			if err := launch(t, w, root); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"new": "", "closed": "old-conversation"}[name]
			if got := started(); len(got) != 1 || got[0].SessionID() != want {
				t.Fatalf("started %d chats, resumed %q, want %q", len(got), got[0].SessionID(), want)
			}
			if saved := loadChatBinding(root); saved.PaneID != "" || saved.RunID != "RUN-1" {
				t.Fatalf("binding %+v", saved)
			}
		})
	}
	t.Run("window gone", func(t *testing.T) {
		w, _ := realControlWorkspace(t, "SESSION-old-window-gone", false)
		w.screen = NewScreen(nil)
		started := drawnChats(t, w)
		root := oldChatRecord(t, w, deadPID(t))
		if err := launch(t, w, root); err != nil {
			t.Fatal(err)
		}
		if got := started(); len(got) != 1 || got[0].SessionID() != "old-conversation" {
			t.Fatal("the conversation was not resumed")
		}
	})
}

// A chat that does not start opens nothing else in its place.
func TestRefusedChatOpensNoWindow(t *testing.T) {
	w := recoveryChatWorkspace(t)
	t.Setenv("MARSHAL_MCP_BINARY", "/usr/bin/true")
	t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error { return nil }))
	standInProvider(t, func(string) (chattransport.Transport, error) {
		return nil, errors.Join(chattransport.ErrUnqualified, errors.New("too old"))
	})
	protocol, err := marshalRoleBriefing([]string{"codex"}, marshal.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.runNativeAgent(t.Context(), "codex", nil, protocol); err == nil || !strings.Contains(err.Error(), "cannot run in Marshal's chat") {
		t.Fatalf("the refusal was lost: %v", err)
	}
	w.tmuxMu.Lock()
	agents := len(w.tmuxActiveWins)
	w.tmuxMu.Unlock()
	if agents != 0 || w.nativeChatActive() {
		t.Fatalf("%d windows opened after a refusal", agents)
	}
}

func TestProviderThatCannotBeTheMarshal(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-worker-only", false)
	started := drawnChats(t, w)
	_, err := w.launchNativeChat(t.Context(), "opencode", w.providerRoot(), "opencode", nil, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Choose Claude") {
		t.Fatalf("no other provider is offered: %v", err)
	}
	if len(started()) != 0 {
		t.Fatal("a refused provider was started")
	}
}

// The chat starts by itself at launch, in the same window as the Board, and
// "stop all workers" leaves it alone.
func TestDrawnChatStartsAtLaunch(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-test/default,1,0")
	t.Setenv("TMUX_PANE", "%0")
	t.Setenv("CODEX_HOME", t.TempDir())
	ws := NewWorkspace(nil, "project", "session")
	root := readyForChatAtLaunch(t, ws, "codex")
	cleanupTmuxWorkspace(t, ws)
	started := drawnChats(t, ws)
	ws.tmuxSession = fixtureTmuxNamespace(t, root)
	readyLaunch(ws)
	ws.InitTmux(root)
	if !ws.nativeChatActive() || len(started()) != 1 {
		t.Fatalf("the chat did not start: %s", ws.GetUIState().LastOutput)
	}
	if turn := openingTurnArg(started()[0].session.Args); turn != "" || len(started()[0].sentTurns()) != 0 {
		t.Fatalf("the chat opened with a turn of its own: %q", turn)
	}
	if out := ws.StopAllWorkers(t.Context()); strings.Contains(out, "Marshal Chat") || !ws.nativeChatActive() {
		t.Fatalf("stopping the workers stopped the chat: %s", out)
	}
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "new-window ") || strings.HasPrefix(line, "respawn-") {
			t.Fatalf("a window was opened for the chat: %s", line)
		}
	}
}

// The history file the provider writes is saved with the conversation, so a
// later start resumes exactly that file.
func TestDrawnChatSavesItsHistoryPath(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-history", false)
	w.screen = NewScreen(nil)
	started := drawnChats(t, w)
	root := w.providerRoot()
	home := t.TempDir()
	watch := w.chatHistoryWatch(root, "codex", "codex", home)
	args := marshalChatArgs(t, w, "codex")
	if _, err := w.launchNativeChat(t.Context(), "codex", root, "codex", args, []string{"CODEX_HOME=" + home}, nil, watch); err != nil {
		t.Fatal(err)
	}
	tr := started()[0]
	tr.mu.Lock()
	tr.session.SessionID = "conversation-1"
	tr.mu.Unlock()
	tr.events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: "conversation-1"}
	chatWaitFor(t, "the conversation", func() bool { return loadChatBinding(root).SessionID == "conversation-1" })
	path := filepath.Join(home, "sessions", "rollout-conversation-1.jsonl")
	if err := w.noteChatHistoryPath(root, "codex", "conversation-1", path); err != nil {
		t.Fatal(err)
	}
	saved := loadChatBinding(root)
	if !strings.HasSuffix(saved.HistoryPath, "rollout-conversation-1.jsonl") || !slices.Equal(saved.Args, args) {
		t.Fatalf("binding %+v", saved)
	}
	if w.drawnChatProvider(watch, "another-conversation") != "" || w.drawnChatProvider(watch, "conversation-1") != "codex" {
		t.Fatal("the watch follows the wrong conversation")
	}
}

func TestDrawnChatHidesLaunchingSession(t *testing.T) {
	for _, name := range marshalChatHiddenVars {
		t.Setenv(name, "from-the-launching-session")
	}
	t.Setenv(noPromptSuggestionVar, "true")
	env := chatProcessEnv([]string{"MARSHAL_X=1"})
	for _, entry := range env {
		if strings.Contains(entry, "from-the-launching-session") || entry == noPromptSuggestionVar+"=true" {
			t.Fatalf("the provider sees %q", entry)
		}
	}
	if !slices.Contains(env, noPromptSuggestionVar+"=false") || env[len(env)-1] != "MARSHAL_X=1" {
		t.Fatal("the launch's own variables are missing")
	}
}

// With only the Marshal chat open, q asks instead of ending the chat.
func TestQuitAsksWhileTheMarshalChatIsOpen(t *testing.T) {
	w := quitTestWorkspace(t)
	quitFakeTmux(t, w, "")
	tr := newFakeChatTransport()
	w.attachNativeChat(tr, t.TempDir(), nil, nil, nil, nil, "", false, "codex")
	t.Cleanup(w.stopNativeChat)
	if w.handleTerminalKey(context.Background(), runeKey('q')) {
		t.Fatal("q ended the Marshal chat without asking")
	}
	kind, hold := w.quitAsking()
	if kind != quitAskQuit || !hold.chat || !strings.Contains(quitAskStatus(kind, hold), "Quitting closes the Marshal chat.") {
		t.Fatalf("question %v %+v", kind, hold)
	}
	if !answerQuitAfterSettle(t, w) {
		t.Fatal("Enter did not confirm quit")
	}
	w.Close()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if !tr.closed {
		t.Fatal("quitting left the Marshal chat running")
	}
}
