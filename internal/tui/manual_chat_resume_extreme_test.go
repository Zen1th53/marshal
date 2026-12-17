//go:build !governed

package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/nativehistory"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestManualChatRelaunchInheritsBashPermission(t *testing.T) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is unavailable")
	}
	w, _ := receiptTestWorkspace(t, "SESSION-manual-chat-bash")
	root := w.providerRoot()
	ctx := t.Context()
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	t.Setenv("MARSHAL_MCP_BINARY", "/usr/bin/true")
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	if err := os.WriteFile(filepath.Join(config, "settings.json"), []byte(`{"permissions":{"allow":["Bash(printf *)"]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	history, err := nativehistory.HistoryDir(nativehistory.Claude, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_CHAT_HISTORY", history)
	providerDir := t.TempDir()
	t.Setenv("PATH", providerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The provider fixture models the permission it gets from the launch
	// and runs real Bash when its inherited settings permit the command.
	checkRoleFixture(t, w, "claude", "2.1.286 (Claude Code)")
	claude := roleCLI("2.1.286 (Claude Code)") + `
id=chat-$$
mode=provider
while [ "$#" -gt 0 ]; do
  case "$1" in
    --permission-mode) [ "$2" != dontAsk ] || mode=marshal ;;
    --resume) id="$2"; shift ;;
  esac
  shift
done
mkdir -p "$TEST_CHAT_HISTORY"
printf '{"type":"assistant","sessionId":"%s","cwd":"%s","timestamp":"2026-12-01T00:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Remember the previous turn."}]}}\n' "$id" "$PWD" > "$TEST_CHAT_HISTORY/$id.jsonl"
printf 'fake claude\n> '
while read -r order; do
  if [ "$order" = run-bash ] && [ "$mode" = provider ] &&
     grep -Fq 'Bash(printf *)' "$CLAUDE_CONFIG_DIR/settings.json"; then
    /bin/bash -c 'printf bash-ran > bash-result'
  fi
  printf '> '
done
`
	if err := os.WriteFile(filepath.Join(providerDir, "claude"), []byte(claude), 0700); err != nil {
		t.Fatal(err)
	}
	socketDir, err := os.MkdirTemp("/tmp", "m67-tmux-")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(socketDir, "s")
	wrapper := filepath.Join(socketDir, "tmux")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexec "+bin+" -S "+socket+" -f /dev/null \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")
	tmux.SetBinaryPath(wrapper)
	t.Cleanup(func() {
		_ = w.stopTmuxChat(context.Background())
		_ = exec.Command(wrapper, "kill-server").Run()
		tmux.ResetBinaryPath()
		_ = os.RemoveAll(socketDir)
	})
	w.tmuxPath, w.tmuxSession = wrapper, tmux.SessionName(root)
	if _, err := tmux.RunCommand(ctx, "new-session", "-d", "-s", w.tmuxSession, "sleep", "300"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX", socket+",1,0")
	t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error { return nil }))
	if err := saveDefaultProvider(root, "claude"); err != nil {
		t.Fatal(err)
	}
	setWorkModeQuietly(t, w, marshal.WorkModeAuto)
	if err := w.startMarshalChat(ctx, root); err != nil {
		t.Fatal(err)
	}
	waitForBinding := func(confinement chatConfinement) chatBinding {
		t.Helper()
		for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if b := loadChatBinding(root); b.PaneID != "" && b.SessionID != "" && b.Confinement == confinement {
				return b
			}
		}
		t.Fatalf("chat did not bind a session with %s permissions: %s", confinement, w.GetUIState().LastOutput)
		return chatBinding{}
	}
	auto := waitForBinding(chatConfined)
	if !marshalChatArgsConfined("claude", auto.Args) {
		t.Fatalf("Auto Claude lacks its read-only settings: %q", auto.Args)
	}
	w.tmuxMu.Lock()
	agent := w.tmuxActiveWins["marshal-chat"]
	w.tmuxMu.Unlock()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	if err := w.respawnMarshalChat(ctx, agent, root, false); err != nil {
		t.Fatal(err)
	}
	manual := waitForBinding(chatFree)
	if manual.SessionID == auto.SessionID || slices.Contains(manual.Args, "--resume") || marshalChatArgsConfined("claude", manual.Args) {
		t.Fatalf("Manual respawn reused the confined chat: %q", manual.Args)
	}
	if !strings.Contains(strings.Join(manual.Args, " "), "Remember the previous turn.") {
		t.Fatal("Manual respawn lost the conversation handoff")
	}
	// Since v0.9.8 the chat pane takes no keys while the provider starts:
	// its input opens once the provider shows its prompt ("> " above).
	for deadline := time.Now().Add(15 * time.Second); w.chatStartupStatus() != ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the relaunched Manual chat never opened its input")
		}
	}
	if _, err := tmux.RunCommand(ctx, "send-keys", "-t", manual.PaneID, "run-bash", "Enter"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if result, err := os.ReadFile(filepath.Join(root, "bash-result")); err == nil && string(result) == "bash-ran" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Bash did not run in the relaunched Manual chat")
		}
	}
	if err := w.stopTmuxChat(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.startMarshalChat(ctx, root); err != nil {
		t.Fatal(err)
	}
	if b := waitForBinding(chatFree); b.SessionID != manual.SessionID || !mfPair(b.Args, "--resume", manual.SessionID) {
		t.Fatal("Manual startup lost a session launched with provider permissions")
	}
	if _, err := w.marshalSettings(ctx, []string{"work-mode", "auto"}); err != nil {
		t.Fatal(err)
	}
	if b := waitForBinding(chatConfined); !marshalChatArgsConfined("claude", b.Args) {
		t.Fatal("switching back to Auto did not restore confinement")
	}
	if _, err := w.marshalSettings(ctx, []string{"work-mode", "manual"}); err != nil {
		t.Fatal(err)
	}
	if b := waitForBinding(chatFree); b.SessionID == manual.SessionID || slices.Contains(b.Args, "--resume") {
		t.Fatal("TUI relaunch in Manual resumed a session that had run confined in Auto")
	}
}
