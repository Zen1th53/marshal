//go:build !governed

package driver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const (
	maskAssistantLine = `{"type":"assistant","message":{"content":[{"type":"text","text":"use --token=\"alpha\\\"bravo\" ok"}]}}`
	maskResultLine    = `{"type":"result","result":"Denied: tool --token=fixture-value","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"tool --token short"}}]}`
)

func TestMaskManualHandIn(t *testing.T) {
	t.Setenv("HOME", "/srv/u/alice")
	manual := Request{Manual: true}
	build := func() marshal.HandIn {
		return marshal.HandIn{
			Provider:          "claude",
			Diff:              "+token := \"--token=fixture-value\"",
			FilesTouched:      []string{"a.go"},
			RuntimeObserved:   []marshal.CommandRecord{{Command: "claude", Output: maskAssistantLine + "\n" + maskResultLine}, {Command: "go test /srv/u/alice/x", Output: "ok"}},
			Claims:            []string{`Denied: tool --token="alpha\"bravo"`},
			PermissionDenials: []string{"Bash: tool --token=fixture-value"},
		}
	}
	for _, provider := range []string{"claude", "agy"} {
		out := build()
		out.Provider = provider
		maskManualHandIn(manual, &out)
		for _, line := range strings.Split(out.RuntimeObserved[0].Output, "\n") {
			if !json.Valid([]byte(line)) {
				t.Errorf("%s: line is not JSON any more: %q", provider, line)
			}
		}
		stored, _ := json.Marshal([]any{out.RuntimeObserved[0], out.Claims, out.PermissionDenials})
		for _, secret := range []string{"bravo", "fixture-value", "short"} {
			if strings.Contains(string(stored), secret) {
				t.Errorf("%s: %q kept in %s", provider, secret, stored)
			}
		}
		if out.RuntimeObserved[1].Command != "go test /srv/u/alice/x" || out.Diff != build().Diff || out.FilesTouched[0] != "a.go" {
			t.Errorf("%s: evidence changed: %+v", provider, out)
		}
	}
	out := build()
	maskManualHandIn(Request{}, &out)
	if want := build(); out.RuntimeObserved[0] != want.RuntimeObserved[0] || out.Claims[0] != want.Claims[0] || out.PermissionDenials[0] != want.PermissionDenials[0] {
		t.Errorf("a non-Manual hand-in changed: %+v", out)
	}
}

func TestMaskManualHandInSubstitutesWorktreeBeforeMasking(t *testing.T) {
	t.Setenv("HOME", "/srv/u/alice")
	req := Request{Manual: true, Worktree: "/srv/u/alice/proj/.marshal/worktrees/w1"}
	out := marshal.HandIn{RuntimeObserved: []marshal.CommandRecord{{Output: "cd " + req.Worktree + "/pkg and /srv/u/alice/other"}}}
	maskManualHandIn(req, &out)
	if got, want := out.RuntimeObserved[0].Output, "cd ./pkg and ~/other"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

// The reported record of a check the worker ran is found after masking, for
// a plain record and for Claude's "Bash {json}" one.
func TestMaskedReportedChecksStillCount(t *testing.T) {
	t.Setenv("HOME", "/srv/u/alice")
	for _, check := range []string{"tool --token abc", `tool --password "a b" --run x`, "/srv/u/alice/bin/t", "go vet ./... && go test -run x ./a"} {
		input, _ := json.Marshal(map[string]string{"command": check})
		req := Request{Manual: true, Task: marshal.Task{Checks: []marshal.Check{{Command: check}}}}
		for name, command := range map[string]string{"plain": check, "claude": "Bash " + string(input)} {
			out := marshal.HandIn{Diff: "x", WorkerReported: []marshal.CommandRecord{{Command: command}}}
			maskManualHandIn(req, &out)
			if note := marshal.HandInNote(req.Task, out); strings.Contains(note, "did not run its check") {
				t.Errorf("%s %q: %s (stored %q)", name, check, note, out.WorkerReported[0].Command)
			}
			if got := out.WorkerReported[0].Command; strings.Contains(got, "abc") || strings.Contains(got, "a b") || strings.Contains(got, "/srv/u/alice") {
				t.Errorf("%s %q stored unmasked: %q", name, check, got)
			}
		}
	}
}

func TestMaskedClaudeToolRecordIsMaskedAsJSON(t *testing.T) {
	t.Setenv("HOME", "/srv/u/alice")
	input, _ := json.Marshal(map[string]string{"command": `tool --password "a b" --run x`})
	out := marshal.HandIn{WorkerReported: []marshal.CommandRecord{{Command: "Bash " + string(input)}}}
	maskManualHandIn(Request{Manual: true}, &out)
	got := out.WorkerReported[0].Command
	if !strings.HasPrefix(got, "Bash ") || !json.Valid([]byte(strings.TrimPrefix(got, "Bash "))) || strings.Contains(got, `b\"`) || strings.Contains(got, "a b") {
		t.Errorf("record = %q", got)
	}
}

func TestRecordKeptNativeWorkMasksOutput(t *testing.T) {
	t.Setenv("HOME", "/srv/u/alice")
	task, wt := newTask(t)
	task.Checks = []marshal.Check{{Command: "echo --token=fixture-value"}}
	req := Request{Manual: true, Task: task, Worktree: wt}
	out, err := RecordKeptNativeWork(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.RuntimeObserved) != 1 || out.RuntimeObserved[0].Command != task.Checks[0].Command || strings.Contains(out.RuntimeObserved[0].Output, "fixture-value") || !strings.Contains(out.RuntimeObserved[0].Output, "[redacted]") {
		t.Errorf("check record = %+v", out.RuntimeObserved)
	}
	req.Manual = false
	if out, err = RecordKeptNativeWork(context.Background(), req); err != nil || !strings.Contains(out.RuntimeObserved[0].Output, "fixture-value") {
		t.Errorf("a non-Manual record was masked: %+v, %v", out.RuntimeObserved, err)
	}
}
