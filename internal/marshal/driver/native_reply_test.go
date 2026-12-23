package driver

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestClaudeDeniedShellStillRunsApprovedChecks(t *testing.T) {
	if !marshal.ManualSafeguardsOptional && runtime.GOOS != "linux" {
		t.Skip("governed checks run in bubblewrap, which exists only on Linux")
	}
	task, wt := newTask(t)
	task.Checks = []marshal.Check{{Command: "test -f README"}, {Command: "exit 7"}}
	const denial = "Bash permission was denied, so I could not generate real.txt."
	stream := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"./generate"}}]}}
{"type":"result","subtype":"success","permission_denials":[{"tool_name":"Bash"}],"result":"` + denial + `"}
`
	t.Setenv("MARSHAL_TEST_FAKE_STREAM", streamFile(t, stream))
	d := Claude(fakeBinary(t))
	req := Request{Task: task, Worktree: wt, Brief: "Generate real.txt"}
	argv := d.Args(req)
	if !slices.Contains(argv, "acceptEdits") {
		t.Fatalf("permission mode missing from %q", argv)
	}
	for _, want := range []string{req.Brief, "shell commands that need permission can be denied", "approved checks", "In your final reply", "explain exactly what blocked you"} {
		if !strings.Contains(argv[len(argv)-1], want) {
			t.Fatalf("Claude brief lacks %q: %s", want, argv[len(argv)-1])
		}
	}
	out := handIn(t, d, req)
	if out.ResultCommit != task.BaseCommit || len(out.FilesTouched) != 0 || !slices.Equal(out.Claims, []string{denial}) {
		t.Fatalf("denial hand-in = %+v", out)
	}
	// The launch, the time it took, then the checks.
	if len(out.RuntimeObserved) != 4 || out.RuntimeObserved[0].ExitCode != 0 ||
		out.RuntimeObserved[2].Command != task.Checks[0].Command || out.RuntimeObserved[2].ExitCode != 0 ||
		out.RuntimeObserved[3].Command != task.Checks[1].Command || out.RuntimeObserved[3].ExitCode != 7 {
		t.Fatalf("observed commands = %+v", out.RuntimeObserved)
	}
	if len(out.CheckResults) != 2 || !out.CheckResults[0].Passed || out.CheckResults[1].Passed {
		t.Fatalf("check results = %+v", out.CheckResults)
	}
}

func TestNativeFinalReplyInBoundedStream(t *testing.T) {
	for _, tc := range []struct {
		name, provider, stream, want string
	}{
		{"Claude result", "claude", claudeStream, "all tests pass"},
		{"Codex before usage", "codex", string(fixture(t, "codex-exec.jsonl")), "done"},
		{"Antigravity result", "agy", string(fixture(t, "agy-print.jsonl")), "done"},
		{"OpenCode before metadata", "opencode", `{"type":"text","part":{"type":"text","text":"finished"}}` + "\n" + `{"type":"step_finish"}`, "finished"},
		{"Malformed result", "claude", `{"type":"assistant","message":{"content":[{"type":"text","text":"I will try Bash"}]}}` + "\n" + `{"type":"result","result":"not a complete record`, ""},
		{"Wrong field type", "claude", `{"type":"result","result":{"text":"ignore this"}}`, ""},
		{"Overlong result", "claude", `{"type":"result","result":"` + strings.Repeat("x", maxTerminalRecord) + `"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Small head, with a gap larger than the retained tail. The valid
			// final reply must survive and the old message must stay out.
			buf := newStreamBuffer(128)
			_, _ = buf.Write([]byte(`{"type":"result","result":"old reply"}` + "\n"))
			for range 600 {
				_, _ = buf.Write([]byte(strings.Repeat("x", 4095) + "\n"))
			}
			_, _ = buf.Write([]byte(tc.stream))
			if got := buf.finalReply(tc.provider); got != tc.want {
				t.Fatalf("final reply = %q, want %q", got, tc.want)
			}
		})
	}
}
