package sessionmcp

import (
	"encoding/json"
	"path/filepath"
)

// WorkspaceConfig is the exact single-server registration written by Marshal
// for planners that only read MCP settings from the checkout.
func WorkspaceConfig(binary, root string) ([]byte, error) {
	data, err := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"marshal": map[string]any{
		"command": binary,
		"args":    []string{"mcp", "serve", "--stdio", "--project", root, "--role", "marshal"},
	}}}, "", "  ")
	return append(data, '\n'), err
}

// WorkspaceConfigPath is Antigravity's checkout-local MCP settings file.
func WorkspaceConfigPath(root string) string {
	return filepath.Join(root, ".agents", "mcp_config.json")
}
