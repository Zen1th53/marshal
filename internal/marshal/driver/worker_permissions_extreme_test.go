//go:build !governed

package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestDefaultEditionWorkersMayRunBuildAndTestCommands(t *testing.T) {
	req := Request{Task: marshal.Task{Checks: []marshal.Check{{Command: "go test ./..."}}}, Worktree: "/w", Brief: "do it"}
	args := Claude("claude").Args(req)
	i := slices.Index(args, "--settings")
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("Claude worker has no settings: %q", args)
	}
	var settings struct {
		Permissions struct{ Allow []string }
	}
	if err := json.Unmarshal([]byte(args[i+1]), &settings); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Bash(go test ./...)", "Bash(go test:*)", "Bash(go build:*)", "Bash(npm test:*)", "Bash(pytest:*)"} {
		if !slices.Contains(settings.Permissions.Allow, want) {
			t.Errorf("allow rules lack %q: %v", want, settings.Permissions.Allow)
		}
	}
	if slices.Contains(args, "--dangerously-skip-permissions") || slices.Contains(args, "bypassPermissions") {
		t.Fatal("all permissions bypassed")
	}
	if !strings.Contains(args[len(args)-1], "should run the task's checks") || args[len(args)-1] == args[i+1] {
		t.Fatalf("prompt must stay last and tell the worker to run its checks: %q", args[len(args)-1])
	}

	agy := Agy("agy").Args(req)
	if k := slices.Index(agy, "--settings"); k < 0 || !strings.Contains(agy[k+1], `command(go test ./...)`) || !strings.Contains(agy[k+1], `command(go test *)`) {
		t.Fatalf("agy worker args = %q", agy)
	}

	cache := t.TempDir()
	defer func(old func() []string) { workerCacheDirs = old }(workerCacheDirs)
	workerCacheDirs = func() []string { return []string{cache} }
	codex := Codex("codex").Args(req)
	if j := slices.Index(codex, "--add-dir"); j < 0 || codex[j+1] != cache || !slices.Contains(codex, "workspace-write") || codex[len(codex)-1] != req.Brief {
		t.Fatalf("Codex worker args = %q", codex)
	}
}

func TestClaudeWorkerAllowsEverySpellingOfTheTestCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	req := Request{Manual: true, Worktree: "/w", Brief: "do it", WorkerTestCommand: "~/bin/vmtest"}
	args := Claude("claude").Args(req)
	i := slices.Index(args, "--settings")
	if i < 0 {
		t.Fatalf("no settings: %q", args)
	}
	var settings struct {
		Permissions struct{ Allow []string }
	}
	if err := json.Unmarshal([]byte(args[i+1]), &settings); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Bash(" + home + "/bin/vmtest:*)", "Bash(~/bin/vmtest:*)", "Bash($HOME/bin/vmtest:*)"} {
		if !slices.Contains(settings.Permissions.Allow, want) {
			t.Errorf("allow rules lack %q: %v", want, settings.Permissions.Allow)
		}
	}
}

func TestClaudePermissionDenialsAreRead(t *testing.T) {
	stream := `{"type":"assistant","message":{"content":[]}}
{"type":"result","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"go   test ./..."}},{"tool_name":"WebFetch"},{"tool_name":"Bash","tool_input":{"command":"go   test ./..."}}]}`
	got := claudePermissionDenials([]byte(stream), false, "")
	if !slices.Equal(got, []string{"Bash: go test ./...", "WebFetch"}) {
		t.Fatalf("denials = %q", got)
	}
	const secret = `{"type":"result","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"curl --token s3cr3t https://x"}},{"tool_name":"Read","tool_input":{"file_path":"/srv/u/alice/f --token s3cr3t"}}]}`
	t.Setenv("HOME", "/srv/u/alice")
	if got := claudePermissionDenials([]byte(secret), true, ""); !slices.Equal(got, []string{"Bash: curl --token [redacted] https://x", "Read: ~/f --token [redacted]"}) {
		t.Fatalf("Manual denials = %q", got)
	}
	// Outside Manual nothing changes: the command is quoted as before.
	if got := claudePermissionDenials([]byte(secret), false, ""); !slices.Equal(got, []string{"Bash: curl --token s3cr3t https://x", "Read: /srv/u/alice/f --token s3cr3t"}) {
		t.Fatalf("non-Manual denials = %q", got)
	}
	note := marshal.HandInNote(marshal.Task{Checks: []marshal.Check{{Command: "go test ./..."}}}, marshal.HandIn{PermissionDenials: got, FilesTouched: []string{"a.go"}, Diff: "x"})
	if strings.Contains(note, "WebFetch") {
		t.Errorf("unrelated denial in check note: %q", note)
	}
	for _, want := range []string{"worker could not run: go test ./... (permission)", "the worker did not run the check itself: go test ./..."} {
		if !strings.Contains(note, want) {
			t.Errorf("note %q lacks %q", note, want)
		}
	}
}

