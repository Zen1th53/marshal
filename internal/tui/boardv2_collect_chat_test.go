package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/permission"
)

func TestCollectV2ChatRequestsAndState(t *testing.T) {
	w := &Workspace{}
	openQuietChat(w, "claude")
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

	// A restart not yet rebound shows as the stage.
	w.chatRestarted()
	b = vm.Board{}
	w.collectV2Chat(&b)
	// An edition whose chat needs no channel has nothing to rebind.
	want := "restarting"
	if c.Bound {
		want = "live"
	}
	if b.Chat.Stage != want || b.Chat.Bound != c.Bound || b.Marshal.ChatBound != c.Bound {
		t.Fatalf("restarting chat: %+v", b.Chat)
	}

	// No chat: nothing known.
	b = vm.Board{}
	(&Workspace{}).collectV2Chat(&b)
	if b.Chat.Bound || b.Chat.Stage != "" || len(b.Requests) != 0 || b.Marshal.InputClear {
		t.Fatalf("empty: %+v", b.Chat)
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
	openQuietChat(w, "codex")
	w.applyChatEvent(chattransport.Event{Kind: chattransport.EventExit, IsError: true, Text: "exit 71"})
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

func TestBoardF11FocusesTheDrawnChatFromHelp(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	tr := withDrawnChat(t, w)
	w.focusNativeChat(false)
	w.boardHelp.Store(true)

	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyF11})
	if w.boardHelp.Load() || !w.nativeChatFocused() {
		t.Fatalf("F11 did not move from help to the chat: help %t, chat focused %t", w.boardHelp.Load(), w.nativeChatFocused())
	}
	if got := tr.sentTurns(); len(got) != 0 {
		t.Fatalf("F11 sent %q to the chat", got)
	}
}
