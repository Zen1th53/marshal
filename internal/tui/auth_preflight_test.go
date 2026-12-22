//go:build linux

package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func assertFrameParticipantState(t *testing.T, renderedPlain, agentID, wantState string) {
	t.Helper()
	pattern := regexp.MustCompile(`(?m)^\s*\S+\s+` + regexp.QuoteMeta(agentID) + `\s+` + regexp.QuoteMeta(wantState) + `\s*$`)
	if !pattern.MatchString(renderedPlain) {
		t.Fatalf("expected %s to render as %s in frame:\n%s", agentID, wantState, renderedPlain)
	}
}

func renderPlainFrame(ws *Workspace) string {
	state := ws.GetUIState()
	ws.mu.RLock()
	th := ws.theme
	workDir := ws.workDir
	ws.mu.RUnlock()
	frame := BuildFrame(state, th, workDir, ws.composer, nil, 120, 40)
	var all []string
	all = append(all, frame.Header...)
	all = append(all, frame.Body...)
	all = append(all, frame.Status)
	return StripANSI(strings.Join(all, "\n"))
}

func TestAuthPreflightDefaultProbeBehavior(t *testing.T) {
	t.Cleanup(SetAuthPreflightForTest(nil))

	binDir := t.TempDir()
	invocations := filepath.Join(t.TempDir(), "invocations.log")
	t.Setenv("PATH", binDir+":/bin:/usr/bin")
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	InvalidateProbeCache()
	t.Cleanup(InvalidateProbeCache)

	// Providers without a side-effect-free CLI status command must never be invoked.
	for _, name := range []string{"claude", "opencode", "agy"} {
		script := fmt.Sprintf("#!/bin/sh\necho '%s:$*' >> %q\nexit 1\n", name, invocations)
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, provider := range []string{"claude", "opencode", "agy", "antigravity"} {
		if err := defaultAuthPreflight(context.Background(), provider, "", nil); err != nil {
			t.Fatalf("provider %s should skip CLI preflight, got %v", provider, err)
		}
	}
	if data, err := os.ReadFile(invocations); err == nil && len(data) > 0 {
		t.Fatalf("unexpected CLI calls for non-preflight providers: %s", data)
	}

	// 1. Codex exits non-zero on `codex login status` -> not signed in.
	codexPath := filepath.Join(binDir, "codex")
	loggedOutScript := fmt.Sprintf("#!/bin/sh\necho \"codex:$*\" >> %q\nif [ \"$1\" = \"login\" ] && [ \"$2\" = \"status\" ]; then\n  echo 'Not logged in' >&2\n  exit 1\nfi\nexit 0\n", invocations)
	if err := os.WriteFile(codexPath, []byte(loggedOutScript), 0o755); err != nil {
		t.Fatal(err)
	}
	err := defaultAuthPreflight(context.Background(), "codex", codexPath, []string{"CODEX_HOME=" + t.TempDir()})
	if err == nil || err.Error() != "Codex is not signed in - run `codex login`" {
		t.Fatalf("expected signed-out message, got %v", err)
	}
	logged, readErr := os.ReadFile(invocations)
	if readErr != nil || strings.TrimSpace(string(logged)) != "codex:login status" {
		t.Fatalf("unexpected codex preflight argv: %q (%v)", logged, readErr)
	}

	// 2. Codex exits 0 on `codex login status` -> signed in.
	signedInScript := "#!/bin/sh\nif [ \"$1\" = \"login\" ] && [ \"$2\" = \"status\" ]; then\n  echo 'Logged in using ChatGPT'\n  exit 0\nfi\nexit 1\n"
	if err := os.WriteFile(codexPath, []byte(signedInScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := defaultAuthPreflight(context.Background(), "codex", codexPath, nil); err != nil {
		t.Fatalf("expected signed-in preflight to pass, got %v", err)
	}

	// 3. Hung process during preflight stays bounded (~2s) and does not hang MARSHAL.
	hungScript := "#!/bin/sh\nwhile :; do sleep 1; done\n"
	if err := os.WriteFile(codexPath, []byte(hungScript), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := defaultAuthPreflight(context.Background(), "codex", codexPath, nil); err != nil {
		t.Fatalf("timed-out unresponsive stub without auth output should be inconclusive, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("preflight was not bounded: took %s", elapsed)
	}
}

func TestAuthPreflightBlocksMarshalChatAndMarksProviderUnavailable(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")

	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte("#!/bin/sh\necho 'codex 0.100.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	InvalidateProbeCache()
	t.Cleanup(InvalidateProbeCache)

	var preflightCalls atomic.Int32
	t.Cleanup(SetAuthPreflightForTest(func(ctx context.Context, provider, binary string, env []string) error {
		preflightCalls.Add(1)
		if canonicalAuthProvider(provider) == "codex" {
			return ErrProviderNotSignedIn
		}
		return nil
	}))

	ws := NewWorkspace(nil, "test-proj", "auth-chat-session")
	// The start at launch needs a checked strong model and a chosen work
	// mode (readyForChatAtLaunch); only the sign-in check fails here.
	workDir := readyForChatAtLaunch(t, ws, "codex")
	_ = fixtureTmuxNamespace(t, workDir)
	cleanupTmuxWorkspace(t, ws)

	// Ensure codex starts IDLE before preflight fails.
	initialRendered := renderPlainFrame(ws)
	assertFrameParticipantState(t, initialRendered, "codex", "IDLE")

	// 1. Automatic Marshal chat launch on InitTmux must not open a window.
	readyLaunch(ws)
	ws.InitTmux(workDir)
	if preflightCalls.Load() == 0 {
		t.Fatal("expected auth preflight to run before starting Marshal chat")
	}
	ws.tmuxMu.Lock()
	_, chatExists := ws.tmuxActiveWins["marshal-chat"]
	alert := ws.tmuxAlerts["auth:codex"]
	ws.tmuxMu.Unlock()
	if chatExists {
		t.Fatal("marshal-chat window was registered despite failed auth preflight")
	}
	if alert != "codex: not signed in" {
		t.Fatalf("expected tmux auth alert, got %q", alert)
	}

	logBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	chatWin := tmux.ChatWindowName(workDir)
	if strings.Contains(string(logBytes), "new-window") && strings.Contains(string(logBytes), chatWin) {
		t.Fatalf("marshal-chat tmux window was opened despite failed preflight:\n%s", logBytes)
	}

	// 2. TUI frame shows clear auth message and marks codex UNAVAILABLE rather than IDLE,
	// including after RefreshState and even if LastOutput is replaced by another command.
	_ = ws.RefreshState(context.Background())
	rendered := renderPlainFrame(ws)
	if !strings.Contains(rendered, "Codex is not signed in - run `codex login`") {
		t.Fatalf("missing auth message in rendered frame:\n%s", rendered)
	}
	assertFrameParticipantState(t, rendered, "codex", "UNAVAILABLE")

	ws.mu.Lock()
	ws.state.LastCommand = "/status"
	ws.state.LastOutput = "Status checked."
	ws.mu.Unlock()
	renderedAfterOtherCmd := renderPlainFrame(ws)
	if !strings.Contains(renderedAfterOtherCmd, "Codex is not signed in - run `codex login`") {
		t.Fatalf("auth notice disappeared from activity surface after another command:\n%s", renderedAfterOtherCmd)
	}
	assertFrameParticipantState(t, renderedAfterOtherCmd, "codex", "UNAVAILABLE")

	// 3. Explicit /marshal chat with attached runtime also refuses without opening a window.
	_, rtWS, ctx := acceptanceWorkspace(t)
	checkRoleFixture(t, rtWS, "codex", "codex-cli 0.159.2")
	cleanupTmuxWorkspace(t, rtWS)
	rtWS.tmuxPath, _ = tmux.FindBinary()
	rtWS.tmuxSession, rtWS.tmuxMarshalWin = fixtureTmuxNamespace(t, rtWS.providerRoot()), "marshal"
	if err := saveDefaultProvider(rtWS.providerRoot(), "codex"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, chatErr := rtWS.marshalChat(ctx)
	if chatErr == nil || chatErr.Error() != "Codex is not signed in - run `codex login`" {
		t.Fatalf("expected auth error from /marshal chat, got %v", chatErr)
	}
	rtLog, _ := os.ReadFile(logFile)
	if strings.Contains(string(rtLog), "new-window") {
		t.Fatalf("/marshal chat opened a window despite failed preflight:\n%s", rtLog)
	}
	rtRendered := renderPlainFrame(rtWS)
	assertFrameParticipantState(t, rtRendered, "codex", "UNAVAILABLE")
}

func TestAuthPreflightBlocksDispatchedTaskLaunch(t *testing.T) {
	_, logFile := setupFakeTmux(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")

	t.Cleanup(SetAuthPreflightForTest(func(ctx context.Context, provider, binary string, env []string) error {
		if canonicalAuthProvider(provider) == "codex" {
			return ErrProviderNotSignedIn
		}
		return nil
	}))

	workDir := t.TempDir()
	session := fixtureTmuxNamespace(t, workDir)
	ws := NewWorkspace(nil, "test-proj", "auth-task-session")
	ws.workDir = workDir
	ws.tmuxPath, _ = tmux.FindBinary()
	ws.tmuxSession, ws.tmuxMarshalWin = session, "marshal"
	cleanupTmuxWorkspace(t, ws)
	ws.state.Participants = []model.Participant{
		{AgentID: "codex", Harness: "codex", Role: model.RoleDeveloper, Model: UnknownModel, IsActive: true},
	}

	taskDrv := workerDriver(ws, &testMockDriver{})
	req := driver.Request{
		RunID: "RUN-auth-1",
		Task: marshal.Task{
			PlanTaskID: "task-auth",
			Worker:     "codex",
		},
		Worktree: workDir,
	}
	h, err := taskDrv.Launch(context.Background(), req)
	if err == nil || err.Error() != "Codex is not signed in - run `codex login`" || h != nil {
		t.Fatalf("expected task preflight refusal, got handle=%v err=%v", h, err)
	}
	logBytes, _ := os.ReadFile(logFile)
	if strings.Contains(string(logBytes), "new-window") {
		t.Fatalf("dispatched task opened a window despite failed preflight:\n%s", logBytes)
	}
	if len(ws.workerTransport().Tasks()) != 0 {
		t.Fatal("a refused worker is listed")
	}
	assertFrameParticipantState(t, renderPlainFrame(ws), "codex", "UNAVAILABLE")
}
