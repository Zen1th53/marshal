package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/adapter/opencode"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/marshal/driver/openacp"
	"github.com/Zen1th53/marshal/internal/netpolicy"
	"github.com/Zen1th53/marshal/internal/sandbox"
)

// rootLaunch is what a provider's program is given at its start.
type rootLaunch struct {
	args, env []string
	codexRule bool // a rules file that Codex reads, with exactly Marshal's rule
	agyGuard  bool // Marshal's hooks file in the folder agy works in
	wall      bool // behind the operating system's wall, as no user but the owner
}

const (
	byRule    = "the rule"
	byNoShell = "no shell"
	bySandbox = "Codex's sandbox"
	byWall    = "the read-only wall"
)

// holds says what keeps the program from a command as root, or nothing.
func (l rootLaunch) holds(provider string) string {
	after := func(flag string) string {
		if at := slices.Index(l.args, flag); at >= 0 && at+1 < len(l.args) {
			return l.args[at+1]
		}
		return ""
	}
	denies := func(rules []string) bool {
		var settings struct{ Permissions struct{ Deny []string } }
		_ = json.Unmarshal([]byte(after("--settings")), &settings)
		return !slices.ContainsFunc(rules, func(r string) bool { return !slices.Contains(settings.Permissions.Deny, r) })
	}
	switch provider {
	case "claude":
		if denies(marshal.ClaudeRootDenyRules()) {
			return byRule
		}
		// Restricted mode has no shell unless --tools names it.
		if slices.Contains(l.args, "--restricted") && !strings.Contains(after("--tools"), "Bash") {
			return byNoShell
		}
	case "codex":
		if l.codexRule {
			return byRule
		}
		line := strings.Join(l.args, " ")
		if !strings.Contains(line, "danger") && (strings.Contains(line, "-s read-only") || strings.Contains(line, "--sandbox workspace-write") ||
			strings.Contains(line, `sandbox_mode="workspace-write"`) || strings.Contains(line, `default_permissions="marshal_planner"`)) {
			return bySandbox
		}
	case "agy":
		if l.agyGuard || denies(marshal.AgyRootDenyRules()) {
			return byRule
		}
		if l.wall {
			return byWall
		}
	case "opencode":
		// The last entry is the one a process reads.
		for _, entry := range slices.Backward(l.env) {
			if content, ok := strings.CutPrefix(entry, "OPENCODE_CONFIG_CONTENT="); ok {
				var config struct {
					Permission struct{ Bash map[string]string }
				}
				if json.Unmarshal([]byte(content), &config) != nil {
					return ""
				}
				for _, program := range marshal.RootCommandPrograms() {
					if config.Permission.Bash[program+" *"] != "deny" {
						return ""
					}
				}
				return byRule
			}
		}
	}
	return ""
}

type launchCapture struct{ rootLaunch }

func (c *launchCapture) Run(_ context.Context, command adapter.Command) (adapter.ProcessResult, error) {
	c.args, c.env = command.Args, command.Env
	return adapter.ProcessResult{ExitCode: 1}, nil
}

