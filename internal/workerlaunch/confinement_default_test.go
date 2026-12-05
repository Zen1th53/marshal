//go:build !governed

package workerlaunch

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDefaultProviderLaunchKeepsNativeSandbox(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MARSHAL_OPERATOR_TOKEN", "authority-canary")
	credential, err := CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPERATOR_PATH_ALIAS", credential)
	root := t.TempDir()
	for _, tc := range []struct {
		name     string
		provider string
		args     []string
	}{
		{"planner", "codex", []string{"exec", "--json", "-s", "read-only", "-"}},
		{"chat", "codex", []string{"-s", "read-only", "Hello."}},
		{"worker", "codex", []string{"exec", "-C", root, "--sandbox", "workspace-write", "-"}},
		{"checker", "codex", []string{"exec", "-s", "read-only", "-"}},
		{"claude", "claude", []string{"--permission-mode", "plan"}},
		{"agy", "agy", []string{"--mode", "plan", "--sandbox"}},
		{"opencode", "opencode", []string{"run", "--format", "json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := filepath.Join(root, tc.provider)
			cmd := exec.Command(provider, tc.args...)
			cmd.Dir = root
			want := slices.Clone(cmd.Args)
			cleanup, err := Prepare(cmd)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			if cmd.Path != provider || !slices.Equal(cmd.Args, want) {
				t.Fatalf("provider received an outer sandbox or changed flags: %q", cmd.Args)
			}
			for _, value := range cmd.Env {
				if strings.Contains(value, "authority-canary") || strings.Contains(value, credential) {
					t.Fatal("operator authority in provider environment")
				}
			}

			argv, cleanup, err := CommandInDir(want, root, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(argv, append([]string{executable, environmentArg, credential}, want...)) {
				t.Fatalf("unexpected tmux launch argv: %q", argv)
			}
		})
	}
}
