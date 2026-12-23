package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
)

const providerObservationRecordPrefix = "process05 provider-observation "
const providerObservationRecordSuffix = execution.ProviderObservationRecordSuffix

func decodeProviderObservationRecord(record marshal.CommandRecord) (*execution.ProviderObservation, []byte, error) {
	if record.ExitCode != 0 || len(record.Output) > 4096+len(providerObservationRecordSuffix) || !strings.HasSuffix(record.Output, providerObservationRecordSuffix) {
		return nil, nil, errors.New("runtime provider observation record malformed or oversized")
	}
	raw := []byte(strings.TrimSuffix(record.Output, providerObservationRecordSuffix))
	var observed execution.ProviderObservation
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&observed); err != nil {
		return nil, nil, err
	}
	if err := execution.ValidateProviderObservation(&observed); err != nil {
		return nil, nil, err
	}
	canonical, err := json.Marshal(&observed)
	// The runtime encoder emits this exact canonical form. Strict equality also
	// refuses duplicate fields, trailing JSON, noncanonical aliases and unknowns.
	if err != nil || !bytes.Equal(canonical, raw) {
		return nil, nil, errors.New("runtime provider observation is not canonical typed JSON")
	}
	return &observed, canonical, nil
}

func process05ProviderObservation(task execution.TaskExecution, result adapter.Result, native *execution.NativeTurnBinding, basis string) *execution.ProviderObservation {
	if !isExtremeBuild && result.StartEffort == "" {
		return nil
	}
	o := &execution.ProviderObservation{Provider: result.Adapter, StartEffort: result.StartEffort, RunID: task.RunID, TaskID: task.TaskID, CanonicalTaskID: task.CanonicalTaskID, Attempt: task.Attempts, AttemptBasis: "execution_engine_admission", TimingBasis: "unknown"}
	if !isExtremeBuild {
		return o
	}
	o.Model, o.SessionID, o.TimingBasis = result.Model, result.SessionID, basis
	o.CLIEvents = process05CLIEventCounts(result)
	o.Usage = execution.ProviderUsage{Reported: result.Usage.Reported, PromptTokens: copyProviderValue(result.Usage.PromptTokens), CompletionTokens: copyProviderValue(result.Usage.CompletionTokens), TotalTokens: copyProviderValue(result.Usage.TotalTokens), CostUSD: copyProviderValue(result.Usage.CostUSD), ModelCalls: result.Usage.ModelCalls, DurationMs: result.Usage.DurationMs, ModelMs: copyProviderValue(result.Usage.ModelMs)}
	if result.Adapter == "agy" && native == nil && result.NativeEnvelope != "" {
		o.ProcessOutcome = &execution.ProviderProcessOutcome{Status: string(result.Status), ExitCode: result.ExitCode, TimedOut: result.TimedOut, Cancelled: result.Cancelled, OutputTruncated: result.OutputTruncated, NativeEnvelope: result.NativeEnvelope}
	}
	if native != nil {
		o.Provider = native.Provider
		o.ThreadID = native.ThreadID
		o.TurnID = native.TurnID
		o.SessionID = native.SessionID
		o.Model = native.Model
	}
	if !result.StartedAt.IsZero() && !result.EndedAt.IsZero() && !result.EndedAt.Before(result.StartedAt) {
		start, end := result.StartedAt.UTC(), result.EndedAt.UTC()
		o.StartedAt = &start
		o.EndedAt = &end
	} else {
		o.TimingBasis = "unknown"
	}
	return o
}

func copyProviderValue[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

// process05WorkerReply captures the provider's final answer as worker testimony.
func (r *Runtime) process05WorkerReply(ctx context.Context, result adapter.Result) string {
	reply, err := r.sanitizeProviderOutput(ctx, []byte(redaction.RedactAll(result.FinalText)))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(reply))
}

