//go:build linux

package tui

import (
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func setupFakeTmuxWithDeadFile(t *testing.T) (fakeTmuxPath, logFile, deadFile string) {
	t.Helper()
	tempDir := t.TempDir()
	logFile = filepath.Join(tempDir, "tmux_argv.log")
	winFile := filepath.Join(tempDir, "tmux_windows.log")
	deadFile = filepath.Join(tempDir, "tmux_dead.flag")
	fakeTmuxPath = filepath.Join(tempDir, "tmux")

	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
winFile=%q
deadFile=%q
session="${MARSHAL_FAKE_TMUX_SESSION:-test-session}"
control="${MARSHAL_FAKE_TMUX_CONTROL:-marshal}"
composer="$winFile.composer"
case "$1" in
  new-window)
    prev=""
    for a in "$@"; do
      if [ "$prev" = "-n" ]; then
        echo "$a" >> "$winFile"
        case " $* " in
          *" -d "*) ;;
          *) printf '%%s\n' "$a" > "$winFile.selected" ;;
        esac
      fi
      prev="$a"
    done
    case " $* " in *" -P "*) printf '%%%%%%s\n' "$(wc -l < "$winFile")" ;; esac
    exit 0
    ;;
  select-window)
    printf '%%s\n' "$3" > "$winFile.selected"
    exit 0
    ;;
  kill-pane)
    target="$3"
    case "$target" in
      %%*)
        paneIndex="${target#%%}"
        awk -v paneIndex="$paneIndex" 'NR == paneIndex { print ""; next } { print }' "$winFile" > "$winFile.tmp"
        mv "$winFile.tmp" "$winFile"
        ;;
    esac
    exit 0
    ;;
  respawn-window|respawn-pane)
    exit 0
    ;;
  display-message)
    case "$*" in
      *"#{pane_id} #{pane_in_mode} #{pane_dead}"*)
        target="$4"
        dead=0
        if [ -f "$deadFile" ]; then dead=1; fi
        printf '%%s 0 %%s\n' "$target" "$dead"
        exit 0
        ;;
      *"#{pane_height} #{pane_width}"*) printf '40 120\n'; exit 0;;
      *"#{session_id}"*)
        printf '$0\n'
        exit 0
        ;;
      *"#{session_name}:#{window_id}"*)
        target=""
        prev=""
        for a in "$@"; do
          if [ "$prev" = "-t" ]; then target="$a"; fi
          prev="$a"
        done
        case "$target" in
          %%*) printf '%%s:@%%s\n' "$session" "${target#%%}" ;;
          *) printf '%%s:@0\n' "$session" ;;
        esac
        exit 0
        ;;
      *"#{session_name}"*"#{window_name}"*"#{window_id}"*)
        printf '%%s\t%%s\t@0\n' "$session" "$control"
        exit 0
        ;;
      *"#{session_name}"*)
        printf '%%s\n' "$session"
        exit 0
        ;;
      *"#{pane_id}"*)
        # A targeted query must resolve that pane, not default to Marshal.
        target=""
        prev=""
        for a in "$@"; do
          if [ "$prev" = "-t" ]; then target="$a"; fi
          prev="$a"
        done
        case "$target" in
          "") printf '%%%%0\n'; exit 0 ;;
          %%) exit 1 ;;
          %%*[!0-9]*) exit 1 ;;
          %%*) printf '%%s\n' "$target"; exit 0 ;;
          "$control"|*:"$control") printf '%%%%0\n'; exit 0 ;;
        esac
        if [ -f "$winFile" ]; then
          idx=1
          while read -r w; do
            if [ "$target" = "$w" ] || [ "${target#*:}" = "$w" ]; then
              printf '%%%%%%s\n' "$idx"
              exit 0
            fi
            idx=$((idx + 1))
          done < "$winFile"
        fi
        exit 1
        ;;
      *"#{pane_pid}"*)
        # The PID list-panes reports for the same pane (%%0 is 100, %%N is
        # 100+N), as a real server answers: an agent record keeps the pane's
        # PID, and reattaching adopts only a pane whose PID still matches.
        target=""
        prev=""
        for a in "$@"; do
          if [ "$prev" = "-t" ]; then target="$a"; fi
          prev="$a"
        done
        case "$target" in
          %%|%%*[!0-9]*) printf '100\n' ;;
          %%*) printf '%%s\n' "$((100 + ${target#%%}))" ;;
          *) printf '100\n' ;;
        esac
        exit 0
        ;;
      *"#{pane_dead}"*)
        if [ -f "$deadFile" ]; then
          printf '1 0\n'
        else
          printf '0 0\n'
        fi
        exit 0
        ;;
    esac
    exit 0
    ;;
  list-panes)
    printf '%%%%0\t@0\t%%s\t100\t0\t0\t0\n' "$control"
    if [ -f "$winFile" ]; then
      idx=1
      while read -r w; do
        if [ -n "$w" ]; then
          printf '%%%%%%s\t@%%s\t%%s\t%%s\t0\t0\t0\n' "$idx" "$idx" "$w" "$((100 + idx))"
        fi
        idx=$((idx + 1))
      done < "$winFile"
    fi
    exit 0
    ;;
  list-windows)
    printf '%%s\n' "$control"
    if [ -f "$winFile" ]; then
      cat "$winFile"
    fi
    exit 0
    ;;
  set-buffer)
    if [ "$MARSHAL_FAKE_TMUX_COMPOSER" = 1 ]; then
      for a in "$@"; do text="$a"; done
      printf '%%s' "$text" > "$composer.buffer"
    fi
    exit 0
    ;;
  paste-buffer)
    if [ "$MARSHAL_FAKE_TMUX_COMPOSER" = 1 ]; then cp "$composer.buffer" "$composer"; fi
    exit 0
    ;;
  send-keys)
    if [ "$MARSHAL_FAKE_TMUX_COMPOSER" = 1 ]; then rm -f "$composer"; fi
    exit 0
    ;;
  capture-pane)
    if [ "$MARSHAL_FAKE_TMUX_COMPOSER" = 1 ]; then
      printf '> '
      if [ -f "$composer" ]; then cat "$composer"; fi
      printf '\n'
      exit 0
    fi
    printf 'Recorded agent output evidence line 1\nRecorded agent output evidence line 2\n'
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, logFile, winFile, deadFile)

	if err := os.WriteFile(fakeTmuxPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	tmux.SetBinaryPath(fakeTmuxPath)
	restoreAuth := SetAuthPreflightForTest(func(context.Context, string, string, []string) error {
		return nil
	})
	t.Cleanup(func() {
		restoreAuth()
		tmux.ResetBinaryPath()
	})
	return fakeTmuxPath, logFile, deadFile
}

