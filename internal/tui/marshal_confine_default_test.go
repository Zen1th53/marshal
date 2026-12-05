//go:build !governed

package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestDefaultCodexMarshalChatUsesScopedWorkspaceWrite(t *testing.T) {
	for _, resume := range []bool{false, true} {
		var base []string
		if resume {
			base = marshalResumeArgs("codex", "session-id")
		}
		root := t.TempDir()
		args, _, dir, err := prepareMarshalLaunch("codex", root, base, "MARSHAL PROTOCOL", resume, marshal.RightsReadOnly)
		if err != nil {
			t.Fatal(err)
		}
		defer dir.remove()
		want := []string{
			"--sandbox", "workspace-write", "--cd", statepath.Path(root, "marshal"),
			"-c", `approval_policy="never"`, "-c", fmt.Sprintf(
				`sandbox_workspace_write={writable_roots=[%q],exclude_tmpdir_env_var=true,exclude_slash_tmp=true,network_access=false}`,
				statepath.Path(root, "proposals")),
		}
		i := slices.Index(args, "--sandbox")
		if i < 0 || len(args) < i+len(want) || !slices.Equal(args[i:i+len(want)], want) ||
			codexConfigOverrides(args, "sandbox_mode") || codexConfigOverrides(args, "default_permissions") {
			t.Fatalf("unexpected Codex chat sandbox options: %q", args)
		}
		if !slices.ContainsFunc(args, func(arg string) bool {
			return strings.HasPrefix(arg, "developer_instructions=") && strings.Contains(arg, fmt.Sprintf("The project root is %q", root))
		}) {
			t.Fatal("hidden instructions did not identify the project root")
		}
		argv := append([]string{"/usr/bin/codex"}, args...)
		got, err := confineMarshalCommand(t.Context(), "codex", root, marshal.RightsReadOnly, argv)
		if err != nil || !slices.Equal(got, argv) {
			t.Fatalf("unexpected outer chat sandbox: %q, %v", got, err)
		}
	}
}

func TestDefaultCodexPlannerRefusesSandboxOverrides(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{
		{"--cd", root},
		{"-C" + root},
		{"--add-dir", root},
		{"--worktree"},
		{"--sandbox=read-only"},
		{"--ask-for-approval", "on-request"},
		{"-c", "sandbox_workspace_write.writable_roots=['/']"},
		{"-cdefault_permissions=unconfined"},
	} {
		if _, err := confineMarshalChat("codex", root, args, marshal.RightsReadOnly); err == nil {
			t.Errorf("accepted planner sandbox override: %q", args)
		}
	}
}
