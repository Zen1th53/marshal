package sessionmcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestMarshalMCPInvocationConfiguration(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MARSHAL_MCP_BINARY", binary)
	root := t.TempDir()
	marker := filepath.Join(root, ".mcp.json")
	if err := os.WriteFile(marker, []byte("existing project configuration"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"codex", "claude", "agy"} {
		t.Run(provider, func(t *testing.T) {
			args, env, cleanup, err := ConfigureMarshal(provider, root, []string{"exec", "prompt"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			var config string
			if provider == "codex" {
				if !strings.Contains(strings.Join(args, " "), "mcp_servers.marshal.startup_timeout_sec=8") {
					t.Fatal("Codex has no invocation-local Marshal MCP startup deadline")
				}
				if args[len(args)-1] != "prompt" {
					t.Fatal("MCP flags replaced the prompt")
				}
				if workerlaunch.OSConfinement && runtime.GOOS == "darwin" {
					if !strings.Contains(strings.Join(args, " "), `mcp_servers.marshal.command="/usr/bin/nc"`) {
						t.Fatal("missing scoped relay")
					}
				} else if !strings.Contains(strings.Join(args, " "), "--role") {
					t.Fatal("missing fixed role")
				}
			}
			if provider == "claude" {
				for i, arg := range args {
					if arg == "--mcp-config" {
						config = args[i+1]
					}
				}
				info, err := os.Stat(config)
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatal("session config is not private")
				}
				data, err := os.ReadFile(config)
				if err != nil || !strings.Contains(string(data), root) {
					t.Fatal("missing project binding")
				}
			}
			if provider == "agy" {
				if len(env) != 1 || !strings.HasPrefix(env[0], "MARSHAL_KNOWLEDGE_MCP=") {
					t.Fatal("missing bound shell transport")
				}
				var command []string
				if err := json.Unmarshal([]byte(strings.TrimPrefix(env[0], "MARSHAL_KNOWLEDGE_MCP=")), &command); err != nil || len(command) == 0 {
					t.Fatal("invalid transport argv")
				}
			}
			cleanup()
			if config != "" {
				if _, err := os.Stat(config); !os.IsNotExist(err) {
					t.Fatal("invocation config survived cleanup")
				}
			}
			data, err := os.ReadFile(marker)
			if err != nil || string(data) != "existing project configuration" {
				t.Fatal("provider project config changed")
			}
		})
	}
}

func TestMarshalKnowledgeProviderMatchesConfigureMarshal(t *testing.T) {
	t.Setenv("MARSHAL_MCP_BINARY", "/bin/sh")
	for _, provider := range []string{"codex", "claude", "agy", "antigravity", "opencode", "unknown"} {
		_, _, cleanup, err := ConfigureMarshal(provider, t.TempDir(), []string{"x"}, nil)
		cleanup()
		if (err == nil) != MarshalKnowledgeProvider(provider) {
			t.Fatalf("%s: MarshalKnowledgeProvider=%v but ConfigureMarshal err=%v", provider, MarshalKnowledgeProvider(provider), err)
		}
	}
}

// OpenCode runs the Marshal's own turns with the read-only Marshal MCP
// server, but that does not make it an eligible reviewer, verifier or final
// checker: the role set stays as it was.
func TestOpenCodeRunsMarshalTurnsWithoutBecomingARoleProvider(t *testing.T) {
	if MarshalProvider("opencode") {
		t.Fatal("OpenCode became a role provider")
	}
	for _, provider := range []string{"codex", "claude", "agy", "antigravity"} {
		if !MarshalProvider(provider) || !MarshalKnowledgeProvider(provider) {
			t.Fatalf("%s lost its Marshal MCP support", provider)
		}
	}
}

// The Marshal's OpenCode turn gets the marshal server in
// OPENCODE_CONFIG_CONTENT, merged into the person's own configuration
// (inherited from this process when the launch names none); args and the
// project's own files are untouched.
func TestOpenCodeMarshalMCPConfiguration(t *testing.T) {
	t.Setenv("MARSHAL_MCP_BINARY", "/bin/sh")
	binary, err := filepath.EvalSymlinks("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{"model":"own/model","mcp":{"mine":{"type":"local","command":["true"]}}}`)
	args, env, cleanup, err := ConfigureMarshal("opencode", root, []string{"run", "prompt"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if strings.Join(args, " ") != "run prompt" {
		t.Fatalf("args changed: %q", args)
	}
	if len(env) != 1 || !strings.HasPrefix(env[0], "OPENCODE_CONFIG_CONTENT=") {
		t.Fatalf("env = %q", env)
	}
	var config struct {
		Model string `json:"model"`
		MCP   map[string]struct {
			Type    string   `json:"type"`
			Command []string `json:"command"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(env[0], "OPENCODE_CONFIG_CONTENT=")), &config); err != nil {
		t.Fatal(err)
	}
	server := config.MCP["marshal"]
	want := []string{binary, "mcp", "serve", "--stdio", "--project", root, "--role", "marshal"}
	if config.Model != "own/model" || len(config.MCP["mine"].Command) == 0 || server.Type != "local" || strings.Join(server.Command, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("config = %+v", config)
	}
	// A configuration the launch names itself wins over the inherited one.
	_, env, _, err = ConfigureMarshal("opencode", root, nil, []string{`OPENCODE_CONFIG_CONTENT={"model":"named/model"}`, "KEEP=1"})
	if err != nil || len(env) != 2 || env[0] != "KEEP=1" || !strings.Contains(env[1], `"named/model"`) || strings.Contains(env[1], "own/model") {
		t.Fatalf("named configuration: %q %v", env, err)
	}
	t.Setenv("OPENCODE_CONFIG_CONTENT", "not json")
	if _, _, _, err := ConfigureMarshal("opencode", root, nil, nil); err == nil {
		t.Fatal("a malformed configuration was replaced silently")
	}
}

func TestDarwinCodexMCPRelayIsScopedAndReconnects(t *testing.T) {
	if !workerlaunch.OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("macOS relay")
	}
	if err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").Run(); err != nil {
		t.Skipf("test runner is already sandboxed: %v", err)
	}
	socket, closeRelay, err := StartCodexRelay("/bin/cat", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeRelay)
	if out, err := workerlaunch.CombinedOutput(exec.Command("/usr/bin/nc", "-z", "-U", socket)); err == nil {
		t.Fatalf("unrelated worker socket access: %v: %s", err, out)
	}

	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexec /usr/bin/nc -U \"$TEST_RELAY\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal([]string{"-U", socket})
	root := t.TempDir()
	for _, input := range []string{"first turn\n", "resumed turn\n"} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		cmd := exec.CommandContext(ctx, binary, "exec", "-s", "read-only", "-c", "mcp_servers.marshal.args="+string(data))
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "TEST_RELAY="+socket)
		cmd.Stdin = strings.NewReader(input)
		output, err := workerlaunch.Output(cmd)
		cancel()
		if err != nil || string(output) != input {
			t.Fatalf("scoped relay: wanted %q, got %q, %v", input, output, err)
		}
	}
}