func setupFakeTmux(t *testing.T) (fakeTmuxPath, logFile string) {
	fakeTmuxPath, logFile, _ = setupFakeTmuxWithDeadFile(t)
	return fakeTmuxPath, logFile
}

func TestTmuxNativeAgentOpenAndSwitch(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")

	workDir := t.TempDir()
	ws := NewWorkspace(nil, "test-proj", "test-session")
	ws.workDir = workDir
	cleanupTmuxWorkspace(t, ws)
	ws.tmuxSession = fixtureTmuxNamespace(t, workDir)
	ws.InitTmux(workDir)

	ctx := context.Background()

	// 1. Open Codex in tmux
	msg, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, "codex", "Codex", workDir, "echo", []string{"hello"}, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("runNativeAgentInTmux failed: %v", err)
	}
	if !strings.Contains(msg, "Opened native Codex in tmux window") {
		t.Fatalf("unexpected message: %s", msg)
	}
	if !strings.Contains(msg, "F11 to return to MARSHAL") {
		t.Fatalf("message should mention F11 return: %s", msg)
	}

	codexWin := tmux.WindowName("codex", workDir)
	ws.tmuxMu.Lock()
	codex := copyAgentLocked(ws.tmuxActiveWins["codex"])
	ws.tmuxMu.Unlock()

	logBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logBytes)

	// Verify new-window, enabled input, selection, and F7/F11 bindings.
	if !strings.Contains(logStr, "new-window -d -t "+ws.tmuxSession+" -n "+codexWin) {
		t.Fatalf("missing new-window call:\n%s", logStr)
	}
	if !strings.Contains(logStr, "select-pane -t "+codex.paneID+" -e") {
		t.Fatalf("missing input-enabled select-pane -e call:\n%s", logStr)
	}
	if !strings.Contains(logStr, "select-window -t "+ws.tmuxSession+":"+codex.windowID) {
		t.Fatalf("missing select-window call:\n%s", logStr)
	}
	if !strings.Contains(logStr, "bind-key -T "+statepath.Name+"-keys-"+tmux.ProjectHash(workDir)+" F7 if-shell -F") {
		t.Fatalf("missing F7 bind-key call:\n%s", logStr)
	}
	if !strings.Contains(logStr, "bind-key -T "+statepath.Name+"-keys-"+tmux.ProjectHash(workDir)+" F11 if-shell -F") {
		t.Fatalf("missing F11 bind-key call:\n%s", logStr)
	}

	// A requested operation must never become navigation to the composer.
	refusal, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, "codex", "Codex", workDir, "echo", []string{"review", "--help"}, nil, nil, nil, nil, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Nothing was run") || !strings.Contains(err.Error(), "--help") || refusal != "" {
		t.Fatalf("operation silently discarded: %q %v", refusal, err)
	}
	// Bare navigation preserves the surviving session.
	switchMsg, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, "codex", "Codex", workDir, "echo", nil, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("second runNativeAgentInTmux failed: %v", err)
	}
	if !strings.Contains(switchMsg, "Switched to active Codex session") {
		t.Fatalf("expected switch message, got: %s", switchMsg)
	}
	if !strings.Contains(switchMsg, "continues running") {
		t.Fatalf("expected mention that session continues running: %s", switchMsg)
	}
}

