package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestCollectV2ChatRequestsAndState(t *testing.T) {
	w := &Workspace{tmuxActiveWins: map[string]*activeTmuxAgent{"marshal-chat": {id: "marshal-chat", role: "marshal-chat", provider: "claude", paneID: "%77", state: "working"}}}
	sent := time.Now().Add(-time.Minute)
	w.chatRequestSent("d1", permission.Request{Kind: "project-contract", Object: "C1"}, sent)
	w.chatRequestSent("d2", permission.Request{Kind: "marshal-command", Object: "/marshal approve"}, sent.Add(time.Second))
	w.chatRequestSent("d3", permission.Request{Kind: "memory", Object: "MEM-IMPORT-1"}, sent.Add(2*time.Second))
	w.chatRequestSent("d1", permission.Request{Kind: "project-contract", Object: "C1"}, sent.Add(time.Hour)) // re-delivery keeps the first
	w.chatRequestAnswered("d1", true, sent.Add(3*time.Second))
	w.chatRequestAnswered("d3", false, sent.Add(6*time.Second))
	w.chatRequestExpired("d2")
	w.chatRestarted()
	w.chatRebound(time.Now(), 2)
	noteChatInput("%77", true)

	var b vm.Board
	w.collectV2Chat(&b)
	if len(b.Requests) != 3 {
		t.Fatalf("requests: %+v", b.Requests)
	}
	newest, oldest := b.Requests[0], b.Requests[2]
	if newest.What != "memory import" || newest.Answer != "decline" || newest.Latency != 4*time.Second || newest.Tone != vm.ToneWarn {
		t.Fatalf("newest: %+v", newest)
	}
	if oldest.What != "apply architecture" || oldest.Answer != "allow" || oldest.Latency != 3*time.Second || !oldest.Sent.Equal(sent) || oldest.Tone != vm.ToneOK {
		t.Fatalf("oldest: %+v", oldest)
	}
	if b.Requests[1].What != "approve plan" || b.Requests[1].Answer != "expired" || b.Requests[1].Latency != 0 {
		t.Fatalf("expired: %+v", b.Requests[1])
	}
	c := b.Chat
	if c.Restarts != 1 || c.Resent != 2 || c.ReboundAt.IsZero() || c.Answered != 2 || !c.InputClear || !b.Marshal.InputClear {
		t.Fatalf("chat: %+v", c)
	}
	if c.Bound != w.chatAuthorityBound() || b.Marshal.ChatBound != c.Bound {
		t.Fatalf("binding: %+v", c)
	}

	// A blocked delivery shows as the stage; a restart not yet rebound too.
	w.noteChatOnce(chatQueuedOwnerInput)
	w.noteChatOnce(chatQueuedOwnerInput)
	b = vm.Board{}
	w.collectV2Chat(&b)
	if c.Bound && b.Chat.Stage != "waiting on your input" {
		t.Fatalf("stage: %q", b.Chat.Stage)
	}
	n := 0
	for _, note := range w.noteList() {
		if note.Text == chatQueuedOwnerInput {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("repeated delivery note logged %d times", n)
	}
	w.chatDeliveryUnblocked()
	w.tmuxActiveWins["marshal-chat"].state = "starting"
	w.chatRestarted()
	b = vm.Board{}
	w.collectV2Chat(&b)
	if b.Chat.Stage != "restarting" || b.Chat.Bound || b.Marshal.ChatBound {
		t.Fatalf("restarting chat: %+v", b.Chat)
	}

	// No chat: nothing known.
	b = vm.Board{}
	(&Workspace{}).collectV2Chat(&b)
	if b.Chat.Bound || b.Chat.Stage != "" || len(b.Requests) != 0 || b.Marshal.InputClear {
		t.Fatalf("empty: %+v", b.Chat)
	}
}

// Equal delivery notes are logged once per blockage, however often the
// delivery is retried, and once more after it cleared.
func TestNoteChatOnceLogsOncePerBlockage(t *testing.T) {
	w := &Workspace{}
	for range 5 {
		w.noteChatOnce(chatQueuedOwnerInput)
		w.RecordActivity("something else")
	}
	count := func() (n int) {
		for _, note := range w.noteList() {
			if note.Text == chatQueuedOwnerInput {
				n++
			}
		}
		return n
	}
	if count() != 1 {
		t.Fatalf("logged %d times", count())
	}
	w.noteChatOnce(chatQueuedOwnerInput)
	if w.noteList()[0].Text != chatQueuedOwnerInput || count() != 1 {
		t.Fatal("repeat did not update the standing note")
	}
	w.chatDeliveryUnblocked()
	w.RecordActivity("Marshal decision requested")
	w.noteChatOnce(chatQueuedOwnerInput)
	if count() != 2 {
		t.Fatalf("new blockage not logged: %d", count())
	}
}

func TestMarshalChatCrashLoop(t *testing.T) {
	var crash chatCrashLoop
	for i, want := range []time.Duration{time.Second, 2 * time.Second, 0} {
		delay, retry := crash.exited(time.Second)
		if delay != want || retry != (i < 2) {
			t.Fatalf("exit %d: delay=%v, retry=%v", i+1, delay, retry)
		}
	}
	if _, retry := crash.exited(time.Minute); !retry {
		t.Fatal("a long-lived chat should restart")
	}
	if delay, retry := crash.exited(time.Second); delay != time.Second || !retry {
		t.Fatalf("restart budget did not reset: %v, %v", delay, retry)
	}
}

func TestFailedMarshalChatHeader(t *testing.T) {
	w := emptyBoardWorkspace(t)
	reason := "thread/start failed: " + strings.Repeat("full error detail ", 40) + "exit 71"
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {paneID: "%1", state: "failed"}}
	w.setChatFailure(reason)
	var b vm.Board
	w.collectV2Chat(&b)
	title, _ := dockStripTitle(dockStripOf(b), true, 42, true)
	run := boardVisual{}.chatLine(b.Chat, time.Now()).text
	if b.Chat.Bound || b.Chat.Stage != "failed" || strings.Contains(title+run, "live") ||
		!strings.Contains(title, reason) || !strings.Contains(run, reason) {
		t.Fatalf("failed chat projection: %+v, title=%q, run=%q", b.Chat, title, run)
	}
}