func marshalProcess05WorkerReply(run *execution.ExecutionRun, task execution.TaskExecution) string {
	if task.StartedAt == nil {
		return ""
	}
	for _, ev := range run.EvidenceRecords {
		if ev.RunID == run.RunID && ev.TaskID == task.TaskID && ev.Status == execution.EvidenceValid &&
			ev.ToolName == task.AssignedHarness && slices.Contains(task.CollectedEvidence, ev.EvidenceID) &&
			!ev.CreatedAt.Before(*task.StartedAt) && ev.WorkerReply != "" {
			return ev.WorkerReply
		}
	}
	return ""
}

// marshalProcess05Observations projects only bounded typed retained metadata,
// never raw provider output. It uses durable run evidence so restart collection
// does not depend on the in-memory oracle.
func marshalProcess05Observations(run *execution.ExecutionRun, task execution.TaskExecution) ([]marshal.CommandRecord, error) {
	var records []marshal.CommandRecord
	total := 0
	for _, ev := range run.Evidence {
		o := ev.ProviderObservation
		if ev.TaskID != task.TaskID || o == nil {
			continue
		}
		// Serial dependency rebuilds keep both attempts in one execution run.
		// The previous hand-in retains its own observations.
		if task.DependencyReturnCommit != "" && o.RunID == run.RunID && o.TaskID == task.TaskID &&
			o.CanonicalTaskID == task.CanonicalTaskID && o.Attempt > 0 && o.Attempt <= task.InterruptedAttempt {
			continue
		}
		if ev.Status != execution.EvidenceValid || o.RunID != run.RunID || o.TaskID != task.TaskID || o.CanonicalTaskID != task.CanonicalTaskID || o.Attempt != task.Attempts {
			return nil, fmt.Errorf("process 05: provider observation binding differs from completed task")
		}
		if err := execution.ValidateProviderObservation(o); err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(o)
		if err != nil {
			return nil, err
		}
		total += len(encoded)
		if len(encoded) > 4096 || total > 16384 || len(records) >= 16 {
			return nil, fmt.Errorf("process 05: provider observations exceed hand-in bound")
		}
		records = append(records, marshal.CommandRecord{Command: providerObservationRecordPrefix + ev.EvidenceID, Output: string(encoded) + providerObservationRecordSuffix})
	}
	return records, nil
}

// The pinned OpenCode JSON stream emits completed/error tool_use envelopes.
// Permission warnings are outside that JSON stream, so their absence never
// becomes a count of zero permission requests. No native payload is retained.
func process05CLIEventCounts(result adapter.Result) *execution.ProviderCLIEvents {
	if result.Adapter != "opencode" || result.SessionID == "" || len(result.Events) == 0 || len(result.Events) > 4096 || result.OutputTruncated {
		return nil
	}
	counts := &execution.ProviderCLIEvents{Basis: "native_cli_event"}
	for _, e := range result.Events {
		session, ok := e["sessionID"].(string)
		if !ok || session != result.SessionID {
			return nil
		}
		timestamp, ok := e["timestamp"].(float64)
		if !ok || timestamp <= 0 || timestamp > 9007199254740991 || timestamp != float64(int64(timestamp)) {
			return nil
		}
		kind, ok := e["type"].(string)
		if !ok {
			return nil
		}
		part, _ := e["part"].(map[string]any)
		switch kind {
		case "tool_use":
			if part["type"] != "tool" {
				return nil
			}
			state, ok := part["state"].(map[string]any)
			if !ok {
				return nil
			}
			switch state["status"] {
			case "completed":
				counts.ToolsCompleted++
			case "error":
				counts.ToolsFailed++
			default:
				return nil
			}
			counts.ToolUseEvents++
		case "text":
			if part["type"] != "text" {
				return nil
			}
		case "step_start":
			if part["type"] != "step-start" {
				return nil
			}
		case "step_finish":
			if part["type"] != "step-finish" {
				return nil
			}
		case "reasoning":
			if part["type"] != "reasoning" {
				return nil
			}
		case "error":
			if _, ok := e["error"].(map[string]any); !ok {
				return nil
			}
		default:
			return nil
		}
		counts.CapturedEvents++
	}
	return counts
}
