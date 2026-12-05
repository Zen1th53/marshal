//go:build !governed

package tui

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// manualChatLease binds a live Marshal chat lease without the socket
// transport, so the test also runs where the broker socket is unavailable.
func manualChatLease(t *testing.T) (*Workspace, *proposalMCPLease) {
	t.Helper()
	w, _ := receiptTestWorkspace(t, "SESSION-manual-chat")
	_, _, dir, err := w.prepareProposalMCP("codex", w.runtime.ProjectRoot(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dir.remove)
	a := &activeTmuxAgent{id: "marshal-chat", provider: "codex", paneID: "%42", sessionID: "native-session", role: "marshal-chat", state: "working", briefingDir: dir}
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": a}
	w.activateProposalMCP(a)
	return w, w.proposalMCP.active
}

func submitChat(t *testing.T, w *Workspace, l *proposalMCPLease, raw string) (proposalMCPReceipt, error) {
	t.Helper()
	out, err := w.handleProposalMCP(t.Context(), l, "submit", json.RawMessage(raw))
	var r proposalMCPReceipt
	if err == nil {
		err = json.Unmarshal(out, &r)
	}
	return r, err
}

func mustSubmitChat(t *testing.T, w *Workspace, l *proposalMCPLease, raw string) proposalMCPReceipt {
	t.Helper()
	r, err := submitChat(t, w, l, raw)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func orderLastOutput(w *Workspace) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state.LastOutput
}

func orderWaitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// In Manual mode the bound Marshal acts on the owner's chat orders: one
// MARSHAL function at a time with no earlier stage, or a code change sent to
// a worker. Auto refuses both, and an unbound source reaches nothing.
func TestManualChatProposalStagesAndOrders(t *testing.T) {
	w, l := manualChatLease(t)
	ctx := t.Context()
	architecture := `{"submission_id":"arch-1","proposal":{"action":"stage","stage":"architecture","value":"Document the interface"}}`
	order := `{"submission_id":"order-1","proposal":{"action":"order","title":"Add a usage example","instructions":"Add a short usage example to README.md.\nKeep the rest unchanged.","acceptance":["readme exists"],"files":["README.md"],"check":"test -f README.md"}}`

	// Auto mode keeps its behaviour: neither action is available.
	for _, raw := range []string{architecture, order} {
		if _, err := submitChat(t, w, l, raw); err == nil || !strings.Contains(strings.ToLower(err.Error()), "manual") {
			t.Fatalf("Auto accepted a Manual chat action: %v", err)
		}
	}
	if goal, err := w.manualGoal(ctx); err == nil && goal.ID != "" {
		t.Fatalf("Auto refusal created a goal: %+v", goal)
	}

	enableManualPlanningForTest(t, w)
	calls := manualTestModel(t, w)

	// Architecture with no goal, requirements or design opens the review.
	r := mustSubmitChat(t, w, l, architecture)
	if r.State != "applied" || !strings.Contains(r.Reason, "architecture started") {
		t.Fatalf("architecture stage receipt = %+v", r)
	}
	orderWaitFor(t, "the architecture review", func() bool {
		m := w.marshalSession()
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.architecture != nil && m.architecture.URL != ""
	})
	if goal, err := w.manualGoal(ctx); err != nil || goal.OriginalRequest != "Document the interface" {
		t.Fatalf("implicit goal = %+v, %v", goal, err)
	}
	if got, _ := os.ReadFile(calls); string(got) != "architecture\n" {
		t.Fatalf("model turns = %q; architecture must not wait for requirements", got)
	}
	// A repeated submission is answered from its receipt, never run twice.
	if again := mustSubmitChat(t, w, l, architecture); again.OccurrenceID != r.OccurrenceID || again.State != "applied" {
		t.Fatalf("duplicate stage = %+v", again)
	}

	// A code change ordered in chat becomes an approved task whose build starts.
	r = mustSubmitChat(t, w, l, order)
	if r.State != "applied" || !strings.Contains(r.Reason, "build started") {
		t.Fatalf("order receipt = %+v", r)
	}
	m := w.marshalSession()
	m.mu.Lock()
	runID, service := m.runID, m.service
	m.mu.Unlock()
	if runID == "" || service == nil {
		t.Fatal("order bound no run")
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil || len(run.Tasks) != 1 || run.Tasks[0].PlanTaskID != "order-1" || run.State == marshal.Drafting {
		t.Fatalf("order run = %+v, %v", run, err)
	}
	orderWaitFor(t, "the build to run", func() bool {
		out := orderLastOutput(w)
		return strings.Contains(out, "Order build order-1") || strings.Contains(out, "Build finished")
	})

	// A source that is not the bound live Marshal is refused.
	w.revokeProposalLease(l)
	if _, err := submitChat(t, w, l, strings.Replace(order, "order-1", "order-2", 1)); err == nil {
		t.Fatal("unbound source placed an order")
	}
}
