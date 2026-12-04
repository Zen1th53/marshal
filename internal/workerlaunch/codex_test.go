package workerlaunch

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCodexOuterSandboxArgv(t *testing.T) {
	const override = `sandbox_mode="danger-full-access"`
	const planner = `default_permissions="marshal_planner"`
	const filesystem = `permissions.marshal_planner.filesystem={":root"="read"}`
	for _, tt := range []struct {
		name                             string
		argv, want                       []string
		wantFilesystemRules, wantPlanner bool
	}{
		{"structured", []string{"codex", "exec", "-c", planner, "-c", filesystem, "resume", "--json", "thread", "-"},
			[]string{"codex", "-c", override, "exec", "resume", "--json", "thread", "-"}, true, true},
		{"PTY respawn", []string{"env", "-u", "TMUX", "HOME=/example", "/bin/codex", "resume", "thread", "-c", planner, "-c", filesystem, "--"},
			[]string{"env", "-u", "TMUX", "HOME=/example", "/bin/codex", "-c", override, "resume", "thread", "--"}, true, true},
		{"worker", []string{"/bin/codex", "exec", "--sandbox=workspace-write", "--json", "--", "-s"},
			[]string{"/bin/codex", "-c", override, "exec", "--json", "--", "-s"}, true, false},
		{"checker", []string{"codex", "exec", "-s", "read-only", "--output-schema", "schema.json", "-"},
			[]string{"codex", "-c", override, "exec", "--output-schema", "schema.json", "-"}, true, false},
		{"checker resume", []string{"codex", "exec", "resume", "--config", `sandbox_mode="read-only"`, "--json", "thread", "-"},
			[]string{"codex", "-c", override, "exec", "resume", "--json", "thread", "-"}, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			env := []string{"HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir()}
			got, rules, err := codexOuterSandbox("darwin", tt.argv, env, dir)
			if err != nil || !slices.Equal(got, tt.want) {
				t.Fatalf("argv = %q, err = %v, want %q", got, err, tt.want)
			}
			if (rules != "") != tt.wantFilesystemRules || strings.Contains(rules, "/state.db") != tt.wantPlanner {
				t.Fatalf("unexpected sandbox rules %s", rules)
			}
			got, rules, err = codexOuterSandbox("linux", tt.argv, env, dir)
			if err != nil || !slices.Equal(got, tt.argv) || rules != "" {
				t.Fatalf("Linux argv = %q, rules = %q, err = %v", got, rules, err)
			}
		})
	}
	dir := t.TempDir()
	command := []string{filepath.Join(dir, "claude"), "resume"}
	got, rules, err := codexOuterSandbox("darwin", command, nil, dir)
	if err != nil || !slices.Equal(got, command) || rules != "" {
		t.Fatalf("non-Codex argv = %q, rules = %q, err = %v", got, rules, err)
	}
}
