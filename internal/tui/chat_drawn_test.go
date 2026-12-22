//go:build linux

package tui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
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
	probe, transport := nativeChatProbe, nativeChatTransport
	nativeChatProbe = func(context.Context, string, string) error { return nil }
	nativeChatTransport = func(string) (chattransport.Transport, error) {
		tr := newFakeChatTransport()
		mu.Lock()
		started = append(started, tr)
		mu.Unlock()
		return tr, nil
	}
	t.Cleanup(func() {
		w.stopNativeChat()
		nativeChatProbe, nativeChatTransport = probe, transport
	})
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

// pipeRunner runs scripted provider processes for the real transports: every
// process is a pair of pipes, and nothing is executed.
type pipeRunner struct {
	version string
	mu      sync.Mutex
	procs   []*pipeProcess
}

type pipeProcess struct {
	args []string
	in   *io.PipeReader
	inW  *io.PipeWriter
	out  *io.PipeReader
	outW *io.PipeWriter
	done chan struct{}
	once sync.Once
	err  error
}

func (p *pipeProcess) Stdin() io.WriteCloser { return p.inW }
func (p *pipeProcess) Stdout() io.Reader     { return p.out }
func (p *pipeProcess) Wait() error           { <-p.done; return p.err }
func (p *pipeProcess) Kill() error           { p.exit(errors.New("killed")); return nil }
func (p *pipeProcess) exit(err error) {
	p.once.Do(func() { p.err = err; close(p.done); _ = p.outW.Close(); _ = p.in.Close() })
}

func (r *pipeRunner) Start(_ context.Context, _, _ string, args, _ []string) (chattransport.Process, error) {
	p := &pipeProcess{args: args, done: make(chan struct{})}
	p.in, p.inW = io.Pipe()
	p.out, p.outW = io.Pipe()
	r.mu.Lock()
	r.procs = append(r.procs, p)
	r.mu.Unlock()
	return p, nil
}

func (r *pipeRunner) Output(_ context.Context, _ string, args ...string) ([]byte, error) {
	if args[0] == "exec" {
		return []byte("--json --model -c resume"), nil
	}
	return []byte(r.version), nil
}

func (r *pipeRunner) process(t *testing.T, n int) *pipeProcess {
	t.Helper()
	var p *pipeProcess
	chatWaitFor(t, "the provider process", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.procs) > n {
			p = r.procs[n]
		}
		return p != nil
	})
	return p
}

// chatUnderTest is one provider spoken to through its real transport.
type chatUnderTest struct {
	provider string
	// message reads one message off the process's input.
	message func(*testing.T, *pipeProcess) string
	// reply is what the process prints for one turn.
	reply string
	// resumed reports an argv that continues the session.
	resumed func([]string, string) bool
}

func chatsUnderTest() []chatUnderTest {
	codex := chatUnderTest{
		provider: "codex",
		message: func(t *testing.T, p *pipeProcess) string {
			data, err := io.ReadAll(p.in)
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		},
		reply: `{"type":"thread.started","thread_id":"synthetic-session"}
{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"SYNTHETIC_TEXT"}}
{"type":"turn.completed"}
`,
		resumed: func(args []string, id string) bool {
			return slices.Contains(args, "resume") && slices.Contains(args, id)
		},
	}
	claude := chatUnderTest{
		provider: "claude",
		message: func(t *testing.T, p *pipeProcess) string {
			in := bufio.NewReader(p.in)
			line, err := in.ReadBytes('\n')
			if err == nil && bytes.Contains(line, []byte(`"control_request"`)) {
				// The greeting of the edition that asks on this pipe.
				line, err = in.ReadBytes('\n')
			}
			if err != nil {
				t.Fatal(err)
			}
			var v struct {
				Message struct {
					Content []struct{ Text string }
				}
			}
			if err := json.Unmarshal(line, &v); err != nil || len(v.Message.Content) != 1 {
				t.Fatalf("message %q: %v", line, err)
			}
			return v.Message.Content[0].Text
		},
		reply: `{"type":"system","subtype":"init","session_id":"synthetic-session","model":"synthetic-model"}
{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"SYNTHETIC_TEXT"}]}}
{"type":"result","subtype":"success","is_error":false,"result":"SYNTHETIC_TEXT","session_id":"synthetic-session"}
`,
		resumed: func(args []string, id string) bool {
			i := slices.Index(args, "--resume")
			return i >= 0 && i+1 < len(args) && args[i+1] == id
		},
	}
	return []chatUnderTest{codex, claude}
}

