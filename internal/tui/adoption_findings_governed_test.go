//go:build governed

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
)

func checkAdoptedPlannerMCP(t *testing.T, w *Workspace, root string) {
	t.Helper()
	_, _, dir, err := prepareMarshalLaunch("claude", root, nil, "Test planner", false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.remove()
	data, err := os.ReadFile(filepath.Join(dir.path, "claude_mcp.json"))
	if err != nil || !strings.Contains(string(data), root) {
		t.Fatalf("MCP config for %q: %s, %v", root, data, err)
	}
}

func seedAdoptionArchitecture(*testing.T, *app.Runtime) func(*app.Runtime) {
	return func(*app.Runtime) {}
}