func TestResumedCodexChatReplacesMarshalMCPOverrides(t *testing.T) {
	args := []string{"resume", "thread", "-c", `mcp_servers.marshal.command="marshal"`,
		`--config=mcp_servers.marshal.args=["mcp","serve"]`, "-c", `mcp_servers.other.command="other"`,
		"--", `-c`, `mcp_servers.marshal.command="literal prompt"`}
	flags := []string{"-c", `mcp_servers.marshal.command="/usr/bin/nc"`, "-c", `mcp_servers.marshal.args=["-U","/tmp/chat.sock"]`}
	want := append(append([]string(nil), flags...), "resume", "thread", "-c", `mcp_servers.other.command="other"`,
		"--", "-c", `mcp_servers.marshal.command="literal prompt"`)
	if got := replaceCodexMarshalMCP(t.TempDir(), args, flags); !slices.Equal(got, want) {
		t.Fatalf("resumed argv = %q, want %q", got, want)
	}
}

func TestBoardF11RetriesDeadDockedChat(t *testing.T) {
	dir := t.TempDir()
	binary, log := filepath.Join(dir, "tmux"), filepath.Join(dir, "calls")
	t.Setenv("MARSHAL_TEST_TMUX_KEY_LOG", log)
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$MARSHAL_TEST_TMUX_KEY_LOG"
case "$1:$5" in
	display-message:'#{session_id}') echo '$0';;
	display-message:'#{pane_id}') echo '%7';;
esac
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(binary)
	t.Cleanup(tmux.ResetBinaryPath)
	// Since v0.8.4 a Board with no coding CLI installed says so instead of
	// opening a chat; the failed chat's provider is installed here.
	codex := filepath.Join(dir, "codex")
	if err := os.WriteFile(codex, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.tmuxSession = tmux.SessionName(w.providerRoot())
	w.tmuxMarshalPaneID = "%0"
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{provider: "codex", paneID: "%7", state: "failed"}

	if err := w.bindBoardDockKeys(t.Context(), "%0", "%7", w.providerRoot()); err != nil {
		t.Fatal(err)
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyF11})
	// The retry may run off the input loop: wait for the dead pane's kill.
	var calls []byte
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var err error
		if calls, err = os.ReadFile(log); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(calls), "kill-pane -t %7") || time.Now().After(deadline) {
			break
		}
	}
	for _, want := range []string{
		"if-shell -F -t %7 '#{pane_dead}' 'send-keys -t %0 F11' 'select-pane -t %7'",
		"kill-pane -t %7",
	} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("missing tmux call %q:\n%s", want, calls)
		}
	}
}

func TestBoardF11FocusesLiveTmuxChatDuringProviderDialog(t *testing.T) {
	dir := t.TempDir()
	binary, log := filepath.Join(dir, "tmux"), filepath.Join(dir, "calls")
	t.Setenv("MARSHAL_TEST_TMUX_KEY_LOG", log)
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$MARSHAL_TEST_TMUX_KEY_LOG"
case "$1" in
  display-message) echo '0 0' ;;
  select-pane) exit 0 ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(binary)
	t.Cleanup(tmux.ResetBinaryPath)
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{provider: "codex", paneID: "%7", state: "running"}
	w.dock.pane = "%7"
	w.boardHelp.Store(true)

	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyF11})
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if w.boardHelp.Load() || !strings.Contains(string(calls), "select-pane -t %7") || strings.Contains(string(calls), "send-keys") {
		t.Fatalf("F11 did not transfer focus directly to the live chat:\n%s", calls)
	}
}
