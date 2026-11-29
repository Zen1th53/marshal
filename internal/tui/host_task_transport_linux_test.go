//go:build linux

package tui

import (
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/testutil/processcheck"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestHostTaskTransportReattachesSameSupervisor(t *testing.T) {
	_, runtime := realControlWorkspace(t, "transport-session")
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	first := realTmuxWorkspace(t, runtime.ProjectRoot())
	first.AttachRuntime(runtime, runtime.AdmittedProjectIdentity())
	first.AttachExecutionHost(host)
	gate, launches := filepath.Join(t.TempDir(), "release"), filepath.Join(t.TempDir(), "launches")
	inner := driver.Native{Provider: "test", Binary: "/bin/sh", ConfigureLaunch: func(_ context.Context, _ driver.Request, args, env []string) ([]string, []string, func(), error) {
		return args, append(env, "NATIVE_TEST_VALUE=environment value"), nil, nil
	}, Args: func(driver.Request) []string {
		return []string{"-c", `printf 'started\n' >> "$2"; printf 'ARGS=%s ENV=%s\n' "$3" "$NATIVE_TEST_VALUE"; while [ ! -f "$1" ]; do sleep .02; done; echo HOST_TASK_COMPLETE`, "fixture", gate, launches, "literal argument"}
	}, Parse: func([]byte) []marshal.CommandRecord { return nil }}
	service := &app.MarshalService{Drivers: map[string]driver.Driver{"test": inner}, GovernedDrivers: map[string]driver.Driver{"test": inner}}
	first.wrapServiceDriversForTmux(service)
	for _, drivers := range []map[string]driver.Driver{service.Drivers, service.GovernedDrivers} {
		if _, ok := drivers["test"].(*app.NativeTaskDriver); !ok {
			t.Fatal("driver map kept a terminal-owned wrapper")
		}
	}
	wrapped := service.Drivers["test"]
	req := realTaskRequest(t, first, "host-transport")
	handle, err := wrapped.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer wrapped.Cancel(handle)
	views := host.NativeTransport().Tasks()
	if len(views) != 1 {
		t.Fatalf("tasks: %+v", views)
	}
	before := views[0].Record
	if before.Supervisor.PID == 0 || before.Supervisor.Start == "" {
		t.Fatalf("missing supervisor identity: %+v", before)
	}
	waitForTmuxOutput(t, before.Pane, "ARGS=literal argument ENV=environment value")
	saved, err := app.LoadNativeAgentRecord(first.workDir, before.Pane)
	if err != nil || saved.Supervisor != before.Supervisor {
		t.Fatalf("persisted identity: %+v %v", saved, err)
	}
	first.Close()
	second := NewWorkspace(runtime.Store(), runtime.ProjectID(), "replacement-session")
	second.workDir = runtime.ProjectRoot()
	second.AttachRuntime(runtime, runtime.AdmittedProjectIdentity())
	second.AttachExecutionHost(host)
	second.tmuxSession, second.tmuxPath = first.tmuxSession, first.tmuxPath
	second.observeHostTasks()
	second.recoverSurvivingWorkers(second.workDir)
	defer second.Close()
	during := host.NativeTransport().Tasks()
	if len(during) != 1 || during[0].Record.Supervisor != before.Supervisor || during[0].Record.Pane != before.Pane {
		t.Fatalf("reattach replaced worker: %+v", during)
	}
	if _, err := wrapped.Launch(t.Context(), req); err == nil {
		t.Fatal("duplicate transport launch admitted")
	}
	raw, err := os.ReadFile(launches)
	if err != nil || string(raw) != "started\n" {
		t.Fatalf("launches: %q %v", raw, err)
	}
	if err := os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := wrapped.Wait(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.RuntimeObserved) == 0 || !strings.Contains(result.RuntimeObserved[0].Output, "HOST_TASK_COMPLETE") {
		t.Fatalf("worker output: %+v", result.RuntimeObserved)
	}
	evidence, err := os.ReadFile(filepath.Join(first.workDir, statepath.DirName, "evidence", before.ID+"-latest.txt"))
	if err != nil || !strings.Contains(string(evidence), "HOST_TASK_COMPLETE") {
		t.Fatalf("retained evidence: %q %v", evidence, err)
	}
	saved, err = app.LoadNativeAgentRecord(first.workDir, before.Pane)
	if err != nil || saved.Supervisor != before.Supervisor || saved.Outcome != "completed" {
		t.Fatalf("completion identity: %+v %v", saved, err)
	}
}

