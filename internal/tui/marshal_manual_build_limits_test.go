package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func taskWallPauseWorkspace(t *testing.T) (*Workspace, *app.MarshalService) {
	t.Helper()
	w, _ := receiptTestWorkspace(t, "task-wall-pause")
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	run := marshal.Run{State: marshal.AwaitingUser, Settings: marshal.DefaultSettings(),
		Pause: &marshal.Pause{Reason: "budget boundary: " + marshal.TaskWallCeilingReached, Code: marshal.CodeBudget, Action: marshal.PauseResume}}
	run.Settings.WorkMode = marshal.WorkModeManual
	service, _ := seedMarshalRunForReceiptTest(t, w, "task-wall-pause", run)
	service.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
		return constitution.RuntimeState{AuthorizedActor: true, HarnessGovernance: constitution.GovernanceVerified}, nil
	}
	w.screen = NewScreen(nil)
	return w, service
}

func assertTaskWallPauseAfterContinue(t *testing.T, w *Workspace, s *app.MarshalService) {
	t.Helper()
	m := w.marshalSession()
	for deadline := time.Now().Add(5 * time.Second); m.running.Load() && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if m.running.Load() {
		t.Fatal("resume did not finish")
	}
	run, err := s.Snapshot(t.Context(), "task-wall-pause")
	if err != nil {
		t.Fatal(err)
	}
	if marshal.ManualSafeguardsOptional {
		if run.State != marshal.Approved || run.Pause != nil {
			t.Fatalf("run still paused: %s, %+v, panel: %+v", run.State, run.Pause, w.marshalPanel())
		}
	} else if run.State != marshal.AwaitingUser || run.Pause == nil {
		t.Fatalf("governed pause changed: %s, %+v", run.State, run.Pause)
	}
}

func TestBoardYContinuesManualTaskWallPause(t *testing.T) {
	w, s := taskWallPauseWorkspace(t)
	lines, _, _ := w.frameLinesFull(120, 40)
	if text := StripANSI(strings.Join(lines, "\n")); !strings.Contains(text, "task wall time ceiling reached — y continue") {
		t.Fatalf("Board did not offer y continue:\n%s", text)
	}
	w.handleBoardKey(KeyEvent{Type: KeyRune, Rune: 'y'})
	assertTaskWallPauseAfterContinue(t, w, s)
}

func TestChatContinueLiftsManualTaskWallPause(t *testing.T) {
	w, s := taskWallPauseWorkspace(t)
	err := proposalmcp.ValidateProposal([]byte(`{"action":"stage","stage":"resume"}`))
	if marshal.ManualSafeguardsOptional {
		if err != nil {
			t.Fatalf("Manual chat resume is missing from the proposal schema: %v", err)
		}
		if result := w.webSay("continue"); result.Status != "done" {
			t.Fatalf("chat continue = %+v", result)
		}
	} else {
		if err == nil {
			t.Fatal("governed accepted a Manual chat resume stage")
		}
		if reply, handled, err := w.continueManualChat(t.Context(), "continue"); handled || reply != "" || err != nil {
			t.Fatalf("governed chat intercepted continue: %q, %t, %v", reply, handled, err)
		}
	}
	assertTaskWallPauseAfterContinue(t, w, s)
}

func TestBrowserComposerContinueLiftsManualTaskWallPause(t *testing.T) {
	w, s := taskWallPauseWorkspace(t)
	chat := &fakeChat{sent: make(chan string, 1)}
	w.chat.mu.Lock()
	w.chat.tr, w.chat.launch = chat, "task-wall-chat"
	w.chat.mu.Unlock()
	t.Cleanup(func() { w.chat.mu.Lock(); w.chat.tr = nil; w.chat.mu.Unlock() })
	action := runTestAction(t, w, mustRunCapability(t, w, "run/chat.send"), "cc112233445566778899aabbccddeeff", webboard.SettingPayload{Text: " Continue "})
	result := w.webWorkCommand(action)
	if result.Status != "done" {
		t.Fatalf("chat continue = %+v", result)
	}
	if marshal.ManualSafeguardsOptional {
		composerNothingSent(t, chat)
		if receipt := runReceipt(t, w, action); receipt.Status != "applied" || !strings.Contains(receipt.Result, "Checking recovery") {
			t.Fatalf("resume receipt = %+v", receipt)
		}
	} else if got := composerSent(t, chat); got != "Continue" {
		t.Fatalf("governed chat received %q", got)
	}
	assertTaskWallPauseAfterContinue(t, w, s)
}