func TestAgyPermissionDenialsAreRead(t *testing.T) {
	stream := `{"event":"step_update","step_update":{"state":"ERROR","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo x \u003e out.txt"},"error":{"type":"TOOL_ERROR","message":"permission check failed for unsandboxed: user denied permission to run command"}}}}
{"event":"step_update","step_update":{"state":"ERROR","step_type":"tool","tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"go test ./..."},"error":{"message":"exit status 1"}}}}`
	if got := agyPermissionDenials([]byte(stream), false); !slices.Equal(got, []string{"Bash: echo x > out.txt"}) {
		t.Fatalf("agy denials = %q", got)
	}
}

// The allow rules cover build, test and read-only commands only: no shell
// wildcard, no network tool, no push, no delete, nothing that runs an
// arbitrary named program.
func TestDefaultEditionWorkerAllowRulesStayNarrow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	req := Request{Task: marshal.Task{Checks: []marshal.Check{{Command: "go test ./..."}}}, Worktree: "/w", Brief: "do it"}
	args := Claude("claude").Args(req)
	i := slices.Index(args, "--settings")
	var settings struct {
		Permissions struct{ Allow []string }
	}
	if err := json.Unmarshal([]byte(args[i+1]), &settings); err != nil {
		t.Fatal(err)
	}
	agy := Agy("agy").Args(req)
	var agySettings struct {
		Permissions struct{ Allow []string }
	}
	if err := json.Unmarshal([]byte(agy[slices.Index(agy, "--settings")+1]), &agySettings); err != nil {
		t.Fatal(err)
	}
	rules := append(slices.Clone(settings.Permissions.Allow), agySettings.Permissions.Allow...)
	for _, rule := range rules {
		inner := rule[strings.Index(rule, "(")+1 : len(rule)-1]
		inner = strings.TrimSuffix(strings.TrimSuffix(inner, ":*"), " *")
		first := strings.Fields(inner + " x")[0]
		if inner == "*" || inner == "" {
			t.Errorf("rule %q allows any command", rule)
		}
		if slices.Contains([]string{"node --test", "npx vitest", "npx jest", "npx playwright test", "npx tsc", "php vendor/bin/phpunit"}, inner) {
			continue
		}
		for _, banned := range []string{"php", "curl", "wget", "ssh", "scp", "rsync", "nc", "rm", "sudo", "sh", "bash", "zsh", "env", "node", "npx", "bun", "deno", "find", "xargs", "eval", "python", "python3", "rg"} {
			if first == banned && !strings.HasPrefix(inner, "python -m ") && !strings.HasPrefix(inner, "python3 -m ") {
				t.Errorf("rule %q allows %s", rule, banned)
			}
		}
		for _, banned := range []string{"git push", "git commit", "git reset", "git checkout", "git clean", "go env", "pnpm dlx", "yarn dlx"} {
			if strings.HasPrefix(inner, banned) {
				t.Errorf("rule %q allows %s", rule, banned)
			}
		}
		if strings.HasPrefix(inner, "bundle exec") && inner != "bundle exec rspec" && inner != "bundle exec rake" {
			t.Errorf("rule %q runs any program", rule)
		}
	}
}

// A Codex worker may write only the build tools' own cache folders that
// exist: never the whole user cache folder, the home folder or another
// tool's cache.
func TestCodexWorkerCacheDirsStayNarrow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	for _, v := range []string{"GOCACHE", "GOMODCACHE", "GOPATH", "npm_config_cache", "CARGO_HOME", "PIP_CACHE_DIR", "UV_CACHE_DIR"} {
		t.Setenv(v, "")
	}
	userCache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.Join(userCache, "go-build"), filepath.Join(home, "go", "pkg", "mod"), filepath.Join(home, ".npm"),
		filepath.Join(home, ".cargo", "registry"), filepath.Join(home, ".cargo", "git"), filepath.Join(userCache, "pip"),
	}
	other := []string{filepath.Join(userCache, "Homebrew"), filepath.Join(userCache, "pre-commit")}
	for _, dir := range append(slices.Clone(want), other...) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	got := workerCacheDirs()
	for _, dir := range want {
		if !slices.Contains(got, dir) {
			t.Errorf("cache dirs %q lack %s", got, dir)
		}
	}
	for _, dir := range append(other, userCache, home, filepath.Join(home, ".cargo"), filepath.Join(userCache, "uv")) {
		if slices.Contains(got, dir) {
			t.Errorf("cache dirs %q include %s", got, dir)
		}
	}
	// A cache variable that names the whole cache or home folder is refused.
	t.Setenv("GOCACHE", userCache)
	t.Setenv("GOMODCACHE", home)
	got = workerCacheDirs()
	if slices.Contains(got, userCache) || slices.Contains(got, home) {
		t.Fatalf("cache dirs %q include the user cache or home folder", got)
	}
}
