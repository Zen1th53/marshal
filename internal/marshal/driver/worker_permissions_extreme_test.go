//go:build !governed

package driver

import (
	"encoding/json"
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

func TestClaudePermissionDenialsAreRead(t *testing.T) {
	stream := `{"type":"assistant","message":{"content":[]}}
{"type":"result","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"go   test ./..."}},{"tool_name":"WebFetch"},{"tool_name":"Bash","tool_input":{"command":"go   test ./..."}}]}`
	got := claudePermissionDenials([]byte(stream))
	if !slices.Equal(got, []string{"Bash: go test ./...", "WebFetch"}) {
		t.Fatalf("denials = %q", got)
	}
	note := marshal.HandInNote(marshal.Task{Checks: []marshal.Check{{Command: "go test ./..."}}}, marshal.HandIn{PermissionDenials: got, FilesTouched: []string{"a.go"}, Diff: "x"})
	for _, want := range []string{"worker could not run: go test ./... (permission)", "worker could not run: WebFetch (permission)", "did not run its check: go test ./..."} {
		if !strings.Contains(note, want) {
			t.Errorf("note %q lacks %q", note, want)
		}
	}
}

func TestAgyPermissionDenialsAreRead(t *testing.T) {
	stream := `{"event":"step_update","step_update":{"state":"ERROR","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo x \u003e out.txt"},"error":{"type":"TOOL_ERROR","message":"permission check failed for unsandboxed: user denied permission to run command"}}}}
{"event":"step_update","step_update":{"state":"ERROR","step_type":"tool","tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"go test ./..."},"error":{"message":"exit status 1"}}}}`
	if got := agyPermissionDenials([]byte(stream)); !slices.Equal(got, []string{"Bash: echo x > out.txt"}) {
		t.Fatalf("agy denials = %q", got)
	}
}
