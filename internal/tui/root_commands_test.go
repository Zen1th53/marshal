package tui

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Every chat profile Marshal generates denies sudo and doas, by name and by
// path, and keeps its neighbouring rules.
func TestChatProfilesDenyRoot(t *testing.T) {
	root := t.TempDir()
	claude, ok := claudeMarshalStateSettings("")
	if !ok {
		t.Fatal("no Claude settings")
	}
	agyAsk := []string{"command(ssh)", "command(scp)", "command(sftp)", "command(rsync)"}
	for name, tc := range map[string]struct {
		raw, open, end string
		ask, kept      []string
	}{
		"claude chat": {claude, "Bash(", ":*)", nil, []string{"Bash(sqlite3:*)", "Bash(tmux:*)", "Read(//proc/**)"}},
		"agy chat":    {antigravitySessionSettings(root, "", true, true), "command(", ")", agyAsk, []string{"command(sqlite3)", "command(tmux)"}},
		"agy session": {antigravitySessionSettings(root, "", true, false), "command(", ")", agyAsk, nil},
	} {
		var settings struct {
			Permissions struct{ Ask, Deny []string }
		}
		if err := json.Unmarshal([]byte(tc.raw), &settings); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(settings.Permissions.Ask, tc.ask) {
			t.Errorf("%s: ask = %q", name, settings.Permissions.Ask)
		}
		want := tc.kept
		for _, program := range []string{"sudo", "doas", "/usr/bin/sudo", "/usr/local/bin/doas"} {
			want = append(want, tc.open+program+tc.end)
		}
		for _, rule := range want {
			if !slices.Contains(settings.Permissions.Deny, rule) {
				t.Errorf("%s: deny lacks %s", name, rule)
			}
		}
	}
	t.Setenv("MARSHAL_MCP_BINARY", "/usr/bin/true")
	args, _, dir, err := configureMarshalMCP("claude", root, []string{"--settings", `{"permissions":{"deny":["Bash(rm:*)"]}}`}, nil, nil, "session", "SESSION-x")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.remove()
	if text := strings.Join(args, " "); !strings.Contains(text, `"deny":["Bash(rm:*)","Bash(sudo:*)","Bash(doas:*)"`) || strings.Contains(text, "state.db") {
		t.Errorf("claude session: %q", args)
	}
	args, _, own, err := configureMarshalMCP("claude", root, []string{"mcp", "list"}, nil, nil, "session", "SESSION-y")
	if err != nil {
		t.Fatal(err)
	}
	defer own.remove()
	if !slices.Equal(args[len(args)-2:], []string{"mcp", "list"}) || strings.Count(strings.Join(args, " "), "Bash(sudo:*)") != 1 {
		t.Errorf("claude subcommand: %q", args)
	}
	for _, chat := range []bool{true, false} {
		const entry = "OPENCODE_CONFIG_CONTENT="
		env, err := openCodeLaunchEnv([]string{entry + `{"permission":{"bash":{"git push *":"ask","sudo *":"allow"}}}`}, "", chat)
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			Permission struct{ Bash map[string]string }
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(env[0], entry)), &config); err != nil {
			t.Fatal(err)
		}
		bash := config.Permission.Bash
		if bash["sudo *"] != "deny" || bash["doas *"] != "deny" || bash["/usr/bin/sudo *"] != "deny" || bash["git push *"] != "ask" || (bash["tmux *"] == "deny") != chat {
			t.Errorf("opencode chat=%t: %v", chat, bash)
		}
	}
}

// No edition, work mode, standing grant or owner answer allows it, and the
// commands beside it keep their decision.
func TestPermissionBoundaryRefusesRoot(t *testing.T) {
	for _, edition := range []string{"default", "governed"} {
		for _, manual := range []bool{true, false} {
			for _, inRun := range []bool{true, false} {
				req := marshalConfinementRequest{Surface: surfacePermissionAdapter, Edition: edition, ManualFree: manual, InRun: inRun, ExplicitOperatorGrant: true, OwnerAnswer: true, StandingGrant: true, ToolName: "Bash"}
				for _, command := range []string{"sudo ls", "sudo -n true", "sudo -E make install", "/usr/bin/sudo ls", "doas ls", "cd x && sudo ls", "env A=1 sudo ls", "bash -c 'sudo ls'"} {
					req.Command = command
					if d := evaluateMarshalConfinement(req); d.Allowed || d.Reason != marshal.RootCommandRefusal {
						t.Errorf("%s manual=%t run=%t: %q was decided %+v", edition, manual, inRun, command, d)
					}
				}
				read := req
				read.ToolName, read.Command, read.TargetPath = "Read", "docs/sudo", "docs/sudo"
				if d := evaluateMarshalConfinement(read); !d.Allowed {
					t.Errorf("%s manual=%t run=%t: a file named sudo was refused: %s", edition, manual, inRun, d.Reason)
				}
				for _, command := range []string{"make install", "grep sudo README.md", "ssh host uptime"} {
					req.Command = command
					if d := evaluateMarshalConfinement(req); !d.Allowed {
						t.Errorf("%s manual=%t run=%t: %q refused: %s", edition, manual, inRun, command, d.Reason)
					}
				}
			}
		}
	}
}
