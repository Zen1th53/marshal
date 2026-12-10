package driver

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestNativeHandInLaunchDiagnostics(t *testing.T) {
	for _, manual := range []bool{true, false} {
		t.Run(fmt.Sprintf("manual=%t", manual), func(t *testing.T) {
			task, worktree := newTask(t)
			const brief = "synthetic launch argument"
			stream := fmt.Sprintf(`{"type":"item.completed","item":{"type":"command_execution","command":%q,"exit_code":0,"aggregated_output":%q}}
{"type":"item.completed","item":{"type":"agent_message","text":%q}}`,
				"cat "+filepath.Join(worktree, "real.txt"), worktree, "Changed "+filepath.Join(worktree, "real.txt"))
			t.Setenv("MARSHAL_TEST_FAKE_WRITE", filepath.Join(worktree, "real.txt"))
			t.Setenv("MARSHAL_TEST_FAKE_STREAM", streamFile(t, stream))
			binary := fakeBinary(t)
			h := handIn(t, Codex(binary), Request{Task: task, Worktree: worktree, Brief: brief, Manual: manual})
			record := h.RuntimeObserved[0]
			if record.ExitCode != 0 || len(h.WorkerReported) != 1 || len(h.Claims) != 1 || h.ResultCommit == task.BaseCommit {
				t.Fatal("hand-in lost launch status, command evidence or the recorded result")
			}
			if !manual || !marshal.ManualSafeguardsOptional {
				for _, want := range []string{binary, worktree, brief} {
					if !strings.Contains(record.Command, want) {
						t.Fatal("launch record changed outside default-edition Manual mode")
					}
				}
				return
			}
			if record.Command != "codex (headless worker)" || h.WorkerReported[0].Command != "cat ./real.txt" {
				t.Fatal("Manual hand-in lost its provider label or relative reported command")
			}
			stored, err := json.Marshal(h)
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{binary, worktree, brief} {
				if strings.Contains(string(stored), private) {
					t.Fatal("serializable Manual hand-in retained private launch details")
				}
			}
		})
	}
}
