package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/marshal/driver/acpworker"
)

func codexWorkerLine(tree string, more ...string) []string {
	return append([]string{"exec", "--json", "-C", tree, "--sandbox", "workspace-write", "--add-dir", "/cache", "--model", "gpt-5.5", "the task"}, more...)
}

// A Codex worker has over the adapter the sandbox, model and tools of its
// command line, with the owner's own additions. Nobody but the worker's process
// answers its requests.
func TestCodexWorkerLaunchOverTheAdapter(t *testing.T) {
	home, tree := t.TempDir(), t.TempDir()
	own := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"HOME=" + home, "CODEX_HOME=" + home}
	own("approval_policy = 'never'\nsandbox_mode = 'danger-full-access'\n[sandbox_workspace_write]\nwritable_roots = ['/mine']\n")
	a, err := codexWorkerOverACP(tree, codexWorkerLine(tree, "-c", `model_reasoning_effort="high"`, "-c", `mcp_servers.marshal.command="/bin/marshal"`), env)
	if err != nil {
		t.Fatal(err)
	}
	if c := a.Codex; c.Brief != "the task" || c.Mode != "workspace-write" || c.Model != "gpt-5.5" || c.Level != "high" || !slices.Equal(c.Folders, []string{"/cache"}) {
		t.Errorf("the task: %+v", a.Codex)
	}
	var config struct {
		Approval string `json:"approval_policy"`
		Reviewer string `json:"approvals_reviewer"`
		Sandbox  string `json:"sandbox_mode"`
		Details  struct {
			Roots   []string `json:"writable_roots"`
			Network bool     `json:"network_access"`
		} `json:"sandbox_workspace_write"`
		Projects map[string]struct {
			Trust string `json:"trust_level"`
		} `json:"projects"`
		Servers map[string]any `json:"mcp_servers"`
	}
	settings, named := strings.CutPrefix(a.Env[0], "CODEX_CONFIG=")
	if !named || json.Unmarshal([]byte(settings), &config) != nil {
		t.Fatalf("the settings: %q", a.Env)
	}
	if config.Approval != "on-request" || config.Reviewer != "user" || config.Sandbox != "workspace-write" || config.Details.Network ||
		!slices.Contains(config.Details.Roots, "/mine") || !slices.Contains(config.Details.Roots, "/cache") || len(config.Details.Roots) != 2 ||
		config.Projects[tree].Trust != "untrusted" || config.Servers["marshal"] == nil {
		t.Errorf("the settings: %s", settings)
	}
	if !slices.Contains(a.Without, "CODEX_PATH") {
		t.Error("the owner's environment could name another program")
	}

	for name, c := range map[string]struct {
		own  string
		args []string
	}{
		"no sandbox":         {"", []string{"exec", "--json", "-C", tree, "the task"}},
		"two sandboxes":      {"", codexWorkerLine(tree, "--sandbox", "danger-full-access")},
		"another folder":     {"", codexWorkerLine("/elsewhere")},
		"an approval":        {"", codexWorkerLine(tree, "-c", `approval_policy="never"`)},
		"a profile":          {"", codexWorkerLine(tree, "-c", `default_permissions="mine"`)},
		"an unknown option":  {"", codexWorkerLine(tree, "--skip-git-repo-check", "x")},
		"no task":            {"", codexWorkerLine(tree)[:10]},
		"an answer's schema": {"", codexWorkerLine(tree, "--output-schema", "/x.json")},
		"unreadable":         {"sandbox_mode = ?\n", codexWorkerLine(tree)},
	} {
		own(c.own)
		if _, err := codexWorkerOverACP(tree, c.args, env); err == nil {
			t.Errorf("%s: the adapter would be used", name)
		}
	}
}

type unwantedAdapters struct{ standInAdapters }

func (unwantedAdapters) Wanted(string) bool { return false }

// Workers of the default edition go over the adapter where the conversations do.
// When they do not, the command line does the work, and Activity says why, once.
func TestWorkersOverTheAdapter(t *testing.T) {
	drivers := hostWorkerDrivers(hostEditionDefault, func(name string) string { return "/bin/" + name })
	var told []string
	routeWorkers(drivers, func(line string) { told = append(told, line) })
	for provider, on := range map[string]bool{"claude": claudeWorkersOverACP, "codex": codexWorkersOverACP, "agy": false} {
		if d := drivers[provider].(driver.Native); (d.Route != nil) != on {
			t.Errorf("%s: a way over the adapter: %v", provider, d.Route != nil)
		}
	}
	tree := t.TempDir()
	req := driver.Request{Worktree: tree, Task: marshal.Task{Worker: "claude"}}
	args := []string{"-p", "the task"}
	r := &workerRoutes{provider: "claude", tell: func(line string) { told = append(told, line) }}
	route := func(a ACPAdapters, binary string) *driver.Route {
		t.Helper()
		defer SetACPAdapters(a)()
		got, err := r.route(context.Background(), req, binary, args, nil)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if hostEdition() == hostEditionGoverned {
		if route(standInAdapters{}, "/bin/claude") != nil {
			t.Error("the governed edition is changed")
		}
		return
	}
	if route(unwantedAdapters{}, "/bin/claude") != nil || len(told) != 0 {
		t.Errorf("the owner turned it off: %q", told)
	}
	const why = "Claude Code is running on Marshal's own connection: this machine has no Node.js."
	for range 2 {
		if route(standInAdapters{problem: why}, "/bin/claude") != nil {
			t.Error("there is no adapter")
		}
	}
	if !slices.Equal(told, []string{why}) {
		t.Errorf("Activity: %q", told)
	}
	blamed := 0
	run := route(standInAdapters{blamed: &blamed}, "/bin/claude")
	if run == nil {
		t.Fatal("the adapter is not used")
	}
	if line := strings.Join(run.Args, "\n"); !strings.Contains(line, "CLAUDE_CODE_EXECUTABLE=/bin/claude") || !strings.HasSuffix(line, "/bin/claude\n-p\nthe task") {
		t.Errorf("started with %s", line)
	}
	// A sign-in or a launch that does not fit is not the fault of the version.
	for _, c := range []acpworker.Connection{{Reason: "not signed in", NotAdapter: true}, {Reason: "it ended"}} {
		c.Type, c.Subtype = "system", "marshal_connection"
		line, _ := json.Marshal(c)
		run = route(standInAdapters{blamed: &blamed}, "/bin/claude")
		run.Line(line)
		run.Done(0)
	}
	if blamed != 1 || len(told) != 3 || !strings.Contains(told[2], "did not open the session (it ended)") {
		t.Errorf("blamed %d times; Activity: %q", blamed, told)
	}
}