func TestMarshalChatSurvivingPaneProvider(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider string
		label    string
		mismatch bool
	}{
		{name: "mismatch", provider: "antigravity", label: "Antigravity", mismatch: true},
		{name: "matching", provider: "codex", label: "Codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, logFile := setupFakeTmux(t)
			root := t.TempDir()
			ws := NewWorkspace(nil, "project", "test-session")
			ws.workDir = root
			ws.tmuxSession = fixtureTmuxNamespace(t, ws.providerRoot())
			window := tmux.ChatWindowName(root)
			ctx := context.Background()
			if err := tmux.NewWindow(ctx, ws.tmuxSession, window, root, nil, []string{"echo", "chat"}); err != nil {
				t.Fatal(err)
			}
			cancelled := false
			chat := &activeTmuxAgent{
				id: "marshal-chat", role: "marshal-chat", provider: "codex",
				label: "Marshal Chat (Codex)", window: window, paneID: "%1",
				cancel: func() { cancelled = true },
			}
			ws.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": chat}
			if err := os.WriteFile(logFile, nil, 0600); err != nil {
				t.Fatal(err)
			}

			msg, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, tc.provider, tc.label, root, "echo", nil, nil, nil, nil, nil, nil, nil, nil, true)
			if tc.mismatch {
				if err == nil || msg != "" {
					t.Fatalf("mismatch must refuse reuse, got message %q, error %v", msg, err)
				}
				for _, want := range []string{"Marshal chat is still running codex", "To switch to antigravity", "/marshal model agy"} {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("mismatch error %q missing %q", err, want)
					}
				}
			} else if err != nil || !strings.Contains(msg, "Switched to active Marshal Chat (Codex) session") {
				t.Fatalf("matching provider must reuse chat, got message %q, error %v", msg, err)
			}
			if cancelled || ws.tmuxActiveWins["marshal-chat"] != chat || chat.provider != "codex" || chat.label != "Marshal Chat (Codex)" {
				t.Fatal("surviving chat was cancelled, replaced or relabelled")
			}
			data, err := os.ReadFile(logFile)
			if err != nil {
				t.Fatal(err)
			}
			log := "\n" + string(data)
			for _, forbidden := range []string{"new-window", "kill-pane", "kill-window", "respawn-window", "respawn-pane"} {
				if strings.Contains(log, "\n"+forbidden+" ") {
					t.Fatalf("chat reuse issued %s:\n%s", forbidden, data)
				}
			}
			selected := strings.Contains(log, "\nselect-window -t "+ws.tmuxSession+":@1\n")
			if selected == tc.mismatch || (tc.mismatch && strings.Contains(log, "\nselect-pane ")) {
				t.Fatalf("unexpected selection for mismatch=%v:\n%s", tc.mismatch, data)
			}
		})
	}
}

