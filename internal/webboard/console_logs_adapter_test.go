package webboard

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// Drive the Console Logs adapter with frames encoded by the real frame path
// and delivered by the page's own stream reader. The frames go over stdin, so
// the private samples in them never reach the test log.
func TestConsoleLogsAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	at := func(s int) time.Time { return time.Date(2026, 1, 1, 12, 0, s, 0, time.UTC) }
	on := &ConsoleSettings{Preference: settingscatalog.ConsolePreference{Version: 1, Advanced: true}}
	off := &ConsoleSettings{Preference: settingscatalog.ConsolePreference{Version: 1}}
	frame := func(project, run string, console *ConsoleSettings, fill func(*vm.Board)) json.RawMessage {
		b := vm.Board{}
		b.Top.Project, b.Top.Run = project, run
		if fill != nil {
			fill(&b)
		}
		f := FromBoard(b)
		f.SettingsActions = &SettingsState{ProjectID: project, Console: console}
		body, err := encodeFrame(f)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	// Newest first, as the Board keeps them.
	work := func(events int) func(*vm.Board) {
		return func(b *vm.Board) {
			for i := events; i > 0; i-- {
				b.Activity = append(b.Activity, vm.Event{At: at(i), Kind: "note", Tone: vm.ToneWarn, Text: "event " + string(rune('a'+i-1)), Detail: "field"})
			}
			b.Steps.Items = []vm.Step{{At: at(0), Kind: "read", Text: "read plan"}}
			b.Lanes.Items = []vm.Lane{{Name: "worker-1", Task: "T2", Signal: vm.Signal{At: at(0), State: "quiet", Label: "quiet"}}}
			b.Tasks = []vm.Task{{ID: "T1", ManualAttempts: []marshal.ManualAttempt{{TaskID: "T1", Stage: "build", Phase: "started", Started: at(0)}}}}
		}
	}

	// A Board link, wrapped and whole, and credentials in every text the
	// Logs view reads.
	var private []json.RawMessage
	for _, sample := range []string{
		"http://127.0.0.1:1/?t=sample-value",
		"http://127.0.0.1:1/?token=sample-value#architecture",
		"http://127.0.\n│ 0.1:1/?t=sample-\n│ value",
		"localhost:1/?t=sample-value",
		"--password sample-value",
		"Authorization: Bearer sample-value",
	} {
		private = append(private, frame("tasklist", "R1", on, func(b *vm.Board) {
			b.Activity = []vm.Event{{At: at(1), Kind: "note", Text: sample, Detail: "ok"}, {At: at(2), Kind: sample, Text: "ok", Detail: sample}}
			b.Steps.Items = []vm.Step{{At: at(3), Kind: "read", Text: sample}, {At: at(4), Kind: sample, Text: "ok"}}
			b.Lanes.Items = []vm.Lane{
				{Name: sample, Task: "T1", Signal: vm.Signal{At: at(5), State: "quiet", Label: "quiet"}},
				{Name: "worker-2", Task: sample, Signal: vm.Signal{At: at(6), State: "quiet", Label: sample}},
				{Name: "worker-3", Task: "T3", Signal: vm.Signal{At: at(7), State: sample}},
			}
			b.Tasks = []vm.Task{{ID: sample, ManualAttempts: []marshal.ManualAttempt{
				{Stage: "build", Phase: "failed", Started: at(8), Outcome: sample},
				{TaskID: sample, Stage: sample, Phase: sample, Started: at(9)},
			}}}
		}))
	}

	// One second apart, and as mixed as the Board keeps them: run events and
	// attempts in UTC, notes, steps and signals in the machine's own zone.
	mixed := func(b *vm.Board) {
		here := time.FixedZone("", 5*3600)
		utc := func(s int) time.Time { return time.Date(2026, 1, 1, 20, 32, s, 0, time.UTC) }
		b.Activity = []vm.Event{
			{At: utc(16), Last: utc(18).In(here), Count: 2, Kind: "note", Text: "note twice"},
			{At: utc(12), Kind: "plan", Text: "plan approved"},
			{At: utc(11).In(here), Kind: "note", Text: "note once"},
		}
		b.Steps.Items = []vm.Step{{At: utc(15).In(here), Kind: "read", Text: "read again"}, {At: utc(13), Kind: "read", Text: "read plan"}}
		b.Lanes.Items = []vm.Lane{{Name: "worker-1", Task: "T2", Signal: vm.Signal{At: utc(14).In(here), State: "quiet", Label: "quiet"}}}
		b.Tasks = []vm.Task{{ID: "T1", ManualAttempts: []marshal.ManualAttempt{{TaskID: "T1", Stage: "build", Phase: "started", Started: utc(10), Finished: utc(17)}}}}
	}

	input, err := json.Marshal(map[string]any{
		"private": private,
		"frames": map[string]json.RawMessage{
			"first":        frame("tasklist", "R1", on, work(3)),
			"grown":        frame("tasklist", "R1", on, work(5)),
			"otherRun":     frame("tasklist", "R2", on, work(1)),
			"otherProject": frame("other", "R2", on, work(1)),
			"mixed":        frame("tasklist", "R1", on, mixed),
			"empty":        frame("tasklist", "R1", on, nil),
			"simple":       frame("tasklist", "R1", off, work(3)),
			"legacy":       frame("tasklist", "R1", nil, work(3)),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "testdata/console-logs-adapter.cjs")
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.CombinedOutput()
	if strings.Contains(string(out), "sample-value") {
		t.Fatal("a private sample reached the test output")
	}
	if err != nil {
		t.Fatalf("Console Logs adapter: %v\n%s", err, out)
	}
}
