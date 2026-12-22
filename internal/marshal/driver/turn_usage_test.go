package driver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// readUsage passes a stream through the same buffer and observer as a worker's
// output, in small writes that split its records.
func readUsage(provider, stream string, limit int) execution.ProviderUsage {
	var agy agyUsage
	buf := newStreamBuffer(limit)
	if provider == "agy" {
		buf.observeLine = func(line []byte) { eachJSON(line, agy.event) }
	}
	for rest := []byte(stream); len(rest) > 0; {
		n := min(len(rest), 100)
		_, _ = buf.Write(rest[:n])
		rest = rest[n:]
	}
	return nativeUsage(provider, buf, &agy)
}

func wantUsage(t *testing.T, got execution.ProviderUsage, tokens, ms int64, calls int) {
	t.Helper()
	if !got.Reported || got.CompletionTokens == nil || *got.CompletionTokens != tokens || (got.ModelMs == nil) != (ms == 0) || ms != 0 && *got.ModelMs != ms || got.ModelCalls != calls {
		raw, _ := json.Marshal(got)
		t.Fatalf("usage = %s, want %d tokens in %d ms over %d calls", raw, tokens, ms, calls)
	}
	if got.DurationMs != 0 || got.PromptTokens != nil || got.TotalTokens != nil || got.CostUSD != nil {
		t.Fatalf("usage states a value that was not read: %+v", got)
	}
}

func wantUnknown(t *testing.T, got execution.ProviderUsage) {
	t.Helper()
	if got != (execution.ProviderUsage{}) {
		t.Fatalf("usage = %+v, want unknown", got)
	}
}

func TestNativeUsageCountsEveryModelCall(t *testing.T) {
	for _, tc := range []struct {
		name, provider, fixture string
		tokens, ms              int64
		calls                   int
	}{
		{"Claude, several calls of one model", "claude", "synthetic_claude_multicall.jsonl", 900, 9000, 0},
		// usage.output_tokens is 500 here: only the main conversation.
		{"Claude with a subagent and a second model", "claude", "synthetic_claude_subagent.jsonl", 2400, 30000, 0},
		// The last usage.output_tokens is 500: only the last reply, while the
		// time runs on from the first.
		{"Claude with two results", "claude", "synthetic_claude_two_results.jsonl", 4500, 56000, 0},
		// Tools took 39.75 s between the three calls.
		{"Antigravity, several steps with tools", "agy", "synthetic_agy_multistep.jsonl", 1200, 15000, 3},
		{"Codex, which reports no model time", "codex", "codex-exec.jsonl", 56, 0, 0},
		{"Antigravity, one recorded step", "agy", "agy-print.jsonl", 67, 7868, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := string(fixture(t, tc.fixture))
			for _, limit := range []int{maxStream, 64} { // whole, and with most of the head dropped
				wantUsage(t, readUsage(tc.provider, stream, limit), tc.tokens, tc.ms, tc.calls)
				wantUsage(t, readUsage(tc.provider, strings.TrimSpace(stream), limit), tc.tokens, tc.ms, tc.calls)
			}
		})
	}
}

func TestNativeUsageUnknown(t *testing.T) {
	claude := string(fixture(t, "synthetic_claude_multicall.jsonl"))
	agy := string(fixture(t, "synthetic_agy_multistep.jsonl"))
	cutLast := func(s string) string {
		s = strings.TrimSpace(s)
		return s[:strings.LastIndexByte(s, '\n')+1]
	}
	edit := func(s, old, new string) string {
		t.Helper()
		if !strings.Contains(s, old) {
			t.Fatalf("fixture lacks %q", old)
		}
		return strings.ReplaceAll(s, old, new)
	}
	for _, tc := range []struct{ name, provider, stream string }{
		{"no output", "claude", ""},
		{"Codex without its final record", "codex", cutLast(string(fixture(t, "codex-exec.jsonl")))},
		{"OpenCode is not verified", "opencode", `{"type":"step_finish","part":{"type":"step-finish","tokens":{"output":9}}}`},
		{"another CLI's record", "codex", claude},
		{"Claude without its final record", "claude", cutLast(claude)},
		{"Claude cut inside its final record", "claude", claude[:len(claude)-20]},
		{"Claude with an overlong final record", "claude", edit(claude, `"result":"done"`, `"result":"`+strings.Repeat("x", maxTerminalRecord)+`"`)},
		{"Claude without counts per model", "claude", string(fixture(t, "../../../adapter/claude/testdata/probe-stream-json.jsonl"))},
		{"Claude model without a count", "claude", edit(claude, `"outputTokens":900`, `"other":1`)},
		{"Claude without model time", "claude", edit(claude, `"duration_api_ms":9000,`, "")},
		{"Claude with zero model time", "claude", edit(claude, `"duration_api_ms":9000`, `"duration_api_ms":0`)},
		{"Claude with zero tokens", "claude", edit(claude, `"outputTokens":900`, `"outputTokens":0`)},
		{"Claude with a negative count", "claude", edit(claude, `"outputTokens":900`, `"outputTokens":-900`)},
		{"Antigravity without its final record", "agy", cutLast(agy)},
		{"Antigravity cut inside its final record", "agy", agy[:len(agy)-20]},
		{"Antigravity with a missing step", "agy", edit(agy, `"duration_seconds":3.5,"usage":{`, `"other":{`)},
		{"Antigravity step without a time", "agy", edit(agy, `"duration_seconds":3.5,`, "")},
		{"Antigravity result without a total", "agy", edit(agy, `"num_turns":1,"usage":{`, `"num_turns":1,"other":{`)},
		{"Antigravity working on after its result", "agy", agy + strings.Split(agy, "\n")[8] + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) { wantUnknown(t, readUsage(tc.provider, tc.stream, maxStream)) })
	}
}