func TestTmuxViewCommands(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")

	workDir := t.TempDir()
	ws := NewWorkspace(nil, "test-proj", "test-session")
	ws.workDir = workDir
	cleanupTmuxWorkspace(t, ws)
	ws.tmuxSession = fixtureTmuxNamespace(t, workDir)
	ws.InitTmux(workDir)
	ctx := context.Background()

	// Launch a dummy worker
	_, err := ws.runNativeAgentInTmux(ctx, nativeLaunchAutomated, "claude", "Claude", workDir, "echo", []string{"hello"}, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	ws.tmuxMu.Lock()
	claude := copyAgentLocked(ws.tmuxActiveWins["claude"])
	ws.tmuxMu.Unlock()

	// Test /view focus
	resp, err := ws.handleViewCommand(ctx, []string{"focus"})
	if err != nil || !strings.Contains(resp, "focus") {
		t.Fatalf("/view focus failed: %s, err=%v", resp, err)
	}

	// Test /view side-by-side
	resp, err = ws.handleViewCommand(ctx, []string{"side-by-side"})
	if err != nil || !strings.Contains(resp, "side-by-side") {
		t.Fatalf("/view side-by-side failed: %s, err=%v", resp, err)
	}

	// Test /view worker
	resp, err = ws.handleViewCommand(ctx, []string{"worker"})
	if err != nil || !strings.Contains(resp, "active worker") {
		t.Fatalf("/view worker failed: %s, err=%v", resp, err)
	}

	// Test /view show claude
	resp, err = ws.handleViewCommand(ctx, []string{"show", "claude"})
	if err != nil || !strings.Contains(resp, "showing Claude") {
		t.Fatalf("/view show claude failed: %s, err=%v", resp, err)
	}

	// Test /view hide
	resp, err = ws.handleViewCommand(ctx, []string{"hide"})
	if err != nil || !strings.Contains(resp, "hidden other panes") {
		t.Fatalf("/view hide failed: %s, err=%v", resp, err)
	}

	// Test /view follow
	resp, err = ws.handleViewCommand(ctx, []string{"follow"})
	if err != nil || !strings.Contains(resp, "follow-active is now true") {
		t.Fatalf("/view follow failed: %s, err=%v", resp, err)
	}

	// Test /view readonly
	resp, err = ws.handleViewCommand(ctx, []string{"readonly"})
	if err != nil || !strings.Contains(resp, "view-only") {
		t.Fatalf("/view readonly failed: %s, err=%v", resp, err)
	}

	// Test /takeover
	resp, err = ws.handleTakeoverCommand(ctx)
	if err != nil || !strings.Contains(resp, "input enabled") {
		t.Fatalf("/takeover failed: %s, err=%v", resp, err)
	}

	logBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logBytes)
	if !strings.Contains(logStr, "select-window -t "+ws.tmuxSession+":"+claude.windowID) {
		t.Fatalf("missing select-window in log:\n%s", logStr)
	}
	if !strings.Contains(logStr, "join-pane -h -s ") {
		t.Fatalf("missing join-pane in log:\n%s", logStr)
	}
	if !strings.Contains(logStr, "break-pane -s ") {
		t.Fatalf("missing break-pane in log:\n%s", logStr)
	}
	if !strings.Contains(logStr, "-e") {
		t.Fatalf("missing select-pane -e in log:\n%s", logStr)
	}
}

func TestStopAllWorkersPreservesMarshal(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")

	workDir := t.TempDir()
	ws := NewWorkspace(nil, "test-proj", "test-session")
	ws.workDir = workDir
	cleanupTmuxWorkspace(t, ws)
	ws.tmuxSession = fixtureTmuxNamespace(t, workDir)
	ws.InitTmux(workDir)
	ctx := context.Background()

	// Launch two workers
	if _, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, "codex", "Codex", workDir, "echo", []string{"hello"}, nil, nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, "claude", "Claude", workDir, "echo", []string{"hello"}, nil, nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	ws.tmuxMu.Lock()
	codexPane := ws.tmuxActiveWins["codex"].paneID
	claudePane := ws.tmuxActiveWins["claude"].paneID
	ws.tmuxMu.Unlock()

	// Stop all workers
	resp := ws.StopAllWorkers(ctx)
	if !strings.Contains(resp, "Stopped all worker sessions") {
		t.Fatalf("unexpected StopAllWorkers response: %s", resp)
	}
	if !strings.Contains(resp, "MARSHAL remains active") {
		t.Fatalf("expected mention that MARSHAL remains active: %s", resp)
	}

	logBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logBytes)

	// Both worker windows must be killed
	if !strings.Contains(logStr, "kill-pane -t "+codexPane) {
		t.Fatalf("codex window was not killed:\n%s", logStr)
	}
	if !strings.Contains(logStr, "kill-pane -t "+claudePane) {
		t.Fatalf("claude window was not killed:\n%s", logStr)
	}
	// Marshal window MUST NOT be killed!
	for _, line := range strings.Split(logStr, "\n") {
		if strings.TrimSpace(line) == "kill-window -t marshal" {
			t.Fatalf("marshal window was killed:\n%s", logStr)
		}
	}

	// Verify evidence was saved for both workers
	evidenceDir := filepath.Join(workDir, statepath.DirName, "evidence")
	codexLatest := filepath.Join(evidenceDir, "codex-latest.txt")
	claudeLatest := filepath.Join(evidenceDir, "claude-latest.txt")

	if _, err := os.Stat(codexLatest); err != nil {
		t.Fatalf("codex evidence was not saved: %v", err)
	}
	if _, err := os.Stat(claudeLatest); err != nil {
		t.Fatalf("claude evidence was not saved: %v", err)
	}
}

