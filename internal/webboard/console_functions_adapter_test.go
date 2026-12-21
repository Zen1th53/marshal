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

// TestConsoleFunctionsAdapter drives the Console functions adapter through
// the page's real work and setting controller with the production composer
// and functions components.
func TestConsoleFunctionsAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-functions-adapter.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console functions adapter: %v\n%s", err, out)
	}
}

// TestConsoleFunctionsAdapterLive runs a task command and a work mode change
// against a running Board: its own frame, capabilities, signed tokens,
// preview confirmation, writer and journal receipts.
func TestConsoleFunctionsAdapterLive(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	st := freshSettingsStore(t)
	server, source, _ := startActing(t, vm.Board{Top: vm.TopBar{WorkMode: "manual"}})
	var ran []string
	server.sink = func(_ context.Context, a Action) Result {
		return a.Commit(func() Result {
			c := *a.Command
			ran = append(ran, c.Op)
			if c.Op == "settings/set" {
				if _, err := st.ApplyWebSetting(context.Background(), c); err != nil {
					return Result{Status: "refused", Text: err.Error()}
				}
				source.set(vm.Board{Top: vm.TopBar{WorkMode: "auto"}})
				server.invalidateFrame()
				return Result{Status: "done"}
			}
			if err := st.StartWebRequest(context.Background(), c, c.AttemptID); err != nil {
				return Result{Status: "refused", Text: err.Error()}
			}
			if err := st.FinishWebRequest(context.Background(), c, store.WebReceipt{
				RequestID: c.RequestID, Status: "applied", Code: "applied", Revision: c.Revision, Result: "Build finished.",
			}); err != nil {
				return Result{Status: "refused", Text: err.Error()}
			}
			return Result{Status: "done"}
		})
	}
	if err := server.ConfigureSettings(SettingsConfig{Store: st, Source: func() SettingsState {
		rec, err := st.GetMarshalSettings(context.Background(), "project")
		if err != nil {
			t.Error(err)
		}
		return SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{
			{Op: "manual/build", Target: Target{Kind: "run", ID: "run"}, Revision: 1, RunID: "run", AttemptID: "attempt", TaskID: "T2"},
			{Op: "settings/set", Target: Target{Kind: "setting", ID: "work-mode"}, Revision: rec.Revision, Values: []string{"manual", "auto"}},
		}}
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
	cmd := exec.CommandContext(ctx, node, "testdata/console-functions-adapter.cjs", "--live")
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("console functions on a running Board: %v\n%s", err, out)
	}
	if want := []string{"manual/build", "settings/set"}; !slices.Equal(ran, want) {
		t.Fatalf("writer ran %v, want %v", ran, want)
	}
}