// nativeObservations returns the worker observations of a hand-in, decoded as
// strictly as their reader does it.
func nativeObservations(t *testing.T, out marshal.HandIn) []execution.ProviderObservation {
	t.Helper()
	var all []execution.ProviderObservation
	for _, record := range out.RuntimeObserved {
		if record.Command != execution.NativeWorkerObservationCommand {
			continue
		}
		raw, ok := strings.CutSuffix(record.Output, execution.ProviderObservationRecordSuffix)
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		var o execution.ProviderObservation
		if err := decoder.Decode(&o); !ok || record.ExitCode != 0 || err != nil {
			t.Fatalf("observation record %+v: %v", record, err)
		}
		if err := execution.ValidateProviderObservation(&o); err != nil {
			t.Fatal(err)
		}
		if canonical, _ := json.Marshal(o); string(canonical) != raw {
			t.Fatalf("observation is not canonical: %s", raw)
		}
		all = append(all, o)
	}
	return all
}

func TestNativeHandInCarriesReportedUsage(t *testing.T) {
	for _, manual := range []bool{false, true} {
		for _, tc := range []struct {
			name, provider, effort, stream string
			tokens, ms                     int64 // zero: unknown
			calls, records                 int
		}{
			{"Claude", "claude", "", "synthetic_claude_subagent.jsonl", 2400, 30000, 0, 1},
			{"Claude with an effort", "claude", "high", "synthetic_claude_subagent.jsonl", 2400, 30000, 0, 1},
			{"Claude with an effort and unknown usage", "claude", "high", "agy-print.jsonl", 0, 0, 0, 1},
			{"Claude with unknown usage", "claude", "", "agy-print.jsonl", 0, 0, 0, 1},
			{"Antigravity", "agy", "", "synthetic_agy_multistep.jsonl", 1200, 15000, 3, 1},
			{"Codex", "codex", "", "codex-exec.jsonl", 56, 0, 0, 1},
			{"Codex with an effort", "codex", "high", "codex-exec.jsonl", 56, 0, 0, 1},
		} {
			name := tc.name
			if manual {
				name += ", Manual"
			}
			t.Run(name, func(t *testing.T) {
				task, wt := newTask(t)
				task.Checks = []marshal.Check{{Command: "test -f README"}}
				t.Setenv("MARSHAL_TEST_FAKE_STREAM", streamFile(t, string(fixture(t, tc.stream))))
				d := map[string]func(string) Native{"claude": Claude, "agy": Agy, "codex": Codex}[tc.provider](fakeBinary(t))
				if tc.effort != "" {
					task.WorkerChoice = &marshal.WorkerChoice{Provider: tc.provider, Model: "m", ModelArg: "m", Effort: tc.effort, EffortArg: tc.effort}
					d.ConfigureLaunch = func(_ context.Context, _ Request, argv, env []string) ([]string, []string, func(), error) {
						if tc.provider == "codex" {
							return append([]string{"exec", "-c", `model_reasoning_effort="` + tc.effort + `"`}, argv[1:]...), env, nil, nil
						}
						return append([]string{"--effort", tc.effort}, argv...), env, nil, nil
					}
				}
				out := handIn(t, d, Request{RunID: "RUN-1", Task: task, Worktree: wt, Brief: "work", Manual: manual})
				got := nativeObservations(t, out)
				if len(got) != tc.records {
					t.Fatalf("%d observation records, want %d: %+v", len(got), tc.records, out.RuntimeObserved)
				}
				// Readers find the checks at the end of the records.
				if last := out.RuntimeObserved[len(out.RuntimeObserved)-1]; last.Command != "test -f README" {
					t.Fatalf("last record is %q, want the check", last.Command)
				}
				if got[0].Provider != tc.provider || got[0].RunID != "RUN-1" || got[0].TaskID != "T1" || got[0].StartEffort != tc.effort || got[0].TimingBasis != "unknown" {
					t.Fatalf("observation = %+v", got[0])
				}
				if got[0].Usage.DurationMs <= 0 {
					t.Fatalf("no process time in %+v", got[0].Usage)
				}
				got[0].Usage.DurationMs = 0
				if tc.tokens == 0 {
					wantUnknown(t, got[0].Usage)
					return
				}
				wantUsage(t, got[0].Usage, tc.tokens, tc.ms, tc.calls)
			})
		}
	}
}

// A session that belongs to no task keeps no observation.
func TestNativeSessionWithoutTaskCarriesNoUsage(t *testing.T) {
	t.Setenv("MARSHAL_TEST_FAKE_STREAM", streamFile(t, string(fixture(t, "synthetic_claude_multicall.jsonl"))))
	h, err := Claude(fakeBinary(t)).launch(t.Context(), Request{Worktree: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-h.done
	if len(h.runtimeObserved) != 0 {
		t.Fatalf("observations = %+v", h.runtimeObserved)
	}
}