func TestStopAllWorkersPreservesMarshalChat(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")

	workDir := t.TempDir()
	ws := NewWorkspace(nil, "test-proj", "test-session")
	ws.workDir = workDir
	cleanupTmuxWorkspace(t, ws)
	ws.tmuxSession = fixtureTmuxNamespace(t, workDir)
	ws.InitTmux(workDir)
	ctx := context.Background()

	// 1. Launch a regular worker (isChat = false)
	if _, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, "claude", "Claude", workDir, "echo", []string{"hello"}, nil, nil, nil, nil, nil, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	ws.tmuxMu.Lock()
	claudePane := ws.tmuxActiveWins["claude"].paneID
	ws.tmuxMu.Unlock()

	// 2. Open the Marshal planning chat (isChat = true) with the provider
	// InitTmux already started it with; a different provider is refused.
	if _, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, "codex", "Codex", workDir, "echo", []string{"planning"}, nil, nil, nil, nil, nil, nil, nil, true); err != nil {
		t.Fatal(err)
	}
	chatWin := tmux.ChatWindowName(workDir)

	ws.tmuxMu.Lock()
	if _, ok := ws.tmuxActiveWins["claude"]; !ok {
		t.Fatal("claude worker missing from active wins")
	}
	if _, ok := ws.tmuxActiveWins["marshal-chat"]; !ok {
		t.Fatal("marshal-chat missing from active wins")
	}
	ws.tmuxMu.Unlock()

	// 3. Stop all workers
	resp := ws.StopAllWorkers(ctx)
	if !strings.Contains(resp, "Stopped all worker sessions") {
		t.Fatalf("unexpected StopAllWorkers response: %s", resp)
	}

	ws.tmuxMu.Lock()
	// Worker must be deleted
	if _, ok := ws.tmuxActiveWins["claude"]; ok {
		t.Fatal("claude worker was NOT removed from active wins")
	}
	// Marshal chat MUST SURVIVE!
	chatAgent, ok := ws.tmuxActiveWins["marshal-chat"]
	if !ok || chatAgent == nil {
		t.Fatal("marshal-chat was killed by StopAllWorkers!")
	}
	if chatAgent.role != "marshal-chat" {
		t.Fatalf("marshal-chat role altered: %s", chatAgent.role)
	}
	ws.tmuxMu.Unlock()

	logBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logBytes)

	// Worker window killed
	if !strings.Contains(logStr, "kill-pane -t "+claudePane) {
		t.Fatalf("claude window was not killed:\n%s", logStr)
	}
	// Marshal chat window MUST NOT be killed!
	if strings.Contains(logStr, "kill-window -t "+chatWin) {
		t.Fatalf("marshal-chat window was killed by StopAllWorkers:\n%s", logStr)
	}
}

func TestJoinPanePreservesWorkerIdentityAndMonitoring(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")

	workDir := t.TempDir()
	ws := NewWorkspace(nil, "test-proj", "test-session")
	ws.workDir = workDir
	cleanupTmuxWorkspace(t, ws)
	ws.tmuxSession = fixtureTmuxNamespace(t, workDir)
	ws.InitTmux(workDir)
	ctx := context.Background()

	// Launch worker
	if _, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, "claude", "Claude", workDir, "echo", []string{"hello"}, nil, nil, nil, nil, nil, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	claudeWin := tmux.WindowName("claude", workDir)

	ws.tmuxMu.Lock()
	agent, ok := ws.tmuxActiveWins["claude"]
	if !ok {
		t.Fatal("claude worker missing")
	}
	if agent.window != claudeWin {
		t.Fatalf("window mismatch: %s vs %s", agent.window, claudeWin)
	}
	origPaneID := agent.paneID
	ws.tmuxMu.Unlock()

	// Test side-by-side view (join-pane)
	resp, err := ws.handleViewCommand(ctx, []string{"side-by-side"})
	if err != nil || !strings.Contains(resp, "side-by-side") {
		t.Fatalf("/view side-by-side failed: %s, err=%v", resp, err)
	}

	ws.tmuxMu.Lock()
	if !agent.isJoined {
		t.Fatal("expected agent.isJoined to be true")
	}
	if agent.paneID != origPaneID {
		t.Fatalf("paneID changed after join: %s vs %s", agent.paneID, origPaneID)
	}
	ws.tmuxMu.Unlock()

	// Test hide (break-pane back)
	resp, err = ws.handleViewCommand(ctx, []string{"hide"})
	if err != nil || !strings.Contains(resp, "hidden") {
		t.Fatalf("/view hide failed: %s, err=%v", resp, err)
	}

	ws.tmuxMu.Lock()
	if agent.isJoined {
		t.Fatal("expected agent.isJoined to be false after hide")
	}
	ws.tmuxMu.Unlock()

	logBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logBytes)

	if !strings.Contains(logStr, "join-pane -h -s ") {
		t.Fatalf("missing join-pane in log:\n%s", logStr)
	}
	if !strings.Contains(logStr, "break-pane -s ") {
		t.Fatalf("missing break-pane in log:\n%s", logStr)
	}
}

