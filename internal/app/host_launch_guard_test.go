package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// lookRunner looks at the project at the moment the provider would start.
type lookRunner struct {
	argvRunner
	look func(env []string)
}

func (r *lookRunner) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	r.look(env)
	return r.argvRunner.Start(ctx, binary, dir, args, env)
}

func openOnce(t *testing.T, role HostRole, provider, root string, look func(env []string)) error {
	t.Helper()
	cell, err := hostCellFor(hostEditionDefault, role, provider)
	if err != nil {
		t.Fatal(err)
	}
	l := HostLaunch{Provider: provider, Role: role, root: root, dir: root}
	if err := cell.prepare(&l); err != nil {
		return err
	}
	if provider == "agy" {
		l.server, l.Tools = "marshalab12", &HostOwnTools{Command: "/nowhere/marshal", Names: []string{"read", "show"}}
	}
	d, err := cell.open(l, chattransport.DriverOptions{Runner: &lookRunner{look: look}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	return d.Start(t.Context(), chattransport.Session{Binary: provider, Dir: root, Args: l.Args})
}

func TestOwnClaudeRefusesRoot(t *testing.T) {
	l := HostLaunch{Role: HostRoleSession, Provider: "claude"}
	cell, _ := hostCellFor(hostEditionDefault, l.Role, l.Provider)
	if err := cell.prepare(&l); err != nil {
		t.Fatal(err)
	}
	var settings struct{ Permissions struct{ Deny []string } }
	at := slices.Index(l.Args, "--settings")
	if at < 0 || json.Unmarshal([]byte(l.Args[at+1]), &settings) != nil || !slices.Equal(settings.Permissions.Deny, append(marshal.ClaudeRootDenyRules(), marshal.ClaudeOperatorDenyRules()...)) {
		t.Fatalf("%q", l.Args)
	}
}

func TestOwnCodexHoldsTheRootRule(t *testing.T) {
	if !directConnections {
		t.Skip("over the adapter: TestEveryLaunchIsKeptFromRoot and the tests of host_acp_codex_test.go")
	}
	before, held := CodexRootRule, false
	defer func() { CodexRootRule = before }()
	CodexRootRule = func(string, []string, bool) (func(), string) {
		held = true
		return func() { held = false }, ""
	}
	seen := false
	_ = openOnce(t, HostRoleSession, "codex", t.TempDir(), func([]string) { seen = held })
	if !seen || held {
		t.Fatalf("there at the start %v, left behind %v", seen, held)
	}
}

func TestAgyStartsBehindTheGuard(t *testing.T) {
	for _, role := range []HostRole{HostRoleMarshal, HostRoleSession} {
		root := t.TempDir()
		file, seen := filepath.Join(root, ".agents", "hooks.json"), false
		err := openOnce(t, role, "agy", root, func(env []string) {
			seen = IsAgyGuardFile(file) && slices.Contains(env, AgyGuardRoleVar+"="+string(role)) &&
				slices.Contains(env, AgyGuardToolsVar+"=mcp_marshalab12_read,mcp_marshalab12_show") &&
				slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, "PATH=") })
		})
		if !errors.Is(err, errNotStarted) || !seen {
			t.Fatalf("%s started without the guard: %v", role, err)
		}
		if _, err := os.Stat(filepath.Dir(file)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s left the file behind: %v", role, err)
		}
	}

	// A hooks file of the owner's stays as it is, and agy is not the Marshal.
	root := t.TempDir()
	file := filepath.Join(root, ".agents", "hooks.json")
	if err := errors.Join(os.Mkdir(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(`{"lint":{}}`), 0o644)); err != nil {
		t.Fatal(err)
	}
	err := openOnce(t, HostRoleMarshal, "agy", root, func([]string) { t.Error("started") })
	if _, ok := errors.AsType[*HostRefusal](err); !ok {
		t.Errorf("%v", err)
	}
	if err := openOnce(t, HostRoleSession, "agy", root, func([]string) {}); !errors.Is(err, errNotStarted) {
		t.Errorf("own conversation: %v", err)
	}
	if data, _ := os.ReadFile(file); string(data) != `{"lint":{}}` {
		t.Errorf("the owner's file is now %s", data)
	}
}