func TestHostInteractiveCompletionReapsDescendants(t *testing.T) {
	_, runtime := realControlWorkspace(t, "interactive-session")
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	workspace := realTmuxWorkspace(t, runtime.ProjectRoot())
	workspace.AttachRuntime(runtime, runtime.AdmittedProjectIdentity())
	workspace.AttachExecutionHost(host)
	defer workspace.Close()
	index := 0
	processcheck.CompletionWithin(t, 5*time.Second, func(script string) error {
		provider := fmt.Sprintf("test-%d", index)
		index++
		if _, err := workspace.runNativeAgentInTmux(t.Context(), nativeLaunchOperator, provider, "Test", workspace.workDir, "/bin/sh", []string{"-c", script}, nil, nil, nil, nil, nil, nil, nil); err != nil {
			return err
		}
		workspace.tmuxMu.Lock()
		agent := copyAgentLocked(workspace.tmuxActiveWins[provider])
		workspace.tmuxMu.Unlock()
		if agent == nil || agent.handle == nil || agent.supervisor.PID == 0 {
			return fmt.Errorf("host session has no supervisor")
		}
		select {
		case <-agent.handle.Done():
			return nil
		case <-time.After(5 * time.Second):
			return fmt.Errorf("host session did not finish")
		}
	})
}

func TestHostTmuxChatReattachKeepsLaunchedPane(t *testing.T) {
	_, runtime := realControlWorkspace(t, "chat-window-session")
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	first := realTmuxWorkspace(t, runtime.ProjectRoot())
	first.AttachRuntime(runtime, runtime.AdmittedProjectIdentity())
	first.AttachExecutionHost(host)
	launches := filepath.Join(t.TempDir(), "launches")
	window := tmux.ChatWindowName(first.workDir)
	launched, err := host.NativeTransport().LaunchNativeWindow(t.Context(), app.NativeWindowRequest{Root: first.workDir, Session: first.tmuxSession, ID: "marshal-chat", Name: window, Provider: "test", Command: []string{"/bin/sh", "-c", `printf 'started\n' >> "$1"; echo CHAT_HOST_READY; exec sleep 600`, "fixture", launches}})
	if err != nil {
		t.Fatal(err)
	}
	waitForTmuxOutput(t, launched.Pane, "CHAT_HOST_READY")
	panes, err := tmux.ListPanes(t.Context(), first.tmuxSession)
	if err != nil {
		t.Fatal(err)
	}
	agent := &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "test", window: window, paneID: launched.Pane, binary: "/bin/sh", sessionID: "bound-conversation"}
	for _, pane := range panes {
		if pane.PaneID == launched.Pane {
			agent.pid, agent.windowID = pane.PID, pane.WindowID
		}
	}
	if err := first.saveChatBindingForAgent(first.workDir, agent); err != nil {
		t.Fatal(err)
	}
	first.tmuxMu.Lock()
	first.tmuxActiveWins[agent.id] = agent
	first.tmuxMu.Unlock()
	first.Close()
	second := NewWorkspace(runtime.Store(), runtime.ProjectID(), "reattached-chat-window-session")
	second.workDir = first.workDir
	second.AttachRuntime(runtime, runtime.AdmittedProjectIdentity())
	second.AttachExecutionHost(host)
	second.tmuxSession, second.tmuxPath = first.tmuxSession, first.tmuxPath
	defer second.Close()
	second.recoverSurvivingWorkers(second.workDir)
	second.tmuxMu.Lock()
	recovered := copyAgentLocked(second.tmuxActiveWins["marshal-chat"])
	second.tmuxMu.Unlock()
	if recovered == nil || recovered.paneID != launched.Pane || recovered.pid != agent.pid {
		t.Fatalf("chat process replaced: %+v", recovered)
	}
	waitForTmuxOutput(t, recovered.paneID, "CHAT_HOST_READY")
	raw, err := os.ReadFile(launches)
	if err != nil || string(raw) != "started\n" {
		t.Fatalf("chat launches: %q %v", raw, err)
	}
}
