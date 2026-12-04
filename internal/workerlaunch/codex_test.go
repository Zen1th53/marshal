package workerlaunch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/statepath"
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
			t.Setenv("TMPDIR", t.TempDir())
			env := []string{"HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir()}
			got, rules, err := codexOuterSandbox("darwin", tt.argv, env, dir)
			if err != nil {
				t.Fatal(err)
			}
			tempIndex := 1
			want := tt.want
			if want[0] == "env" {
				tempIndex = 4
			} else {
				want = append([]string{"/usr/bin/env"}, want...)
			}
			temp, ok := strings.CutPrefix(got[tempIndex], "TMPDIR=")
			info, statErr := os.Stat(temp)
			if !ok || statErr != nil || !info.IsDir() || info.Mode().Perm() != 0700 ||
				!strings.Contains(rules, darwinFileRule("allow file-write*", temp)) {
				t.Fatalf("private TMPDIR = %q, stat = %v, profile = %s", temp, statErr, rules)
			}
			parent := os.TempDir()
			if tt.wantPlanner {
				parent = statepath.Path(dir, "marshal")
			}
			parent, err = filepath.EvalSymlinks(parent)
			if err != nil || filepath.Dir(temp) != parent {
				t.Fatalf("TMPDIR = %q, want child of %q, parent error = %v", temp, parent, err)
			}
			if !slices.Equal(slices.Delete(got, tempIndex, tempIndex+1), want) {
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
	for _, command := range [][]string{
		{filepath.Join(dir, "claude"), "resume"},
		{"codex", "exec", "prompt"},
	} {
		got, rules, err := codexOuterSandbox("darwin", command, nil, dir)
		if err != nil || !slices.Equal(got, command) || rules != "" {
			t.Fatalf("argv = %q, want %q, rules = %q, err = %v", got, command, rules, err)
		}
	}
}

func TestCodexRuntimeWriteRules(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	codexHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	profile, _, err := codexFilesystemProfile([]string{"CODEX_HOME=" + home}, root, true, true)
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		codexHome, filepath.Join(codexHome, "config.toml"), filepath.Join(codexHome, "auth.json"),
		statepath.Path(root, "marshal"), statepath.Path(root, "proposals"),
	} {
		if strings.Contains(profile, darwinFileRule("allow file-write*", path)) {
			t.Errorf("unexpected write grant for %s", path)
		}
	}
	for _, name := range []string{"sessions", "log"} {
		if !strings.Contains(profile, darwinFileRule("allow file-write*", filepath.Join(codexHome, name))) {
			t.Errorf("missing write grant for %s", name)
		}
	}
}
