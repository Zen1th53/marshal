package sessionmcp

import (
	"slices"
	"strings"
	"testing"
)

// A Codex launch that goes on with an earlier session is allowed the same six
// read-only tools, before the prompt that it reads from its input.
func TestResumedCodexMayReadTheProject(t *testing.T) {
	args := []string{"exec", "resume", "--json", "synthetic-session", "-"}
	given := slices.Clone(args)
	got := AllowCodexKnowledgeTools(args)
	if !slices.Equal(args, given) {
		t.Fatalf("the caller's arguments changed: %q", args)
	}
	if !slices.Equal(got[:4], args[:4]) || got[len(got)-1] != "-" {
		t.Fatalf("the launch is %q", got)
	}
	var allowed []string
	for i, arg := range got {
		if name, ok := strings.CutPrefix(arg, "mcp_servers.marshal.tools."); ok {
			if got[i-1] != "-c" || !strings.HasSuffix(name, `.approval_mode="approve"`) {
				t.Errorf("%q is given as %q", arg, got[i-1])
			}
			allowed = append(allowed, strings.TrimSuffix(name, `.approval_mode="approve"`))
		}
	}
	if !slices.Equal(allowed, knowledgeTools) {
		t.Fatalf("allowed are %q", allowed)
	}
	if again := AllowCodexKnowledgeTools(got); !slices.Equal(again, got) {
		t.Errorf("a second call changes the launch to %q", again)
	}
}
