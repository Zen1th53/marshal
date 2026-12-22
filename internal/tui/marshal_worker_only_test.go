//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/project"
)

func TestOpenCodeWorkerOnly(t *testing.T) {
	w := recoveryChatWorkspace(t)
	bin := t.TempDir()
	marker := filepath.Join(bin, "called")
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\necho called > "+marker+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	root := w.providerRoot()
	before := loadDefaultProvider(root)
	chat := &activeTmuxAgent{provider: "codex", paneID: "%77"}
	w.tmuxActiveWins["marshal-chat"] = chat
	defer delete(w.tmuxActiveWins, "marshal-chat")
	if _, err := w.ExecuteCommand(t.Context(), "/marshal model opencode"); err == nil || !strings.Contains(err.Error(), "OpenCode cannot be the Marshal") {
		t.Errorf("selection: %v", err)
	}
	if loadDefaultProvider(root) != before || w.tmuxActiveWins["marshal-chat"] != chat {
		t.Error("default changed")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Error("started opencode")
	}
	if _, err := w.runtime.MarshalWired(app.MarshalWiring{Provider: "opencode"}); err == nil || !strings.Contains(err.Error(), "OpenCode cannot be the Marshal") {
		t.Errorf("wiring: %v", err)
	}
	if pick := app.PickInstalledMarshal(t.Context()); pick.Provider != "" || !strings.Contains(pick.Blocker, "worker only") {
		t.Errorf("recommendation %+v", pick)
	}
	if got := autoPlanner([]pickerCand{{provider: "opencode"}}, "opencode"); got != "" {
		t.Errorf("automatic planner %s", got)
	}
	args, env, dir, err := configureMarshalMCP("opencode", root, nil, nil, nil, "marshal", "")
	checkWorkerOnlyLaunch(t, args, env, dir, err)
	if cli, err := w.runtime.ArchitectureDrafter(t.Context()); err == nil && cli.Provider == "opencode" {
		t.Error("OpenCode drafted architecture")
	}
}

func checkWorkerOnlyLaunch(t *testing.T, args, env []string, dir *briefingDir, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "OpenCode cannot be the Marshal") || dir != nil || len(args)+len(env) != 0 {
		t.Fatalf("unsafe OpenCode Marshal launch: %v", err)
	}
}

func TestOpenCodeStoredPlannerAndPlainSession(t *testing.T) {
	w := recoveryChatWorkspace(t)
	root := w.providerRoot()
	if err := saveDefaultProvider(root, "opencode"); err != nil {
		t.Fatal(err)
	}
	if err := saveChatBinding(root, chatBinding{Provider: "opencode", SessionID: "old", RunID: "run", Sessions: map[string]chatProviderSession{"codex": {SessionID: "keep"}}}); err != nil {
		t.Fatal(err)
	}
	if b := loadChatBinding(root); b.Provider != "" || b.SessionID != "" || b.RunID != "run" || b.Sessions["codex"].SessionID != "keep" || b.Sessions["opencode"].SessionID != "" {
		t.Fatalf("stale binding: %+v", b)
	}
	if p := hostMarshalPanel(control.MarshalExecutionState{Provider: "opencode", Running: true}, ""); p.Provider != "" {
		t.Fatal("attached stale planner")
	}
	t.Setenv("PATH", t.TempDir())
	installPickerStubs(t, "codex", "opencode")
	if p, _ := w.chooseMarshalProvider(t.Context()); p != "codex" || project.SavedPlanner(root) != p {
		t.Fatalf("planner %q", p)
	}
	if got, err := w.ExecuteCommand(t.Context(), "/provider use opencode"); err != nil || !strings.Contains(got, "The Marshal stays Codex.") || loadDefaultProvider(root) != "opencode" || w.currentMarshalProvider() != "codex" {
		t.Fatalf("plain command: %s %v", got, err)
	}
}

func TestNoPlannerStillAllowsRunManagement(t *testing.T) {
	_, w, ctx := acceptanceWorkspace(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	installPickerStubs(t, "opencode")
	svc, provider, note, err := w.marshalService(ctx, "RUN-stored")
	if err != nil || provider != "" || svc == nil || svc.Model != nil || svc.GateState == nil || len(svc.Drivers) > 0 || svc.HeldTask == nil || !strings.Contains(note, "worker only") {
		t.Fatalf("stored run: provider %q, note %q, err %v", provider, note, err)
	}
	if _, err := w.marshalChat(ctx); err == nil || !strings.Contains(err.Error(), "worker only") {
		t.Fatalf("chat: %v", err)
	}
	if project.SavedPlanner(w.providerRoot()) != "" {
		t.Fatal("saved a missing planner")
	}
}
