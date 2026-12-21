package webboard

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestConsoleLogs(t *testing.T) {
	// Exercise the wire projection too. A change to a JSON tag should fail
	// the interaction checks even if the small JS fixtures stay unchanged.
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	board := vm.Board{
		Activity: []vm.Event{{
			At: at, Kind: "note", Tone: vm.ToneWarn, Count: 2, Last: at.Add(time.Minute),
			Text: "retry", Detail: "person@example.invalid --password sample-value",
		}},
		Steps: vm.Steps{Items: []vm.Step{{At: at, Kind: "read", Text: "read plan"}}},
		Lanes: vm.Lanes{Items: []vm.Lane{{
			Name: "worker-1", Task: "T2", Signal: vm.Signal{At: at, State: "quiet", Label: "quiet"},
		}}},
		Tasks: []vm.Task{{ID: "T1", ManualAttempts: []marshal.ManualAttempt{{
			TaskID: "T1", Stage: "build", Phase: "started", Started: at,
		}}}},
	}
	body, err := encodeFrame(FromBoard(board))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"person@example.invalid", "sample-value"} {
		if strings.Contains(string(body), private) {
			t.Fatal("activity detail was not masked at the frame boundary")
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	cmd := exec.Command(node, "testdata/console-logs.cjs")
	cmd.Env = append(os.Environ(), "CONSOLE_LOGS_FRAME="+string(body))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Console logs: %v\n%s", err, out)
	}
}
