//go:build !governed && unix

package model

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkerMCPMaskRefusesAliasedWorkspaceDirectory(t *testing.T) {
	canonicalTemp := func() string {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	worktree, generated, other := canonicalTemp(), canonicalTemp(), canonicalTemp()
	agents := filepath.Join(worktree, ".agents")
	global := filepath.Join(generated, "global")
	if err := os.Mkdir(agents, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(global, "projects"), 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(generated, "workspace-mcp.json")
	globalSource := filepath.Join(global, "mcp_config.json")
	for name, contents := range map[string]string{
		source:                                   `{"mcpServers":{}}`,
		globalSource:                             `{"mcpServers":{}}`,
		filepath.Join(agents, "mcp_config.json"): `{"mcpServers":{}}`,
		filepath.Join(generated, "settings.json"): `{"enableTelemetry":false,"notifications":false,"showFeedbackSurvey":false,"showTips":false}`,
	} {
		if err := os.WriteFile(name, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mask, err := SealWorkerMCPConfiguration(globalSource, source, worktree)
	if err != nil || !mask.Valid(worktree) {
		t.Fatalf("initial MCP seal: %v", err)
	}
	moved := filepath.Join(other, ".agents")
	if err := os.Rename(agents, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, agents); err != nil {
		t.Fatal(err)
	}
	if mask.Valid(worktree) {
		t.Fatal("existing seal accepted a workspace directory outside the worktree")
	}
	if _, err := SealWorkerMCPConfiguration(globalSource, source, worktree); err == nil {
		t.Fatal("new seal accepted a workspace directory outside the worktree")
	}
}
