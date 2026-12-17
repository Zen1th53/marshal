package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

var providerAuthStatus = regexp.MustCompile(`\b401\b`)

const providerAuthFailure = "provider sign-in or credentials"

// Inspect provider errors, excluding model/tool content and allowed limit
// events. A missing sign-in has no reset time and must never cool a provider.
func isProviderAuthFailure(text string) bool {
	lower := strings.ToLower(providerLimitText(text))
	if providerAuthStatus.MatchString(lower) {
		return true
	}
	for _, marker := range []string{
		"unauthorized", "unauthenticated", "not logged in", "not signed in",
		"login required", "sign-in required", "authentication required", "authentication failed",
		"authentication error", "missing auth", "missing credential", "no credentials", "credentials are missing", "must be logged in", "not authenticated",
		"credentials missing", "credentials not found", "invalid credentials", "credential broker unavailable", "please sign in", "please log in", "run codex login",
		"invalid api key", "invalid_api_key", "invalid_grant", "token expired", "token has expired",
		"sign-in expired", "sign in again",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return strings.Contains(lower, "auth.json") && (strings.Contains(lower, "no such file") || strings.Contains(lower, "not found") || strings.Contains(lower, "does not exist"))
}

// cliLaunchFailure is a provider CLI's own failed launch: its error, exit code
// and own error output, kept apart from anything the model said. Only this
// may mark a provider signed out.
type cliLaunchFailure struct {
	cause  error
	stderr []byte
	// text is the full error text, as before.
	text string
}

func (e *cliLaunchFailure) Error() string { return e.text }
func (e *cliLaunchFailure) Unwrap() error { return e.cause }

// cliOwnFailureText is the text of a provider CLI's own failure to start or
// authenticate: the launch error and the CLI's stderr. Stdout is the model's
// reply stream and is never read.
func cliOwnFailureText(runErr error, exitCode int, stderr []byte) string {
	if runErr == nil && exitCode == 0 {
		return ""
	}
	var sb strings.Builder
	if runErr != nil {
		sb.WriteString(runErr.Error())
	}
	sb.WriteString("\n")
	sb.Write(stderr)
	return sb.String()
}

// workerLaunchFailureText is what a worker CLI's own failed launch left on a
// finished handle: its run error and, when it exited non-zero and its launch
// produced no hand-in, its output if that is as short as a CLI's error (a
// worker that did any work prints far more, and its words are not the CLI's
// own). The handle's output is one record of the CLI's streams.
func workerLaunchFailureText(h *driver.Handle, handin marshal.HandIn) string {
	if h == nil || handin.ResultCommit != "" {
		return ""
	}
	obs, runErr, done := h.Outcome()
	if !done {
		return ""
	}
	var parts []string
	if runErr != nil {
		parts = append(parts, runErr.Error())
	}
	// The detector reads the CLI's raw output; only what is stored and shown
	// is masked. This text only pauses the task: marking the provider is the
	// caller's own, narrower test (and codex needs `codex login status`).
	raw, _ := h.RawOutput()
	if out := strings.TrimSpace(raw); obs.ExitCode != 0 && out != "" && len(out) <= 2048 {
		parts = append(parts, out)
	}
	return strings.Join(parts, "\n")
}

// workerFailureText is the worker's failure text as stored and shown: masked.
func workerFailureText(err error, handin marshal.HandIn, h *driver.Handle) (string, bool) {
	text, failed := workerFailureTextFrom(err, handin, h, false)
	return redactWorkerDiagnostic(text), failed
}

// workerDetectionText is the same text with the worker's output as the CLI
// wrote it, for the sign-in and limit detectors only. It is never stored or
// shown.
func workerDetectionText(err error, handin marshal.HandIn, h *driver.Handle) string {
	text, _ := workerFailureTextFrom(err, handin, h, true)
	return text
}

func workerFailureTextFrom(err error, handin marshal.HandIn, h *driver.Handle, raw bool) (string, bool) {
	var parts []string
	failed := err != nil
	if err != nil {
		parts = append(parts, err.Error())
	}
	if h != nil {
		obs, runErr, done := h.Outcome()
		if done {
			failed = failed || runErr != nil || obs.ExitCode != 0
			if runErr != nil && (err == nil || runErr.Error() != err.Error()) {
				parts = append(parts, runErr.Error())
			}
			output := obs.Output
			if raw {
				output, _ = h.RawOutput()
			}
			if output != "" && !strings.Contains(strings.Join(parts, "\n"), output) {
				parts = append(parts, output)
			}
		}
	}
	for _, rec := range handin.RuntimeObserved {
		if rec.Command == "worker" || strings.HasPrefix(rec.Command, "worker ") {
			failed = failed || rec.ExitCode != 0
			parts = append(parts, rec.Output)
		}
	}
	return strings.Join(parts, "\n"), failed
}

func workerSigninInstruction(provider string) string {
	switch marshalHarnessName(provider) {
	case "codex":
		return "run codex login (or set CODEX_HOME)"
	case "claude":
		return "run claude auth login (or set CLAUDE_CONFIG_DIR)"
	case "agy", "antigravity":
		return "start agy to sign in again"
	default:
		return "sign in with " + provider + " using the worker's provider home"
	}
}

// pauseWorkerAuth pauses the task for sign-in. markProvider says whether the
// provider itself is marked signed out; it is never fed from a worker's reply.
func (s *MarshalService) pauseWorkerAuth(ctx context.Context, runID, taskID, cause string, markProvider bool) error {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return model.ErrNotFound
	}
	t := &run.Tasks[i]
	if markProvider {
		s.runtime.NoteProviderAuthFailure(t.Worker)
	}
	reason := adapter.DiagnosticSummary(cause, 1000)
	plain := fmt.Sprintf("%s is not signed in for workers: %s. %s", t.Worker, workerSigninInstruction(t.Worker), reason)
	retireWorkerAuthLane(run, t)
	if err := marshal.SetTaskState(t, marshal.Escalated); err != nil {
		return err
	}
	t.EscalationCode, t.EscalationReason = marshal.CodeWorkerAuth, reason
	run.Operation = nil
	pauseMarshal(&run, marshal.Pause{Reason: plain, Detail: reason, Code: marshal.CodeWorkerAuth, Action: marshal.PauseRetryTask, TaskID: taskID, Resolutions: []string{"Sign in using the worker's provider home, then press Enter to retry."}})
	if err := s.record(ctx, runID, taskID, events.EventTypeMarshalEscalated, map[string]any{"reason": reason, "summary": plain, "infra_failure": providerAuthFailure, "worker": t.Worker}); err != nil {
		return err
	}
	if s.RecordActivity != nil {
		s.RecordActivity(plain)
	}
	return s.save(ctx, runID, run, rev)
}