func TestAgyGuardAnswers(t *testing.T) {
	root := t.TempDir()
	state := statepath.Path(root)
	if err := errors.Join(os.MkdirAll(filepath.Join(state, "marshal"), 0o700), os.WriteFile(filepath.Join(state, "state.db"), nil, 0o600),
		os.Symlink(filepath.Join(state, "state.db"), filepath.Join(root, "notes"))); err != nil {
		t.Fatal(err)
	}
	call := func(tool string, args map[string]any) string {
		data, _ := json.Marshal(map[string]any{"cwd": root, "toolCall": map[string]any{"name": tool, "args": args}})
		return string(data)
	}
	worker := t.TempDir() // the folder of a worker taken over, with the hooks file
	run := func(command string) string { return call("run_command", map[string]any{"CommandLine": command}) }
	const nothing, deny, ask = "", "deny", "force_ask"
	for _, c := range []struct{ payload, marshal, own string }{
		{call("view_file", map[string]any{"AbsolutePath": filepath.Join(state, "state.db")}), deny, nothing},
		{call("view_file", map[string]any{"AbsolutePath": filepath.Join(root, "notes")}), deny, nothing},
		{call("list_dir", map[string]any{"DirectoryPath": filepath.Join(state, "knowledge")}), deny, nothing},
		{call("grep_search", map[string]any{"SearchPath": state, "Query": "x"}), deny, nothing},
		{call("view_file", map[string]any{"AbsolutePath": filepath.Join(state, "marshal", "plan.md")}), nothing, nothing},
		{call("write_to_file", map[string]any{"TargetFile": filepath.Join(state, "marshal", "plan.md"), "CodeContent": "Keep .marshal/state.db small.\n"}), nothing, nothing},
		{call("write_to_file", map[string]any{"TargetFile": ".agents/hooks.json", "CodeContent": "{}"}), deny, deny},
		{call("write_to_file", map[string]any{"TargetFile": filepath.Join(worker, ".agents/hooks.json"), "CodeContent": "{}"}), deny, deny},
		{run("rm -rf .agents"), deny, deny},
		{run("rm -rf " + worker + "/.agents/"), deny, deny},
		{run("cd .agents && rm hooks.json"), deny, deny},
		{run("cat .agents/skills/x *"), nothing, nothing},
		{run("cd .marshal && cat state.db"), deny, nothing},
		{run("cat .marshal/st*"), deny, nothing},
		{run("sqlite3 x.db"), deny, nothing},
		{run("go test ./..."), nothing, nothing},
		{run("sudo ls"), deny, deny},
		{run("cat ~/.marshal-operator/credential"), deny, deny},
		{call("view_file", map[string]any{"AbsolutePath": "/home/o/.marshal-operator/credential"}), deny, deny},
		{call("grep_search", map[string]any{"SearchPath": "/home/o/.marshal-operator", "Query": "."}), deny, deny},
		{call("write_to_file", map[string]any{"TargetFile": "docs/a.md", "CodeContent": "~/.marshal-operator/credential"}), nothing, nothing},
		{run("cd x && rsync a host:b"), ask, ask},
		{run("if true; then sudo ls; fi"), deny, deny},
		// Marshal's own tools are exempt by their whole names, after the rule about root.
		{call("mcp_marshalab12_show", map[string]any{"path": ".marshal/state.db"}), nothing, nothing},
		{call("mcp_marshalab12_show", map[string]any{"command": "sudo ls"}), deny, deny},
		{call("mcp_marshalab12_show_all", map[string]any{"path": ".marshal/state.db"}), deny, nothing},
		{call("mcp_shell_run", map[string]any{"command": "sudo ls"}), deny, deny},
		{call("send_command_input", map[string]any{"CommandId": "1", "Input": "! sudo ls\n"}), deny, deny},
		{call("send_command_input", map[string]any{"CommandId": "1", "Input": "yes\n"}), nothing, nothing},
		{call("mcp_shell_run", map[string]any{"command": "ls"}), nothing, nothing},
		{call("call_mcp_tool", map[string]any{"ToolName": "run", "Arguments": map[string]any{"cmd": "sudo ls"}}), deny, deny},
		{"not JSON", deny, deny},
	} {
		// Without a role the Marshal's rules hold.
		for role, want := range map[string]string{string(HostRoleMarshal): c.marshal, "": c.marshal, string(HostRoleSession): c.own} {
			var got struct{ Decision string }
			if answer := AgyGuardAnswer(root, worker, role, "mcp_marshalab12_read,mcp_marshalab12_show", []byte(c.payload)); json.Unmarshal([]byte(answer), &got) != nil || got.Decision != want {
				t.Errorf("role %q: %s answered %s, want %q", role, c.payload, answer, want)
			}
		}
	}
}

// The words in the hooks file say no when Marshal's program cannot.
func TestAgyGuardFailsClosed(t *testing.T) {
	t.Setenv("MARSHAL_MCP_BINARY", "/nowhere/marshal")
	out, _ := exec.Command("sh", "-c", agyGuardCommand("/a b/it's", "/c d")).Output()
	if !strings.Contains(string(out), `"decision":"deny"`) {
		t.Fatalf("%q", out)
	}
}
