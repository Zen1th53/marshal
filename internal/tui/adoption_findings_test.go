package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/sessionmcp"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

func TestAdoptedProjectPlannerPrerequisites(t *testing.T) {
	ctx := t.Context()
	repo := testgit.New(t)
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	original, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	root := original.ProjectRoot()
	if _, err := original.OpenLocalControl(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := original.ImportTasks(ctx, []model.Task{{ID: "TASK-001", Title: "Keep this task", Status: model.TaskReady, Risk: model.R1}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	memory := model.MemoryRecordV2{ID: "MEM-adopted", ProjectID: original.ProjectID(), Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryCandidate, Authority: model.AuthorityAgent, Scope: "project", ScopeID: original.ProjectID(), Body: "Keep this memory", Revision: 1, Source: model.MemorySource{Kind: "runtime_service"}, ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now}
	if err := original.Store().WriteMemoryV2(ctx, memory); err != nil {
		t.Fatal(err)
	}
	grants, err := original.Store().ListCapabilityGrants(ctx)
	if err != nil || len(grants) == 0 {
		t.Fatalf("generated owner grants: %v, %v", grants, err)
	}
	grantID := grants[0].ID
	if err := original.Store().RevokeCapabilityGrant(ctx, grantID, now); err != nil {
		t.Fatal(err)
	}
	checkArchitecture := seedAdoptionArchitecture(t, original)
	cfg, err := sessionmcp.WorkspaceConfig("/usr/local/bin/marshal", root)
	if err != nil {
		t.Fatal(err)
	}
	configPath := sessionmcp.WorkspaceConfigPath(root)
	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, cfg, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tmux-chat.json", "pid", "runtime/control-centre-instance", "briefing/claude-old/claude_mcp.json", "recovery/default-session.pid", "marshal-chat-tail.json"} {
		path := statepath.Path(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(root), 0600); err != nil {
			t.Fatal(err)
		}
	}
	original.Close()
	copyRoot := filepath.Join(t.TempDir(), "copy")
	if out, err := exec.Command("cp", "-R", root, copyRoot).CombinedOutput(); err != nil {
		t.Fatalf("copy project: %v: %s", err, out)
	}
	if err := app.AdoptProject(ctx, copyRoot); err != nil {
		t.Fatal(err)
	}
	adopted, err := app.Open(ctx, copyRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer adopted.Close()
	if _, err := adopted.OpenLocalControl(ctx); err != nil {
		t.Errorf("planner owner grant: %v", err)
	}
	grant, err := adopted.Store().GetCapabilityGrant(ctx, grantID)
	if err != nil || grant.Scope.Resource != statepath.Path(adopted.ProjectRoot(), "state.db") || grant.RevokedAt == nil {
		t.Fatalf("relocated owner grant: %+v, %v", grant, err)
	}
	keptMemory, err := adopted.Store().GetMemoryV2(ctx, adopted.ProjectID(), memory.ID)
	if err != nil || keptMemory.Body != memory.Body {
		t.Fatalf("adopted memory: %+v, %v", keptMemory, err)
	}
	if _, err := os.Stat(sessionmcp.WorkspaceConfigPath(copyRoot)); !os.IsNotExist(err) {
		t.Errorf("copied checkout MCP registration survived: %v", err)
	}
	if data, err := os.ReadFile(configPath); err != nil || string(data) != string(cfg) {
		t.Errorf("original checkout MCP registration changed: %v", err)
	}
	checkArchitecture(adopted)
	w := NewWorkspace(adopted.Store(), adopted.ProjectID(), "adoption")
	w.AttachRuntime(adopted, projectid.ID(adopted.ProjectIdentity()))
	defer w.Close()
	checkAdoptedPlannerMCP(t, w, adopted.ProjectRoot())
	for _, name := range []string{"tmux-chat.json", "pid", "runtime/control-centre-instance", "briefing/claude-old/claude_mcp.json", "recovery/default-session.pid"} {
		if _, err := os.Stat(statepath.Path(copyRoot, name)); !os.IsNotExist(err) {
			t.Errorf("copied live state %s still present: %v", name, err)
		}
	}
	if tasks, err := adopted.Tasks(ctx); err != nil || len(tasks) != 1 || tasks[0].ID != "TASK-001" {
		t.Fatalf("adopted tasks: %+v, %v", tasks, err)
	}
	if got, err := os.ReadFile(statepath.Path(copyRoot, "marshal-chat-tail.json")); err != nil || string(got) != root {
		t.Fatalf("history: %q, %v", got, err)
	}
}

func TestMarshalUnauthorizedNamesNextStep(t *testing.T) {
	got := plainCommandError("/marshal plan outcome", model.ErrUnauthorized)
	if !strings.Contains(got, "project") || !strings.Contains(got, "Restart Marshal") {
		t.Fatalf("missing reason or next step: %q", got)
	}
}

func TestBoardRefusalWrapsOutcomeAtSpace(t *testing.T) {
	v := boardVisual{}
	lines, _ := v.answerOverlay("Use /marshal plan <outcome> to save what you want.", true, 29, 16, 0)
	if got := StripANSI(strings.Join(lines, "\n")); !strings.Contains(got, "<outcome>") {
		t.Fatalf("outcome split across rows:\n%s", got)
	}
}
