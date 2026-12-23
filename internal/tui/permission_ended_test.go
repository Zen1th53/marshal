//go:build governed

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/permission"
)

// signInRequest starts the governed check of an engine and returns the
// request it makes for the owner's sign-in, through the runtime, the queue
// and the Board's own card.
func signInRequest(t *testing.T, ctx context.Context) (*Workspace, v2Decision, chan error) {
	t.Helper()
	bin := t.TempDir()
	stub := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'codex-cli 0.200.0'; exit 0; fi\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, w := settingsWorkspace(t)
	w.startPermissionQueue()
	done := make(chan error, 1)
	go func() {
		_, err := w.runtime.VerifyMarshalWorker(ctx, "codex", "gpt-test")
		done <- err
	}()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		for _, item := range w.boardInbox() {
			if item.Request.Kind == "credential-bound" {
				return w, inboxDecision(item), done
			}
		}
		select {
		case err := <-done:
			t.Fatalf("the check ended without asking: %v", err)
		default:
		}
	}
	t.Fatal("no sign-in request reached the Board")
	return nil, v2Decision{}, nil
}

func activityText(w *Workspace) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state.LastOutput
}

// The running step is what asks, so its request is answered while it runs.
func TestSignInRequestIsAnsweredWhileACommandRuns(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	w, card, done := signInRequest(t, ctx)
	w.commandBusy.Store(true)
	defer w.commandBusy.Store(false)
	if _, err := w.decideFromYou(ctx, card, false, "owner"); err != nil {
		t.Fatalf("the request was not answerable: %v", err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "did not allow") {
			t.Fatalf("the refused check ended with %v", err)
		}
	case <-ctx.Done():
		t.Fatal("the answer did not reach the waiting step")
	}
	// Decisions that change the project still wait for the command.
	for _, kind := range []string{decisionPlan, decisionDelivery} {
		if _, err := w.decideFromYou(ctx, v2Decision{kind: kind}, true, "owner"); err == nil || !strings.Contains(err.Error(), "still running") {
			t.Fatalf("%s decision while a command runs = %v", kind, err)
		}
	}
	if _, err := w.decideFromYou(ctx, v2Decision{kind: decisionInbox, request: permission.Request{Kind: "marshal-command", Object: "/marshal merge fix"}}, true, "owner"); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("a command request while a command runs = %v", err)
	}
}

// A request nobody waits for any more leaves the inbox with one line, and an
// answer to it says so instead of reporting a decision.
func TestExpiredSignInRequestLeavesTheInbox(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), ptyWait(3*time.Second))
	defer cancel()
	w, card, done := signInRequest(t, ctx)
	err := <-done
	if err == nil || !strings.Contains(err.Error(), "was not answered in time and expired") {
		t.Fatalf("the unanswered check ended with %v", err)
	}
	if text, err := w.decideFromYou(t.Context(), card, true, "owner"); err == nil || !strings.Contains(err.Error(), "was not answered in time") {
		t.Fatalf("late answer = %q, %v", text, err)
	}
	w.refreshInboxApprovals(t.Context())
	if items := w.boardInbox(); len(items) != 0 {
		t.Fatalf("expired request still waits: %+v", items)
	}
	if n := strings.Count(activityText(w), "sign-in was not answered in time and expired"); n != 1 {
		t.Fatalf("Activity names the expired request %d times:\n%s", n, activityText(w))
	}
}

// A network request ends with its worker.
func TestNetworkRequestOfAnEndedWorkerLeavesTheInbox(t *testing.T) {
	for _, answer := range []bool{false, true} {
		_, w := settingsWorkspace(t)
		w.permissions.inbox = []permission.Request{{Kind: "network", Object: "files.example.com:443", RunID: "RUN-ended", Who: "worker"}}
		if answer {
			card := inboxDecision(w.boardInbox()[0])
			if text, err := w.decideFromYou(t.Context(), card, false, "owner"); err == nil || !strings.Contains(err.Error(), "ended with the worker") {
				t.Fatalf("answer to an ended request = %q, %v", text, err)
			}
		}
		w.refreshInboxApprovals(t.Context())
		if items := w.boardInbox(); len(items) != 0 {
			t.Fatalf("ended request still waits: %+v", items)
		}
		if n := strings.Count(activityText(w), "ended with the worker that asked"); n != 1 {
			t.Fatalf("Activity names the ended request %d times:\n%s", n, activityText(w))
		}
	}
}

// A step can ask while the project check still runs. The opening screen makes
// room for the request, and its keys work there.
func TestSignInRequestShowsOverTheOpeningScreen(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	w, _, done := signInRequest(t, ctx)
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.homeBoard = true
	for _, moving := range []bool{true, false} {
		w.opening.mu.Lock()
		w.opening.active, w.opening.done, w.opening.frame = true, !moving, openingFrames
		w.opening.mu.Unlock()
		w.launch.mu.Lock()
		w.launch.phase = launchChecking
		w.launch.mu.Unlock()
		lines, _, _ := w.frameLinesFull(120, 40)
		if text := strings.Join(lines, "\n"); !strings.Contains(text, "Allow use of your codex sign-in?") {
			t.Fatalf("opening moving=%v hides the request:\n%s", moving, text)
		}
	}
	w.boardUI.homeYesAt = time.Time{}
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'n'})
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "did not allow") {
			t.Fatalf("the refused check ended with %v", err)
		}
	case <-ctx.Done():
		t.Fatal("n on the shown request did nothing")
	}
}