func openPipedChat(t *testing.T, w *Workspace, provider string) *pipeRunner {
	t.Helper()
	withChatHost(t, w)
	r := &pipeRunner{version: "2.1.354 (Claude Code)"}
	probe, transport := nativeChatProbe, nativeChatTransport
	nativeChatProbe = func(ctx context.Context, provider, binary string) error {
		return chattransport.Probe(ctx, provider, binary, r)
	}
	nativeChatTransport = func(provider string) (chattransport.Transport, error) { return pipedTransport(provider, r) }
	t.Cleanup(func() { nativeChatProbe, nativeChatTransport = probe, transport })
	startPipedChat(t, w, provider)
	return r
}

func startPipedChat(t *testing.T, w *Workspace, provider string) {
	t.Helper()
	root := w.providerRoot()
	dir, err := newBriefingDir(root, provider)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir.path, "claude_mcp.json"), []byte(`{"mcpServers":{"marshal":{"command":"marshal"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.launchNativeChat(t.Context(), provider, root, provider, nil, nil, dir, nil); err != nil {
		t.Fatal(err)
	}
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

// Start, one turn, an unexpected exit with its reason, and the resume of the
// same conversation, for each provider through its own transport.
func TestDrawnChatStartResumeAndExit(t *testing.T) {
	for _, c := range chatsUnderTest() {
		t.Run(c.provider, func(t *testing.T) {
			w, _ := realControlWorkspace(t, "SESSION-drawn", false)
			w.screen = NewScreen(nil)
			t.Cleanup(w.stopNativeChat)
			root := w.providerRoot()
			r := openPipedChat(t, w, c.provider)
			typeInChat(t, w, "first message")
			p := r.process(t, 0)
			if got := c.message(t, p); got != "first message" || c.resumed(p.args, "synthetic-session") {
				t.Fatalf("first process got %q with %q", got, p.args)
			}
			if _, err := io.WriteString(p.outW, c.reply); err != nil {
				t.Fatal(err)
			}
			if c.provider == "codex" {
				p.exit(nil)
			}
			chatWaitFor(t, "the answer", func() bool { return chatShows(w, chat.Marshal, "SYNTHETIC_TEXT") })
			chatWaitFor(t, "the saved conversation", func() bool { return loadChatBinding(root).SessionID == "synthetic-session" })
			chatWaitFor(t, "the end of the turn", func() bool {
				w.chat.mu.Lock()
				defer w.chat.mu.Unlock()
				return !w.chat.turnRunning
			})

			// The provider stops in the middle of the next turn.
			next := 0
			if c.provider == "codex" {
				next = 1
			}
			typeInChat(t, w, "second message")
			p = r.process(t, next)
			if got := c.message(t, p); got != "second message" {
				t.Fatalf("second message arrived as %q", got)
			}
			p.exit(errors.New("exit status 3"))
			chatWaitFor(t, "the exit", func() bool { _, live := w.nativeChatDecisionTarget(); return !live })
			if !slices.ContainsFunc(drawnEntries(w), func(e chat.Entry) bool {
				return e.Role == chat.Note && strings.Contains(e.Text, "the next message resumes the session")
			}) {
				t.Fatalf("the chat does not say that it stopped: %+v", drawnEntries(w))
			}

			// A new start continues that conversation in one new process.
			w.stopNativeChat()
			startPipedChat(t, w, c.provider)
			typeInChat(t, w, "third message")
			// It waits: nobody knows whether the second one arrived, until the
			// owner says so.
			w.chat.mu.Lock()
			view := w.chat.tr.(*hostChatView)
			w.chat.mu.Unlock()
			open, err := view.Conversation().Queue().Open(t.Context())
			if err != nil || len(open) == 0 || open[0].State != hostlog.MessageUncertain || string(open[0].Text) != "second message" {
				t.Fatalf("waiting messages %+v: %v", open, err)
			}
			if _, err := w.handleViewChat(t.Context(), []string{"resolve", open[0].ID}); err != nil {
				t.Fatal(err)
			}
			p = r.process(t, next+1)
			if got := c.message(t, p); got != "third message" || !c.resumed(p.args, "synthetic-session") {
				t.Fatalf("resumed process got %q with %q", got, p.args)
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if len(r.procs) != next+2 {
				t.Fatalf("%d processes started, want %d", len(r.procs), next+2)
			}
		})
	}
}

func TestDrawnChatSendsControlCharactersAsText(t *testing.T) {
	const text = "look at \x1b[201~ \x03 \x1b]52;c;eA==\x07 and\tthis\nsecond line \u2028 end"
	for _, c := range chatsUnderTest() {
		t.Run(c.provider, func(t *testing.T) {
			w, _ := realControlWorkspace(t, "SESSION-control", false)
			w.screen = NewScreen(nil)
			t.Cleanup(w.stopNativeChat)
			r := openPipedChat(t, w, c.provider)
			w.chat.mu.Lock()
			tr := w.chat.tr
			w.chat.mu.Unlock()
			got := make(chan string, 1)
			go func() { got <- c.message(t, r.process(t, 0)) }()
			if receipt := w.sendMarshalChat(t.Context(), tr, chattransport.NewTurn(text)); receipt.State != app.ChatAccepted {
				t.Fatalf("receipt %+v", receipt)
			}
			if received := <-got; received != text {
				t.Fatalf("the provider received %q", received)
			}
		})
	}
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
	launch := func(w *Workspace, root string) error {
		_, err := w.launchNativeChat(context.Background(), "codex", root, "codex", nil, nil, nil, nil)
		return err
	}
	for name, choose := range map[string]func(string) error{"new": forgetChatConversation, "closed": forgetOldChatWindow} {
		t.Run("open window, owner chooses "+name, func(t *testing.T) {
			w, _ := realControlWorkspace(t, "SESSION-old-window", false)
			w.screen = NewScreen(nil)
			started := drawnChats(t, w)
			root := oldChatRecord(t, w, os.Getpid())
			err := launch(w, root)
			if err == nil || !strings.Contains(err.Error(), "/view chat new") || strings.Contains(err.Error(), "marshal report") {
				t.Fatalf("a live old window did not stop the start: %v", err)
			}
			if len(started()) != 0 || loadChatBinding(root).SessionID != "old-conversation" {
				t.Fatal("the refused start changed something")
			}
			if err := choose(root); err != nil {
				t.Fatal(err)
			}
			if err := launch(w, root); err != nil {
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
		if err := launch(w, root); err != nil {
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
	probe := nativeChatProbe
	nativeChatProbe = func(context.Context, string, string) error {
		return errors.Join(chattransport.ErrUnqualified, errors.New("too old"))
	}
	t.Cleanup(func() { nativeChatProbe = probe })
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

func TestProvidersThatCannotBeTheMarshalYet(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-not-yet", false)
	started := drawnChats(t, w)
	root := w.providerRoot()
	for provider, want := range map[string]string{"agy": "Antigravity cannot be the Marshal yet"} {
		_, err := w.launchNativeChat(t.Context(), provider, root, provider, nil, nil, nil, nil)
		if err == nil || !strings.Contains(err.Error(), want) || errors.Is(err, chattransport.ErrUnqualified) {
			t.Fatalf("%s: %v", provider, err)
		}
	}
	for _, tr := range started() {
		if tr.started {
			t.Fatal("a refused provider was started")
		}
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
	if _, err := w.launchNativeChat(t.Context(), "codex", root, "codex", []string{"-c", "x=1"}, []string{"CODEX_HOME=" + home}, nil, watch); err != nil {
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
	if !strings.HasSuffix(saved.HistoryPath, "rollout-conversation-1.jsonl") || !slices.Equal(saved.Args, []string{"-c", "x=1"}) {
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
