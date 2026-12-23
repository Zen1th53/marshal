package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/usage"
)

// maxProjectServers is the largest .mcp.json that is read.
const maxProjectServers = 1 << 20

// projectClaudeServers are the tool servers that the project itself names in its
// .mcp.json. The Marshal's Claude is told to use only the servers of its launch,
// so they are given to it there. Left out are the ones the owner turned off in
// Claude Code, one that takes the name of Marshal's own, and any that Claude Code
// could not read: one of those in the launch would stop the whole chat.
func projectClaudeServers(root string) map[string]json.RawMessage {
	path := filepath.Join(root, ".mcp.json")
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() > maxProjectServers {
		return nil
	}
	var file struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if !readJSONFile(path, &file) {
		return nil
	}
	off := claudeServersTurnedOff(root)
	for name, server := range file.Servers {
		if name == "" || name == "marshal" || slices.Contains(off, name) || !claudeReadsServer(server) {
			delete(file.Servers, name)
		}
	}
	return file.Servers
}

// claudeReadsServer reports whether an entry is a program or an address in the
// form Claude Code documents.
func claudeReadsServer(data json.RawMessage) bool {
	var server struct {
		Type    string            `json:"type"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	if json.Unmarshal(data, &server) != nil {
		return false
	}
	switch server.Type {
	case "", "stdio":
		return strings.TrimSpace(server.Command) != ""
	case "http", "sse", "ws":
		return strings.TrimSpace(server.URL) != ""
	}
	return false
}

// claudeServersTurnedOff are the servers the owner rejected or switched off in
// Claude Code, in any of its settings files or for this project.
func claudeServersTurnedOff(root string) []string {
	home := os.Getenv("CLAUDE_CONFIG_DIR")
	if home == "" {
		if user, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(user, ".claude")
		}
	}
	var off []string
	for _, path := range []string{filepath.Join(home, "settings.json"), filepath.Join(root, ".claude", "settings.json"), filepath.Join(root, ".claude", "settings.local.json")} {
		var settings struct {
			Rejected []string `json:"disabledMcpjsonServers"`
		}
		if readJSONFile(path, &settings) {
			off = append(off, settings.Rejected...)
		}
	}
	var state struct {
		Projects map[string]struct {
			Rejected []string `json:"disabledMcpjsonServers"`
			Off      []string `json:"disabledMcpServers"`
		} `json:"projects"`
	}
	if readJSONFile(usage.ClaudeConfigFile(), &state) {
		folders := []string{root}
		if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
			folders = append(folders, real)
		}
		for _, folder := range folders {
			off = append(append(off, state.Projects[folder].Rejected...), state.Projects[folder].Off...)
		}
	}
	return off
}

func readJSONFile(path string, into any) bool {
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, into) == nil
}