func TestBoardDoesNotCountChatBuildWaitingForAdmission(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("only default-edition Manual chat queues builds")
	}
	w, rt := receiptTestWorkspace(t, "chat-build-admission")
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	ctx, err := w.manualOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service, err := rt.MarshalWired(app.MarshalWiring{Provider: "claude", Approver: func(context.Context, string, string) (string, error) {
		return "owner", nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	service.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
		return constitution.RuntimeState{AuthorizedActor: true, HarnessGovernance: constitution.GovernanceUnverified}, nil
	}
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	service.Drivers["claude"] = driver.Claude(bin)
	waiting := make(chan struct{})
	service.ProjectContext = func(ctx context.Context, _, _ string) (string, error) {
		close(waiting)
		<-ctx.Done()
		return "", ctx.Err()
	}
	order, err := rt.ManualOrder(ctx, service, app.CommandEnvelope{ProjectID: rt.ProjectIdentity(), SessionID: w.sessionID,
		TargetID: "GOAL-chat-build", IdempotencyKey: "chat-build"}, "", "RUN-chat-build",
		app.ManualOrder{Title: "Write result.txt", Instructions: "Write result.txt", Files: []string{"result.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.service, m.runID, m.provider = service, order.RunID, "claude"
	m.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		buildCtx := app.WithManualBuildQueue(app.WithMarshalChatOrder(ctx), order.TaskDigest, nil)
		_, err := w.runManualRunStage(buildCtx, order.RunID, order.Revision, "build", order.TaskID)
		done <- err
	}()
	select {
	case <-waiting:
	case err := <-done:
		cancel()
		t.Fatalf("build ended before admission: %v", err)
	case <-time.After(20 * time.Second):
		cancel()
		<-done
		t.Fatal("build did not reach admission")
	}
	defer func() {
		cancel()
		<-done
	}()
	run, err := service.Snapshot(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	board := w.projectBoard(newMarshalPanel(order.RunID, "claude", run, ""), nil)
	if counts := boardWorkCounts(board); counts.Workers != 0 || board.Run.ActiveLanes != 0 {
		t.Fatalf("waiting build counted as a worker: workers=%d, active lanes=%d", counts.Workers, board.Run.ActiveLanes)
	}
}

func TestBrowserSettingsReceiptConfirmsNextManualBuild(t *testing.T) {
	w, s := taskWallPauseWorkspace(t)
	settings, err := w.store.GetMarshalSettings(t.Context(), s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	i := store.WebIntent{ProjectID: s.ProjectID, ProjectEpoch: webboard.SettingsEpoch(w.webSettingsStateContext(t.Context()).Fence),
		Owner: "owner", Session: "browser", RequestID: "cc112233445566778899aabbccddeeff", Digest: "task-wall-seconds-30",
		Op: "settings/set", Key: "task-wall-seconds", Value: "30", Revision: settings.Revision}
	if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	action := webboard.Action{Kind: "cmd", Command: &i, Commit: func(effect func() webboard.Result) webboard.Result { return effect() }}
	result := w.webSetting(action)
	receipt := runReceipt(t, w, action)
	want := "Saved; applies at the next admission or run."
	if marshal.ManualSafeguardsOptional {
		want = "Saved. It applies to the next build of the current Manual run."
	}
	if result.Status != "done" || receipt.Status != "applied" || receipt.Result != want || result.Text != want {
		t.Fatalf("setting result = %+v, stored receipt = %+v, want %q", result, receipt, want)
	}
}

func TestManualSettingAppliesAtNextBuild(t *testing.T) {
	for _, setting := range []struct {
		key, value string
		deadline   time.Duration
	}{
		{key: "claude-limit", value: "13"},
		{key: "codex-limit", value: "13"},
		{key: "agy-limit", value: "13"},
		{key: "global-cap", value: "13"},
		{key: "task-wall-seconds", value: "30", deadline: 30 * time.Second},
		{key: "manual-build-minutes", value: "13", deadline: 13 * time.Minute},
	} {
		t.Run(setting.key, func(t *testing.T) {
			w, rt := receiptTestWorkspace(t, "manual-live-limits")
			setWorkModeQuietly(t, w, marshal.WorkModeManual)
			ctx, err := w.manualOwner(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			s, err := rt.MarshalWired(app.MarshalWiring{Provider: "claude", Approver: func(context.Context, string, string) (string, error) {
				return "owner", nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			result, err := rt.ManualOrder(ctx, s, app.CommandEnvelope{ProjectID: rt.ProjectIdentity(), SessionID: w.sessionID,
				TargetID: "GOAL-live-limits", IdempotencyKey: "live-limits"}, "", "live-limits",
				app.ManualOrder{Title: "Write result.txt", Instructions: "Write result.txt", Acceptance: []string{"result.txt exists"}, Files: []string{"result.txt"}, Check: "test -f result.txt"})
			if err != nil {
				t.Fatal(err)
			}
			before, err := s.Snapshot(ctx, result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			reply, err := w.ExecuteCommand(ctx, "/marshal settings "+setting.key+" "+setting.value)
			if !marshal.ManualSafeguardsOptional {
				if desc, findErr := settingscatalog.Find(setting.key); findErr != nil || desc.LockReason != "" {
					if err == nil {
						t.Fatalf("governed accepted unavailable setting %s: %q", setting.key, reply)
					}
				} else if err != nil || !strings.Contains(reply, "applies to the next Marshal run") {
					t.Fatalf("governed setting reply = %q, %v", reply, err)
				}
				return
			}
			if err != nil || !strings.Contains(reply, "applies to the next build of the current Manual run") {
				t.Fatalf("setting reply = %q, %v", reply, err)
			}
			unchanged, err := s.Snapshot(ctx, result.RunID)
			if err != nil || settingscatalog.Effective(unchanged.Settings, setting.key) != settingscatalog.Effective(before.Settings, setting.key) {
				t.Fatalf("setting changed before build: %s, %v", settingscatalog.Effective(unchanged.Settings, setting.key), err)
			}

			s.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
				return constitution.RuntimeState{AuthorizedActor: true, HarnessGovernance: constitution.GovernanceUnverified}, nil
			}
			s.ProjectContext = nil
			bin := filepath.Join(t.TempDir(), "claude")
			if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf 'done\\n' > result.txt\n"), 0700); err != nil {
				t.Fatal(err)
			}
			s.Drivers["claude"] = driver.Claude(bin)
			if _, err := rt.ManualRunStage(ctx, s, result.RunID, result.Revision, "build", result.TaskID); err != nil {
				t.Fatal(err)
			}
			after, err := s.Snapshot(ctx, result.RunID)
			if err != nil || settingscatalog.Effective(after.Settings, setting.key) != setting.value {
				t.Fatalf("build setting %s = %s, want %s, error %v", setting.key, settingscatalog.Effective(after.Settings, setting.key), setting.value, err)
			}
			if after.Budget != before.Budget || after.ApprovalScopeDigest != before.ApprovalScopeDigest {
				t.Fatal("a build setting changed the approved delivery binding")
			}
			if setting.deadline != 0 {
				attempts, err := rt.Store().ManualAttempts(ctx, rt.ProjectID(), result.RunID)
				if err != nil || len(attempts) != 1 {
					t.Fatalf("attempts = %+v, %v", attempts, err)
				}
				if elapsed := attempts[0].Deadline.Sub(attempts[0].Started); elapsed < setting.deadline-time.Second || elapsed > setting.deadline {
					t.Fatalf("build allowance = %s, want %s", elapsed, setting.deadline)
				}
			} else {
				limits, global := marshal.EffectiveWorkerLimits(after.Settings)
				got := global
				if provider, ok := strings.CutSuffix(setting.key, "-limit"); ok {
					got = limits[provider]
				}
				if fmt.Sprint(got) != setting.value {
					t.Fatalf("effective %s = %d, want %s", setting.key, got, setting.value)
				}
			}
		})
	}
}
