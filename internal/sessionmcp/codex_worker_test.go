//go:build unix

package sessionmcp

import (
	"strings"
	"testing"
)

// A worker of Codex has nobody to approve a tool, so its launch allows
// Marshal's own six read-only tools, once each and before the prompt.
func TestCodexWorkerMayReadTheProject(t *testing.T) {
	ctx := WithWorker(t.Context(), t.TempDir(), "TASK-1", "LEASE-1")
	args, _, cleanup, err := Configure(ctx, "codex", []string{"exec", "--json", "-"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	want := 0
	if codexWorkersMayRead {
		want = len(knowledgeTools)
	}
	if got := strings.Count(strings.Join(AllowCodexKnowledgeTools(args), " "), "approval_mode="); got != len(knowledgeTools) {
		t.Fatalf("a second approval gives %d", got)
	}
	if got := strings.Count(strings.Join(args, " "), "approval_mode="); got != want || args[len(args)-1] != "-" {
		t.Fatalf("%d of %d tools are allowed: %q", got, want, args)
	}
}
