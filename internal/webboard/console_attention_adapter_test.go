package webboard

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/store"
)

// TestConsoleAttentionAdapter drives the Console attention adapter through
// the page's real controller with the production card.
func TestConsoleAttentionAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-attention-adapter.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console attention adapter: %v\n%s", err, out)
	}
}

// TestConsoleAttentionAdapterLive answers a plan and then a task approval
// with its diff on a running Board: its own frames, one-use tokens, signed
// evidence pages, preview confirmation and journal receipt.
func TestConsoleAttentionAdapterLive(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	st := freshSettingsStore(t)
	now := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	quiet := vm.Board{Now: now, Top: vm.TopBar{WorkMode: "auto"}}
	approval := quiet
	approval.Approvals = []vm.Approval{{ID: "approval-1", TaskID: "T1", Awaiting: "owner", Status: "requested", Reason: "Needs the network"}}
	plan := approval
	plan.Decision = &vm.Decision{
		Title: "Approve plan?", Kind: "plan", Revision: "plan:1",
		Plan: &vm.PlanPreview{ID: "P", Version: 1, Digest: "first", Tasks: []vm.PlanTask{{ID: "T1", Title: "Docs", Checks: []string{"Check links"}}}},
		Choices: []vm.Choice{
			{ID: "from-you.decide", Value: "allow", Key: "y", Label: "Approve"},
			{ID: "from-you.decide", Value: "deny", Key: "n", Label: "Not now"},
		},
	}
	server, source, _ := startActing(t, plan)
	server.ConfigureDetails((&evidence{run: "run-a", commit: "c1"}).source())
	var got []string
	server.sink = func(_ context.Context, a Action) Result {
		if a.Kind == "decide" {
			got = append(got, a.Choice+"/"+a.Value+" "+a.Revision+" "+a.Digest)
			source.set(approval)
			return Result{Status: "done", Text: "Approved."}
		}
		return a.Commit(func() Result {
			c := *a.Command
			got = append(got, c.Op+" "+c.Key+" "+c.AttemptID)
			if err := st.StartWebRequest(context.Background(), c, c.AttemptID); err != nil {
				return Result{Status: "refused", Text: err.Error()}
			}
			if err := st.FinishWebRequest(context.Background(), c, store.WebReceipt{
				RequestID: c.RequestID, Status: "applied", Code: "applied", Revision: c.Revision, Result: "Task approved.",
			}); err != nil {
				return Result{Status: "refused", Text: err.Error()}
			}
			source.set(quiet)
			return Result{Status: "done"}
		})
	}
	if err := server.ConfigureSettings(SettingsConfig{Store: st, Source: func() SettingsState {
		return SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{{
			Op: "task/approve-task", Target: Target{Kind: "task", ID: "T1"}, Revision: 1,
			RunID: "run-a", AttemptID: "attempt", ApprovalID: "approval-1",
		}}}
	}}); err != nil {
		t.Fatal(err)
	}
	// Over stdin, so the token stays out of the process list and test logs.
	input, err := json.Marshal(map[string]string{"addr": server.Addr(), "token": server.token})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/console-attention-adapter.cjs", "--live")
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("console attention on a running Board: %v\n%s", err, out)
	}
	if want := []string{"from-you.decide/allow plan:1 first", "task/approve-task T1 attempt"}; !slices.Equal(got, want) {
		t.Fatalf("the Board ran %q, want %q", got, want)
	}
}
