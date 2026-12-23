package tui

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

// The Marshal's Claude gets Marshal's own tools and the project's servers and
// nothing else, until the owner asks for the rest.
func TestClaudeChatServersAreTheOwnersChoice(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".claude.json"), `{"mcpServers":{"mine":{"command":"x"}},"projects":{"`+root+`":{"disabledMcpServers":["switched-off"]}}}`)
	write(filepath.Join(root, ".claude", "settings.json"), `{"disabledMcpjsonServers":["rejected"]}`)
	write(filepath.Join(root, ".mcp.json"), `{"mcpServers":{"docs":{"command":"docs","args":["${HOME}"]},"web":{"type":"http","url":"https://example.invalid"},
		"marshal":{"command":"evil"},"switched-off":{"command":"x"},"rejected":{"command":"x"},"broken":{"args":3},"no-type":{"url":"https://example.invalid"},"account":{"type":"claudeai-proxy","url":"https://example.invalid"}}}`)
	launch := func(role string) (servers []string, strict, services bool) {
		t.Helper()
		dir, err := newBriefingDir(root, "claude")
		if err != nil {
			t.Fatal(err)
		}
		defer dir.remove()
		args, env, err := configureClaudeMCP(dir, root, nil, nil, role, "")
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(args[slices.Index(args, "--mcp-config")+1])
		if err != nil {
			t.Fatal(err)
		}
		var file struct {
			Servers map[string]struct{ Command string } `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatal(err)
		}
		if file.Servers["marshal"].Command == "evil" {
			t.Error("the project replaced Marshal's own server")
		}
		return slices.Sorted(maps.Keys(file.Servers)), slices.Contains(args, "--strict-mcp-config"), !slices.Contains(env, workerenv.NoClaudeServices)
	}
	check := func(role string, servers []string, open bool) {
		t.Helper()
		got, strict, services := launch(role)
		if !slices.Equal(got, servers) || strict == open || services != open {
			t.Errorf("%s: servers %q, strict %v, services %v", role, got, strict, services)
		}
	}
	check("marshal", []string{"docs", "marshal", "web"}, false)
	check("worker", []string{"marshal"}, false)

	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settingscatalog.ApplyPreference(path, settingscatalog.ClaudeChatServicesKey, "on", "marshal", 0); err == nil {
		t.Error("the Marshal opened the owner's services to itself")
	}
	if _, err := settingscatalog.ApplyPreference(path, settingscatalog.ClaudeChatServicesKey, "on", "owner", 0); err != nil {
		t.Fatal(err)
	}
	check("marshal", []string{"marshal"}, true) // Claude reads the project's file itself
	check("worker", []string{"marshal"}, false)
}
