package claude

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/marshal"
)

type argsCaptureRunner struct{ args []string }

func (r *argsCaptureRunner) Run(_ context.Context, command adapter.Command) (adapter.ProcessResult, error) {
	r.args = slices.Clone(command.Args)
	return adapter.ProcessResult{ExitCode: 1}, nil
}

// The worker starts with the rules against commands as root, in both editions.
func TestRunRefusesRootCommands(t *testing.T) {
	runner := &argsCaptureRunner{}
	_, _ = New("claude", runner).Run(t.Context(), adapter.Request{TaskID: "task", Title: "fix", Worktree: t.TempDir()})
	at := slices.Index(runner.args, "--settings")
	if at < 0 || at+1 >= len(runner.args) {
		t.Fatalf("no settings: %q", runner.args)
	}
	var settings struct{ Permissions struct{ Deny []string } }
	if err := json.Unmarshal([]byte(runner.args[at+1]), &settings); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(settings.Permissions.Deny, marshal.ClaudeRootDenyRules()) {
		t.Fatalf("deny rules: %q", settings.Permissions.Deny)
	}
}
