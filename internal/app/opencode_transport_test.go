package app

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/sandbox"
)

func transportErrorEvent(kind, message string) map[string]any {
	return map[string]any{"type": "error", "error": map[string]any{"type": kind, "message": message}}
}

func TestOpenCodeTransportGuidance(t *testing.T) {
	validate := validateHarnessProbe
	if sandbox.HostExecutionPreferred() {
		validate = validateHostHarnessProbe
	}
	for _, exit := range []int{1, 0} {
		result := adapter.Result{
			Status:   adapter.StatusFailure,
			ExitCode: exit,
			Events:   []map[string]any{transportErrorEvent("unknown", "Transport: EACCES: synthetic detail")},
			Stderr:   []byte("synthetic stderr"),
		}
		cause := validate(result)
		if !errors.Is(cause, errHarnessProbeReply) {
			t.Fatalf("exit %d: expected failed probe, got %v", exit, cause)
		}
		probe := harnessProbeFailure("opencode", result, cause)
		worker := openCodeWorkerFailure(result)
		if !errors.Is(probe, errHarnessProbeReply) || !strings.HasPrefix(probe.Error(), cause.Error()) {
			t.Fatalf("lost probe cause: %v", probe)
		}
		if runtime.GOOS != "linux" || sandbox.HostExecutionPreferred() {
			if probe.Error() != cause.Error()+": stderr: synthetic stderr" || worker != openCodeFailure(result.Events).Error() {
				t.Fatalf("unexpected guidance: %v / %s", probe, worker)
			}
			continue
		}
		if !strings.HasPrefix(worker, "OpenCode reported a stream error: Transport: EACCES") {
			t.Fatalf("lost worker diagnostic: %s", worker)
		}
		for _, msg := range []string{worker, probe.Error()} {
			if !strings.Contains(msg, "Transport: EACCES") || !strings.Contains(msg, "governed Linux") ||
				!strings.Contains(msg, "/harness verify codex") || strings.Contains(msg, "synthetic") {
				t.Errorf("unexpected diagnostic: %s", msg)
			}
		}
	}
}

func TestOpenCodeTransportScope(t *testing.T) {
	denied := transportErrorEvent("unknown", "Transport: EACCES")
	for _, tc := range []struct {
		name   string
		events []map[string]any
		stderr string
	}{
		{"file", []map[string]any{transportErrorEvent("unknown", "open: EACCES")}, ""},
		{"other code", []map[string]any{transportErrorEvent("unknown", "Transport: EACCES_OTHER")}, ""},
		{"text", []map[string]any{{"type": "text", "message": "Transport: EACCES"}}, ""},
		{"stderr alone", nil, "Transport: EACCES"},
		{"auth detail", []map[string]any{transportErrorEvent("unknown", "Transport: EACCES: authentication required")}, ""},
		{"auth", []map[string]any{denied, transportErrorEvent("provider.auth", "sign in")}, ""},
		{"limit", []map[string]any{denied, transportErrorEvent("provider.quota", "Transport: EACCES")}, ""},
		{"stderr auth", []map[string]any{denied}, "authentication required"},
		{"stderr limit", []map[string]any{denied}, "quota exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := adapter.Result{Status: adapter.StatusFailure, ExitCode: 1, Events: tc.events, Stderr: []byte(tc.stderr)}
			probe := harnessProbeFailure("opencode", result, checkHarnessProbeReply(result))
			want := openCodeFailureSummary
			if selected := openCodeFailure(tc.events); selected != nil {
				want = selected.Error()
			}
			if got := openCodeWorkerFailure(result); got != want || strings.Contains(probe.Error(), "/harness verify") {
				t.Fatalf("unexpected guidance: %v / %s", probe, got)
			}
		})
	}

	result := adapter.Result{Status: adapter.StatusFailure, ExitCode: 1, Events: []map[string]any{denied}}
	if err := checkHarnessProbeReply(result); harnessProbeFailure("codex", result, err) != err {
		t.Fatal("changed another provider's failure")
	}
	result.Status, result.ExitCode, result.FinalText = adapter.StatusSuccess, 0, harnessProbeReply
	for _, validate := range []func(adapter.Result) error{validateHarnessProbe, validateHostHarnessProbe} {
		err := validate(result)
		if err == nil || errors.Is(err, errHarnessProbeReply) || harnessProbeFailure("opencode", result, err) != err {
			t.Fatalf("expected unchanged isolation refusal, got %v", err)
		}
	}
}