func TestSurvivorAdoptionOnReattach(t *testing.T) {
	tempDir := t.TempDir()
	logFile := filepath.Join(tempDir, "tmux_argv.log")
	winFile := filepath.Join(tempDir, "tmux_windows.log")
	fakeTmuxPath := filepath.Join(tempDir, "tmux")

	workDir := t.TempDir()
	session := fixtureTmuxNamespace(t, workDir)
	hash := tmux.ProjectHash(workDir)
	claudeWin := fmt.Sprintf("marshal-claude-%s", hash)
	chatWin := fmt.Sprintf("marshal-chat-%s", hash)

	// Write surviving windows into winFile
	_ = os.WriteFile(winFile, []byte(claudeWin+"\n"+chatWin+"\n"), 0o644)

	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
winFile=%q
session="$MARSHAL_FAKE_TMUX_SESSION"
control="$MARSHAL_FAKE_TMUX_CONTROL"
case "$1" in
  display-message)
    case "$*" in
      *"#{pane_height} #{pane_width}"*) printf '40 120\n'; exit 0;;
      *"#{session_name}"*"#{window_name}"*"#{window_id}"*)
        printf '%%s\t%%s\t@0\n' "$session" "$control"
        exit 0
        ;;
      *"#{session_name}"*)
        printf '%%s\n' "$session"
        exit 0
        ;;
      *"#{pane_id}"*)
        printf '%%%%0\n'
        exit 0
        ;;
      *"#{pane_dead}"*)
        printf '0\n'
        exit 0
        ;;
    esac
    exit 0
    ;;
  list-panes)
    printf '%%%%0\t@0\tmarshal\t100\t0\t0\t0\n'
    printf '%%%%1\t@1\t%s\t101\t0\t0\t0\n'
    printf '%%%%2\t@2\t%s\t102\t0\t0\t0\n'
    exit 0
    ;;
  list-windows)
    printf 'marshal\n%s\n%s\n'
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, logFile, winFile, claudeWin, chatWin, claudeWin, chatWin)

	if err := os.WriteFile(fakeTmuxPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	tmux.SetBinaryPath(fakeTmuxPath)
	defer tmux.ResetBinaryPath()
	t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error {
		return nil
	}))

	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")

	ws := NewWorkspace(nil, "test-proj", "test-session")
	ws.workDir = workDir
	if err := saveAgentRecord(workDir, session, &activeTmuxAgent{id: "claude", role: "worker", provider: "claude", window: claudeWin, paneID: "%1"}); err != nil {
		t.Fatal(err)
	}
	if err := saveAgentRecord(workDir, session, &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", window: chatWin, paneID: "%2"}); err != nil {
		t.Fatal(err)
	}
	if err := saveChatBinding(workDir, chatBinding{Provider: "codex", Binary: "codex", Args: confinedChatArgs(t, ws, "codex", workDir)}); err != nil {
		t.Fatal(err)
	}
	cleanupTmuxWorkspace(t, ws)
	ws.tmuxSession = fixtureTmuxNamespace(t, workDir)
	ws.InitTmux(workDir)

	ws.tmuxMu.Lock()
	defer ws.tmuxMu.Unlock()

	// Verify both survivors were adopted
	worker, hasWorker := ws.tmuxActiveWins["claude"]
	if !hasWorker || worker == nil {
		t.Fatal("surviving claude worker was not adopted")
	}
	if worker.role != "worker" || worker.window != claudeWin {
		t.Fatalf("worker improperly adopted: %+v", worker)
	}

	chat, hasChat := ws.tmuxActiveWins["marshal-chat"]
	if !hasChat || chat == nil {
		t.Fatal("surviving marshal-chat was not adopted")
	}
	if chat.role != "marshal-chat" || chat.window != chatWin {
		t.Fatalf("chat improperly adopted: %+v", chat)
	}
}

type testMockDriver struct{}

func (m *testMockDriver) Mode() marshal.WorkerMode {
	return marshal.Native
}