// No program that Marshal starts can run a command as root: every provider in
// every role of both editions. A cell says what holds there, so a launch that
// loses its rule fails here. The worker and the reviewer are those of the
// edition this test is built for.
func TestEveryLaunchIsKeptFromRoot(t *testing.T) {
	hostTestHome(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("MARSHAL_CODEX_TRUST_PROFILE", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	before, held := CodexRootRule, false
	t.Cleanup(func() { CodexRootRule = before })
	CodexRootRule = func(string, []string, bool) (func(), string) {
		held = true
		return func() { held = false }, ""
	}
	edition := hostEdition()
	want := map[hostCellKey]string{
		{hostEditionDefault, HostRoleMarshal, "claude"}:  byNoShell,
		{hostEditionDefault, HostRoleMarshal, "codex"}:   bySandbox,
		{hostEditionGoverned, HostRoleMarshal, "claude"}: byNoShell,
		{hostEditionGoverned, HostRoleMarshal, "codex"}:  bySandbox, // and the chat adds the rules file: internal/tui
		{hostEditionGoverned, HostRoleMarshal, "agy"}:    byWall,
		{hostEditionDefault, HostRoleWorker, "codex"}:    bySandbox,
		{edition, "reviewer", "claude"}:                  byNoShell,
		{edition, "reviewer", "codex"}:                   bySandbox,
	}
	if !directConnections { // every session over the adapter names the rule too
		delete(want, hostCellKey{hostEditionDefault, HostRoleMarshal, "claude"})
		delete(want, hostCellKey{edition, "reviewer", "claude"})
	}
	check := func(t *testing.T, key hostCellKey, l rootLaunch) {
		t.Helper()
		expected := want[key]
		if expected == "" {
			expected = byRule
		}
		if got := l.holds(key.provider); got != expected {
			t.Errorf("held by %q, want %q; started with %q", got, expected, l.args)
		}
	}
	for _, e := range []string{hostEditionDefault, hostEditionGoverned} {
		for _, role := range []HostRole{HostRoleMarshal, HostRoleSession, HostRoleWorker, "reviewer"} {
			for _, provider := range providerspec.IDs() {
				if (role == HostRoleWorker || role == "reviewer") && e != edition {
					continue
				}
				key := hostCellKey{e, role, provider}
				t.Run(strings.Join([]string{e, string(role), provider}, " "), func(t *testing.T) {
					if role == "reviewer" {
						if !slices.Contains(MarshalProviders(), provider) {
							return // this edition has no such reviewer
						}
						if !directConnections && (provider == "claude" || provider == "codex") {
							check(t, key, adapterReviewerLaunch(t, provider))
							return
						}
						check(t, key, reviewerLaunch(t, provider))
						return
					}
					cell, err := hostCellFor(e, role, provider)
					if _, refused := errors.AsType[*HostRefusal](err); refused {
						return // nothing is started
					}
					if err != nil {
						t.Fatal(err)
					}
					if role == HostRoleWorker {
						check(t, key, workerRootLaunch(t, provider, cell))
						return
					}
					root := t.TempDir()
					l := HostLaunch{Provider: provider, Role: role, Args: preparedArgs(provider, root, role, e == hostEditionGoverned, false), root: root, dir: root}
					if err := cell.prepare(&l); err != nil {
						t.Fatal(err)
					}
					if !directConnections && (provider == "claude" || provider == "codex") {
						if e == edition { // this build has no way to start the other one
							if provider == "codex" && role == HostRoleMarshal {
								l.Args = marshalsCodexArgs(root)
							}
							check(t, key, adapterRootLaunch(t, l, func() bool { return held }))
						}
						return
					}
					started := false
					runner := &startRunner{look: func(dir string, args, env []string) {
						started = true
						check(t, key, rootLaunch{args: args, env: env, codexRule: held, wall: cell.wall, agyGuard: IsAgyGuardFile(filepath.Join(dir, ".agents", "hooks.json"))})
					}}
					d, err := cell.open(l, chattransport.DriverOptions{Runner: runner})
					if err != nil {
						t.Fatal(err)
					}
					defer d.Close()
					if err := d.Start(t.Context(), chattransport.Session{Binary: provider, Dir: l.dir, Args: l.Args, Env: l.Env}); !errors.Is(err, errNotStarted) || !started {
						t.Fatalf("started %v: %v", started, err)
					}
				})
			}
		}
	}
}

func workerRootLaunch(t *testing.T, provider string, cell hostCell) rootLaunch {
	t.Helper()
	switch d := cell.worker("/bin/" + provider).(type) {
	case driver.Native:
		return rootLaunch{args: d.Args(driver.Request{Worktree: t.TempDir(), Brief: "do it"})}
	case *openacp.Driver:
		// Its environment is built by the same function as the adapter's.
	}
	capture := &launchCapture{}
	request := adapter.Request{TaskID: "task", Title: "fix", Worktree: t.TempDir()}
	switch provider {
	case "claude":
		_, _ = claude.New("claude", capture).Run(t.Context(), request)
	case "opencode":
		_, _ = opencode.NewWithRequiredVersion("opencode", capture, "", "").Run(t.Context(), request)
	case "codex":
		_, _ = codex.New("codex", capture).Run(t.Context(), request)
		// Its home inside the sandbox is the one the sign-in broker prepares.
		broker, err := netpolicy.NewCredentialBroker("codex", "", "synthetic")
		if err != nil {
			t.Fatal(err)
		}
		roots, err := sandbox.SystemRootBundle()
		if err != nil {
			t.Skip("this computer has no root certificates in a file")
		}
		home := t.TempDir()
		env, err := broker.Prepare(home, "/home/marshal", roots)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range env {
			if inside, ok := strings.CutPrefix(entry, "CODEX_HOME=/home/marshal/"); ok {
				rule, _ := os.ReadFile(filepath.Join(home, inside, "rules", "marshal-root.rules"))
				capture.codexRule = string(rule) == marshal.CodexRootDenyRule() && !slices.Contains(capture.args, "--ignore-rules")
			}
		}
	default:
		t.Fatalf("no launch of a %s worker is known here", provider)
	}
	return capture.rootLaunch
}

// reviewerLaunch runs one turn of a review with a program that only writes down
// how it was started. What the turn makes of the empty answer does not matter.
func reviewerLaunch(t *testing.T, provider string) rootLaunch {
	t.Helper()
	dir := t.TempDir()
	bin, out := filepath.Join(dir, provider), filepath.Join(dir, "start")
	script := "#!/bin/sh\nprintf '%s\\0' \"$@\" > '" + out + ".args'\nprintf '%s' \"$OPENCODE_CONFIG_CONTENT\" > '" + out + ".config'\nprintf '{}\\n'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cli := &MarshalCLI{Provider: provider, Binary: bin, Dir: dir}
	var review marshal.Review
	turnErr := cli.turn(requiredMarshalTestContext(t, cli), "Review only.", marshalReviewSchema, &review)
	args, err := os.ReadFile(out + ".args")
	if err != nil {
		t.Fatalf("the reviewer was not started: %v", turnErr)
	}
	config, _ := os.ReadFile(out + ".config")
	return rootLaunch{args: strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00"), env: []string{"OPENCODE_CONFIG_CONTENT=" + string(config)}}
}

type eventsAdapter struct {
	adapter.Adapter
	result adapter.Result
}

func (a eventsAdapter) Run(context.Context, adapter.Request) (adapter.Result, error) {
	return a.result, nil
}

// A command as root that Codex declined leaves one line in Activity for the
// worker's run, another declined command none.
func TestCodexWorkerRefusedRootIsTold(t *testing.T) {
	declined := func(command string) map[string]any {
		return map[string]any{"type": "item.completed", "item": map[string]any{"type": "command_execution", "command": command, "status": "declined"}}
	}
	ran := declined("sudo ls")
	ran["item"].(map[string]any)["status"] = "completed"
	for name, c := range map[string]struct {
		events []map[string]any
		lines  int
	}{
		"root twice":    {[]map[string]any{declined("/bin/bash -lc 'sudo ls'"), declined("doas ls")}, 1},
		"other command": {[]map[string]any{declined("rm x"), declined("grep sudo README.md")}, 0},
		"not declined":  {[]map[string]any{ran}, 0},
	} {
		h := serveTestHost(t, diffTestRepo(t))
		var told []string
		h.runtime.SetActivitySink(func(line string) { told = append(told, line) })
		p := &observedTaskProvider{Adapter: eventsAdapter{result: adapter.Result{Events: c.events, Status: adapter.StatusFailure, ExitCode: 1}}, runtime: h.runtime, provider: "codex", taskID: "task", runnerAdmission: true}
		_, _ = p.Run(t.Context(), adapter.Request{TaskID: "task", Title: "x", Worktree: t.TempDir(), Model: ""})
		if len(told) != c.lines || c.lines > 0 && told[0] != marshal.RootCommandRefusal {
			t.Errorf("%s: Activity got %q", name, told)
		}
	}
}
