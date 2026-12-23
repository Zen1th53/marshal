package tui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter/opencode"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestExpiredSignInWaitsForTheOwnerWhileItsWorkerRuns(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.noteSignInExpired(app.EgressAlert{Kind: app.AlertClaudeSignInExpired, RunID: "run", TaskID: "T1", Message: "Renew the sign-in."})
	if got := w.signInExpiredNow(); got != "" {
		t.Fatalf("asked without a worker: %q", got)
	}
	w.live.mu.Lock()
	w.live.byID["a"] = &runningWorker{RunID: "run", TaskID: "T1"}
	w.live.mu.Unlock()
	const want = "T1: Renew the sign-in."
	if got := w.faultsToCarry().SignIn; got != want {
		t.Fatalf("carried to the attached windows: %q", got)
	}
	if !slices.ContainsFunc(ownerAsks(w.flowInputs()), func(a ownerAsk) bool { return a.line == want && a.inbox }) {
		t.Fatal("the Board does not ask for the renewal")
	}
	// A governed task outside a bound plan runs as a task of its own, and only
	// that task is known of it.
	w.noteSignInExpired(app.EgressAlert{Kind: app.AlertClaudeSignInExpired, RunID: "RUN-1", TaskID: "TASK-1", Message: "Renew the sign-in."})
	if got := w.signInExpiredNow(); got != "" {
		t.Fatalf("asked for the task of another worker: %q", got)
	}
	w.live.mu.Lock()
	w.live.byID["a"].CanonicalTaskID = "TASK-1"
	w.live.mu.Unlock()
	if got := w.signInExpiredNow(); got != want {
		t.Fatalf("a task of its own: %q", got)
	}
	w.live.mu.Lock()
	delete(w.live.byID, "a")
	w.live.mu.Unlock()
	if got := w.signInExpiredNow(); got != "" {
		t.Fatalf("still asked after the worker ended: %q", got)
	}
}

// The Web page asks for the renewal in its inbox, as long as the worker runs.
func TestExpiredSignInIsAskedOnTheWebPage(t *testing.T) {
	w := consoleStatusWorkspace(t)
	const want = "T1: Renew the sign-in."
	asked := func() bool {
		b := w.webBoardFrame()
		return slices.ContainsFunc(webboard.FromBoard(b).Inbox.Lines, func(line string) bool { return line == want })
	}
	w.live.mu.Lock()
	w.live.byID["a"] = &runningWorker{RunID: "run", TaskID: "T1"}
	w.live.mu.Unlock()
	if asked() {
		t.Fatal("asked before the sign-in expired")
	}
	w.noteSignInExpired(app.EgressAlert{Kind: app.AlertClaudeSignInExpired, RunID: "run", TaskID: "T1", Message: "Renew the sign-in."})
	if !asked() {
		t.Fatal("the page does not ask for the renewal")
	}
	w.live.mu.Lock()
	delete(w.live.byID, "a")
	w.live.mu.Unlock()
	if asked() {
		t.Fatal("still asked after the worker ended")
	}
}

func TestOldOpenCodeIsToldToUpdate(t *testing.T) {
	err := failedCheckError("opencode", fmt.Errorf("%w: OpenCode CLI 2.4.1 requires run --standalone: OpenCode 2.4.1 "+opencode.UpdateAdvice, model.ErrUnavailable))
	const want = "OpenCode 2.4.1 lacks options that a Marshal worker needs. Update it. Then run /harness verify opencode again."
	if got := plainCommandError("/harness verify opencode", err); got != want {
		t.Fatal(got)
	}
}