func (m *testMockDriver) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	req.Brief = "task"
	req.Task.BaseCommit = "base"
	n := driver.Native{Binary: "/bin/sh", Args: func(driver.Request) []string { return []string{"-c", "echo test; sleep 30"} }, Parse: func([]byte) []marshal.CommandRecord { return nil }}
	return n.Launch(ctx, req)
}

func (m *testMockDriver) Wait(ctx context.Context, h *driver.Handle) (marshal.HandIn, error) {
	return marshal.HandIn{}, nil
}

func (m *testMockDriver) Cancel(h *driver.Handle) error {
	return (driver.Native{}).Cancel(h)
}

func TestDispatchedTaskWorkersTrackedAndStopped(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")

	workDir := t.TempDir()
	ws := NewWorkspace(nil, "test-proj", "test-session")
	ws.workDir = workDir
	cleanupTmuxWorkspace(t, ws)
	ws.tmuxSession = fixtureTmuxNamespace(t, workDir)
	ws.InitTmux(workDir)
	ctx := context.Background()

	taskDrv := &tmuxTaskDriver{
		inner: &testMockDriver{},
		w:     ws,
	}

	req := driver.Request{
		Task: marshal.Task{
			PlanTaskID: "task-99",
			Worker:     "claude",
		},
		Worktree: workDir,
	}

	h, err := taskDrv.Launch(ctx, req)
	if err != nil {
		t.Fatalf("launch failed: %v", err)
	}
	if h == nil {
		t.Fatal("expected handle")
	}

	ws.tmuxMu.Lock()
	agent, ok := ws.tmuxActiveWins["task-task-99"]
	if !ok || agent == nil {
		t.Fatal("task worker was not tracked in tmuxActiveWins")
	}
	if agent.role != "task" {
		t.Fatalf("expected role 'task', got %q", agent.role)
	}
	if agent.taskID != "task-99" {
		t.Fatalf("expected taskID 'task-99', got %q", agent.taskID)
	}
	paneID := agent.paneID
	ws.tmuxMu.Unlock()

	// Stopping all workers should kill task workers as well
	resp := ws.StopAllWorkers(ctx)
	if !strings.Contains(resp, "Stopped all worker sessions") {
		t.Fatalf("unexpected StopAllWorkers response: %s", resp)
	}

	ws.tmuxMu.Lock()
	if _, ok := ws.tmuxActiveWins["task-task-99"]; ok {
		t.Fatal("task worker was NOT removed by StopAllWorkers")
	}
	ws.tmuxMu.Unlock()

	logBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logBytes)

	if !strings.Contains(logStr, "kill-pane -t "+paneID) {
		t.Fatalf("task window was not killed:\n%s", logStr)
	}
}

