//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// A Claude worker without a window gets the whole list of servers that its
// settings name, whatever it has for a terminal: nothing is left out because
// its input is not one.
func TestClaudeWorkerGetsItsWholeServerList(t *testing.T) {
	servers := func(data []byte) []string {
		var config struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &config); err != nil {
			t.Fatalf("%v: %s", err, data)
		}
		var names []string
		for name := range config.Servers {
			names = append(names, name)
		}
		slices.Sort(names)
		return names
	}
	configOf := func(args []string) string {
		for i, arg := range args {
			if arg == "--mcp-config" && i+1 < len(args) {
				return args[i+1]
			}
			if value, ok := strings.CutPrefix(arg, "--mcp-config="); ok {
				return value
			}
		}
		t.Fatalf("no server list in %q", args)
		return ""
	}
	w := workerWorkspace(t)
	args, _, cleanup, err := ConfigureWorkerMCP("claude", w.workDir, "synthetic", nil, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(configOf(args))
	cleanup()
	if err != nil {
		t.Fatal(err)
	}
	want := servers(data)
	if len(want) == 0 {
		t.Fatalf("the settings name no server: %s", data)
	}

	dir := t.TempDir()
	binary := filepath.Join(dir, "claude")
	script := `#!/bin/sh
printf '%s\n' "$@" > "${0%/*}/args"
readlink /proc/$$/fd/0 > "${0%/*}/stdin"
while [ "$#" -gt 0 ]; do
  case "$1" in
    --mcp-config) cat "$2" > "${0%/*}/servers" ;;
    --mcp-config=*) cat "${1#--mcp-config=}" > "${0%/*}/servers" ;;
  esac
  shift
done
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error { return nil }))
	inner := driver.Claude(binary)
	d := w.workerTransport().TaskDriver(inner, w.workerOptions(nil, inner))
	req := workerRequest(t, w, "RUN", "a")
	req.Task.Worker = "claude"
	h, err := d.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = d.Wait(t.Context(), h)
	data, err = os.ReadFile(filepath.Join(dir, "servers"))
	if err != nil {
		text, _ := os.ReadFile(filepath.Join(dir, "args"))
		t.Fatalf("%v; arguments: %s", err, text)
	}
	if got := servers(data); !slices.Equal(got, want) {
		t.Errorf("the worker got %q, its settings name %q", got, want)
	}
	if stdin, err := os.ReadFile(filepath.Join(dir, "stdin")); err != nil || strings.TrimSpace(string(stdin)) != os.DevNull {
		t.Errorf("the worker reads from %q, %v", stdin, err)
	}
	if left, _ := filepath.Glob(statepath.Path(w.workDir, "briefing", "worker-*")); len(left) != 0 {
		t.Errorf("settings were left behind: %q", left)
	}
}
