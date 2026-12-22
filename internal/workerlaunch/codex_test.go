//go:build governed

package workerlaunch

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
			got, rules, temp, err := codexOuterSandbox("darwin", tt.argv, env, dir)
			if err != nil {
				t.Fatal(err)
			}
			defer codexScratchCleanup(temp)()
			tempIndex := 1
			want := tt.want
			if want[0] == "env" {
				tempIndex = 4
			} else {
				want = append([]string{"/usr/bin/env"}, want...)
			}
			gotTemp, ok := strings.CutPrefix(got[tempIndex], "TMPDIR=")
			info, statErr := os.Stat(temp)
			if !ok || gotTemp != temp || statErr != nil || !info.IsDir() || info.Mode().Perm() != 0700 ||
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
			got, rules, _, err = codexOuterSandbox("linux", tt.argv, env, dir)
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
		got, rules, _, err := codexOuterSandbox("darwin", command, nil, dir)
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
	profile, temp, err := codexFilesystemProfile([]string{"CODEX_HOME=" + home}, root, nil, true, true)
	if err != nil {
		t.Fatal(err)
	}
	defer codexScratchCleanup(temp)()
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
	// What was said in a conversation or printed by a worker is not for the planner.
	for _, name := range []string{"host-journal.db", "host-journal.db-wal", "host-journal.db-shm", "host-journal.db-journal", "host-journal.db.lock", "attempts"} {
		if !strings.Contains(profile, darwinFileRule("deny file-read* file-write*", statepath.Path(root, name))) {
			t.Errorf("the planner can read %s", name)
		}
	}
	for _, name := range []string{"sessions", "log", "thread-writer-locks"} {
		if !strings.Contains(profile, darwinFileRule("allow file-write*", filepath.Join(codexHome, name))) {
			t.Errorf("missing write grant for %s", name)
		}
	}
}

func TestCodexWorkspaceWriteRootsProtectMetadata(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	launch, checkout, extra := filepath.Join(base, "launch"), filepath.Join(base, "checkout"), filepath.Join(base, "extra")
	newRoot := filepath.Join(extra, "new")
	for _, path := range []string{launch, checkout, extra} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"codex", "exec", "-s", "workspace-write", "-C", "../checkout", "--add-dir=../extra", "--add-dir", "../extra/new", "--", "--add-dir", launch}
	got, profile, temp, err := codexOuterSandbox("darwin", args, nil, launch)
	if err != nil {
		t.Fatal(err)
	}
	defer codexScratchCleanup(temp)()
	if !slices.Equal(got[len(got)-8:], args[len(args)-8:]) {
		t.Fatalf("working directory flags or prompt changed: %q", got)
	}
	if strings.Contains(profile, darwinFileRule("allow file-write*", launch)) {
		t.Fatalf("launch directory was granted write access: %s", profile)
	}
	for _, root := range []string{checkout, extra, newRoot} {
		allow := darwinFileRule("allow file-write*", root)
		for _, name := range []string{".git", ".codex", ".agents", ".aws"} {
			path := strconv.Quote(filepath.Join(root, name))
			deny := "(deny file-write* (literal " + path + ") (subpath " + path + "))"
			if strings.Index(profile, allow) < 0 || strings.Index(profile, deny) <= strings.Index(profile, allow) {
				t.Errorf("profile did not grant %s and then protect %s: %s", root, name, profile)
			}
		}
	}
}

func TestCodexAuthWriteRules(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "provider")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	profile, temp, err := codexFilesystemProfile([]string{"CODEX_HOME=" + home}, root, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer codexScratchCleanup(temp)()
	homeDeny := strings.Index(profile, darwinFileRule("deny file-write*", home))
	authGrant := "(allow file-write* (literal " + strconv.Quote(filepath.Join(home, "auth.json")) + "))"
	if homeDeny <= strings.Index(profile, darwinFileRule("allow file-write*", root)) || strings.Index(profile, authGrant) <= homeDeny {
		t.Fatalf("expected a scoped credential exception after denying writes to the provider home: %s", profile)
	}
	for _, name := range []string{"config.toml", "gateway_oauth.json", "auth.json.lock", "secrets"} {
		if strings.Contains(profile, "(allow file-write* (literal "+strconv.Quote(filepath.Join(home, name))) {
			t.Errorf("unexpected write grant for %s", name)
		}
	}
	pattern := regexp.MustCompile(`\(allow file-write\* \(regex ("[^"]*auth-[^"]*")\)\)`).FindStringSubmatch(profile)
	if len(pattern) != 2 {
		t.Fatalf("missing auth temporary file rule: %s", profile)
	}
	expr, err := strconv.Unquote(pattern[1])
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(expr)
	for name, allowed := range map[string]bool{".auth-aB013z": true, ".auth-aB013": false, ".auth-aB013zx": false, "sub/.auth-aB013z": false, ".auth-aB-13z": false} {
		if match.MatchString(filepath.Join(home, name)) != allowed {
			t.Errorf("unexpected temporary auth write permission for %q", name)
		}
	}
}