func TestF2TaskWindowRunsRealWorker(t *testing.T) {
	w := realTmuxWorkspace(t)
	d := &tmuxTaskDriver{w: w, inner: driver.Native{Provider: "test", Binary: "/bin/sh", Args: func(driver.Request) []string {
		return []string{"-c", "echo Recorded agent output evidence; read answer; echo fake-action:$answer"}
	}, Parse: func(data []byte) []marshal.CommandRecord {
		return []marshal.CommandRecord{{Command: "fake-action", Output: string(data)}}
	}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h, err := d.Launch(ctx, realTaskRequest(t, w, "task-f2"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Cancel(h)
	w.tmuxMu.Lock()
	agent := w.tmuxActiveWins["task-task-f2"]
	w.tmuxMu.Unlock()
	if agent == nil || agent.role != "task" || !agent.readOnly || agent.paneID == "" {
		t.Fatalf("invalid task terminal: %+v", agent)
	}
	_, err = w.handleTakeoverCommand(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if agent.readOnly {
		t.Fatal("takeover did not enable input")
	}
	if _, err = tmux.RunCommand(ctx, "send-keys", "-t", agent.paneID, "success", "Enter"); err != nil {
		t.Fatal(err)
	}
	handin, err := d.Wait(ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	if len(handin.RuntimeObserved) == 0 || !strings.Contains(handin.RuntimeObserved[0].Command, "/bin/sh") || !strings.Contains(handin.RuntimeObserved[0].Output, "Recorded agent output evidence") {
		t.Fatalf("missing real worker observations: %+v", handin)
	}
	if len(handin.WorkerReported) == 0 || handin.WorkerReported[0].Command != "fake-action" || !strings.Contains(handin.WorkerReported[0].Output, "fake-action:success") {
		t.Fatalf("missing parsed real worker output: %+v", handin)
	}
	evidence, err := os.ReadFile(filepath.Join(w.workDir, statepath.DirName, "evidence", "task-task-f2-latest.txt"))
	if err != nil || !strings.Contains(string(evidence), "Recorded agent output evidence") {
		t.Fatalf("missing terminal evidence: %q %v", evidence, err)
	}
	w.tmuxMu.Lock()
	_, exists := w.tmuxActiveWins["task-task-f2"]
	w.tmuxMu.Unlock()
	if exists {
		t.Fatal("completed task remains registered")
	}
	panes, err := tmux.ListPanes(ctx, w.tmuxSession)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range panes {
		if p.PaneID == agent.paneID {
			t.Fatal("completed terminal was not removed")
		}
	}
}

// readyForChatAtLaunch gives w what the Marshal chat's start at launch needs
// today: a project runtime with a checked strong model of provider (v0.9.13;
// "The planner also requires a strong model unless you choose a specific
// one"), the CLI attaches the runtime before InitTmux (cli/tui_cli.go);
// provider as the project's Marshal; and the work mode chosen, since a new
// project's chat waits for that choice (afterWorkModeChoice). w.workDir
// becomes the runtime's project root, so the chat, its window and its records
// share one root. It returns that root.
func readyForChatAtLaunch(t *testing.T, w *Workspace, provider string) string {
	t.Helper()
	stubRoleModels(t, w, provider)
	chooseWorkModeForTest(t, w)
	root := w.providerRoot()
	w.workDir = root
	if err := saveDefaultProvider(root, provider); err != nil {
		t.Fatal(err)
	}
	return root
}

// Monitors must finish before temporary files and the process-global fake tmux
// binary are removed or replaced by the next test's private server.
func cleanupTmuxWorkspace(t *testing.T, w *Workspace) {
	t.Helper()
	t.Cleanup(func() {
		m := w.marshalSession()
		m.mu.Lock()
		cancelDraft, draftDone := m.draftCancel, m.draftDone
		m.mu.Unlock()
		if cancelDraft != nil {
			cancelDraft()
		}
		if draftDone != nil {
			<-draftDone
		}
		w.tmuxMu.Lock()
		agents := make([]*activeTmuxAgent, 0, len(w.tmuxActiveWins))
		for _, a := range w.tmuxActiveWins {
			agents = append(agents, copyAgentLocked(a))
		}
		w.tmuxMu.Unlock()
		for _, a := range agents {
			if a.cancel != nil {
				a.cancel()
			}
			if a.handle != nil && a.driver != nil {
				_ = a.driver.Cancel(a.handle)
			}
		}
		w.tmuxMonitors.Wait()
	})
}

func TestAutomaticChatLaunchDoesNotSelectNewWindow(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-test/default,1,0")
	ws := NewWorkspace(nil, "project", "session")
	ws.workDir = t.TempDir()
	ws.tmuxPath, _ = tmux.FindBinary()
	ws.tmuxSession, ws.tmuxMarshalWin = fixtureTmuxNamespace(t, ws.providerRoot()), statepath.Name
	cleanupTmuxWorkspace(t, ws)
	ctx := context.WithValue(context.Background(), tmuxBackgroundLaunchKey{}, true)
	if _, err := ws.runNativeAgentInTmux(ctx, nativeLaunchOperator, "codex", "Codex", ws.workDir, "echo", nil, nil, nil, nil, nil, nil, nil, nil, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains("\n"+string(data), "\nselect-window ") {
		t.Fatalf("automatic chat selected a window:\n%s", data)
	}
	if !strings.Contains(string(data), "new-window -d -t "+ws.tmuxSession+" -n "+tmux.ChatWindowName(ws.workDir)) {
		t.Fatalf("chat was not opened detached:\n%s", data)
	}
}

func fixtureTmuxNamespace(t *testing.T, root string) string {
	t.Helper()
	session := "test-session"
	if editionExtreme {
		session = tmux.SessionName(root)
	}
	t.Setenv("MARSHAL_FAKE_TMUX_SESSION", session)
	t.Setenv("MARSHAL_FAKE_TMUX_CONTROL", statepath.Name)
	return session
}

func TestTmuxNotesArePlain(t *testing.T) {
	for _, note := range []struct {
		name string
		text string
	}{
		{"tmuxForeignSessionNote", tmuxForeignSessionNote},
		{"tmuxStateRefusedNote", tmuxStateRefusedNote},
	} {
		for _, banned := range []string{"namespace", "dedicated", "/marshal"} {
			if strings.Contains(note.text, banned) {
				t.Errorf("%s must not contain %q: %q", note.name, banned, note.text)
			}
		}
	}
	if !strings.Contains(tmuxForeignSessionNote, "Ctrl+C") {
		t.Errorf("tmuxForeignSessionNote must mention Ctrl+C: %q", tmuxForeignSessionNote)
	}
}
