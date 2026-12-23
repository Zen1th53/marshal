package tui

import (
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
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
	w.live.mu.Lock()
	delete(w.live.byID, "a")
	w.live.mu.Unlock()
	if got := w.signInExpiredNow(); got != "" {
		t.Fatalf("still asked after the worker ended: %q", got)
	}
}
