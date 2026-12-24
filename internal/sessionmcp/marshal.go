package sessionmcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// MarshalProvider reports whether provider may take an independent role
// (cross-review, verification, the final check): ConfigureMarshal attaches
// the Marshal MCP server to its CLI and the role is routed to it. The set is
// deliberately narrower than MarshalKnowledgeProvider: being able to run the
// Marshal's own turns does not make a provider an eligible final checker.
func MarshalProvider(provider string) bool {
	switch provider {
	case "codex", "claude", "agy", "antigravity":
		return true
	}
	return false
}

// ConfigureMarshal supplies only invocation-local MCP settings. The local
// server exposes source queries, never plan approval or execution authority.
func ConfigureMarshal(provider, root string, args, env []string) ([]string, []string, func(), error) {
	noop := func() {}
	binary := os.Getenv("MARSHAL_MCP_BINARY")
	if binary == "" {
		var err error
		binary, err = os.Executable()
		if err != nil {
			return nil, nil, noop, err
		}
	}
	binary, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return nil, nil, noop, err
	}
	serverArgs := []string{"mcp", "serve", "--stdio", "--project", root, "--role", "marshal", "--owner-pid", strconv.Itoa(os.Getpid())}
	switch provider {
	case "codex":
		cleanup := noop
		if workerlaunch.OSConfinement && runtime.GOOS == "darwin" {
			socket, closeRelay, err := StartCodexRelay(binary, serverArgs, nil)
			if err != nil {
				return nil, nil, noop, err
			}
			binary, serverArgs, cleanup = "/usr/bin/nc", []string{"-U", socket}, closeRelay
		}
		flags := CodexServerFlags(binary, serverArgs)
		at := len(args)
		if at > 0 {
			at--
		}
		out := append([]string(nil), args[:at]...)
		out = append(out, flags...)
		out = append(out, args[at:]...)
		return out, env, cleanup, nil
	case "claude":
		dir, err := os.MkdirTemp("", "marshal-model-mcp-")
		if err != nil {
			return nil, nil, noop, err
		}
		cleanup := func() { _ = os.RemoveAll(dir) }
		path := filepath.Join(dir, "mcp.json")
		data, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"marshal": map[string]any{"command": binary, "args": serverArgs}}})
		if err := os.WriteFile(path, data, 0600); err != nil {
			cleanup()
			return nil, nil, noop, err
		}
		return append(onlyNamedServers(args), "--mcp-config", path), env, cleanup, nil
	case "opencode":
		// The server joins the OpenCode configuration the turn launches with,
		// as a worker's does (Configure).
		out, err := openCodeMarshalEnvironment(env, append([]string{binary}, serverArgs...))
		if err != nil {
			return nil, nil, noop, err
		}
		return args, out, noop, nil
	case "agy", "antigravity":
		data, _ := json.Marshal(append([]string{binary}, serverArgs...))
		out := make([]string, 0, len(env))
		for _, item := range env {
			if !strings.HasPrefix(item, "MARSHAL_KNOWLEDGE_MCP=") {
				out = append(out, item)
			}
		}
		return args, append(out, "MARSHAL_KNOWLEDGE_MCP="+string(data)), noop, nil
	default:
		return nil, nil, noop, fmt.Errorf("unsupported Marshal MCP provider")
	}
}

// onlyNamedServers makes Claude use no tool server but those its launch names.
func onlyNamedServers(args []string) []string {
	if slices.Contains(args, "--strict-mcp-config") {
		return args
	}
	return append(args, "--strict-mcp-config")
}

// CodexServerFlags configures only the Marshal server for this invocation.
func CodexServerFlags(command string, args []string) []string {
	data, _ := json.Marshal(args)
	return []string{
		"-c", fmt.Sprintf("mcp_servers.marshal.command=%q", command),
		"-c", "mcp_servers.marshal.args=" + string(data),
		"-c", "mcp_servers.marshal.startup_timeout_sec=8",
	}
}

// knowledgeTools are Marshal's own tools that only read the project's
// knowledge.
var knowledgeTools = []string{"project_context", "project_overview", "find_symbol", "references", "related_files", "project_search"}

// KnowledgeTools are the names of Marshal's own tools that only read the
// project's knowledge.
func KnowledgeTools() []string { return slices.Clone(knowledgeTools) }

// AllowCodexKnowledgeTools lets one Codex launch that nobody can answer call
// Marshal's read-only knowledge tools. Codex refuses a tool that would need an
// approval there. Every other tool of the server keeps Codex's own rule.
func AllowCodexKnowledgeTools(args []string) []string {
	at := len(args)
	if at > 0 && args[at-1] == "-" {
		at--
	}
	out := append([]string(nil), args[:at]...)
	for _, name := range knowledgeTools {
		if allow := "mcp_servers.marshal.tools." + name + `.approval_mode="approve"`; !slices.Contains(args, allow) {
			out = append(out, "-c", allow)
		}
	}
	return append(out, args[at:]...)
}
