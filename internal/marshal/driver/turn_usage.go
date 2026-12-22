package driver

import (
	"encoding/json"
	"math"

	"github.com/Zen1th53/marshal/internal/execution"
)

// nativeUsage is what a worker's CLI itself reported about its finished task:
// the output tokens and the model time of the same calls. What it did not
// report is unknown, never zero and never estimated.
//
// Codex reports its tokens without a model time, so it has no speed. OpenCode's
// figures have not been verified, so it reports nothing.
func nativeUsage(provider string, stdout *streamBuffer, agy *agyUsage) execution.ProviderUsage {
	switch provider {
	case "claude":
		if record, _, ok := stdout.terminal(); ok {
			return claudeUsage(record)
		}
	case "codex":
		if record, _, ok := stdout.terminal(); ok {
			return codexUsage(record)
		}
	case "agy":
		stdout.flushLine() // the last record can lack its line end
		return agy.reported()
	}
	return execution.ProviderUsage{}
}

// codexUsage reads the record that ends the one turn of a Codex worker. Its
// output tokens count that turn, reasoning included.
func codexUsage(record []byte) execution.ProviderUsage {
	var turn struct {
		Type  string `json:"type"`
		Usage struct {
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(record, &turn) != nil || turn.Type != "turn.completed" || turn.Usage.OutputTokens <= 0 {
		return execution.ProviderUsage{}
	}
	return execution.ProviderUsage{Reported: true, CompletionTokens: &turn.Usage.OutputTokens}
}

// claudeUsage reads the result record that ends a Claude stream.
//
// duration_api_ms and modelUsage both count every model call of the process,
// subagents and secondary models included. The record's usage field does not:
// it covers only the main conversation since the previous result, so it must
// never be paired with that time.
//
// num_turns is not a count of model calls, so the calls stay unknown.
func claudeUsage(record []byte) execution.ProviderUsage {
	var result struct {
		Type       string `json:"type"`
		ModelMs    int64  `json:"duration_api_ms"`
		ModelUsage map[string]struct {
			OutputTokens *int64 `json:"outputTokens"`
		} `json:"modelUsage"`
	}
	if json.Unmarshal(record, &result) != nil || result.Type != "result" {
		return execution.ProviderUsage{}
	}
	var tokens int64
	for _, model := range result.ModelUsage {
		if model.OutputTokens == nil || *model.OutputTokens < 0 || *model.OutputTokens > math.MaxInt64-tokens {
			return execution.ProviderUsage{}
		}
		tokens += *model.OutputTokens
	}
	return measuredUsage(tokens, result.ModelMs, 0)
}

// agyUsage adds up the model calls of an Antigravity stream while it runs. The
// stream reports each call as one finished agent_response step with its own
// tokens and time; tools are steps of another type, and their time is not part
// of an agent_response.
type agyUsage struct {
	calls   int
	tokens  float64
	seconds float64
	// untimed is set by a call that has tokens but no time.
	untimed bool
	// total is what the closing result record counted for all calls, or nil
	// while the stream has not ended with one.
	total *float64
}

func (u *agyUsage) event(event map[string]any) {
	switch event["event"] {
	case "step_update":
		step, _ := event["step_update"].(map[string]any)
		if step["step_type"] != "agent_response" || step["state"] != "DONE" {
			return
		}
		u.total = nil
		usage, _ := step["usage"].(map[string]any)
		tokens, _ := usage["output_tokens"].(float64)
		if tokens == 0 {
			return
		}
		seconds, _ := step["duration_seconds"].(float64)
		u.untimed = u.untimed || seconds <= 0
		u.calls++
		u.tokens += tokens
		u.seconds += seconds
	case "result":
		u.total = nil
		result, _ := event["result"].(map[string]any)
		usage, _ := result["usage"].(map[string]any)
		if total, ok := usage["output_tokens"].(float64); ok {
			u.total = &total
		}
	}
}

// reported is the sum of the calls when the closing record confirms that none
// of them is missing.
func (u *agyUsage) reported() execution.ProviderUsage {
	if u.untimed || u.total == nil || *u.total != u.tokens {
		return execution.ProviderUsage{}
	}
	ms := math.Round(u.seconds * 1000)
	if !(u.tokens < 1<<53 && ms < 1<<53) {
		return execution.ProviderUsage{}
	}
	return measuredUsage(int64(u.tokens), int64(ms), u.calls)
}

func measuredUsage(tokens, modelMs int64, calls int) execution.ProviderUsage {
	if tokens <= 0 || modelMs <= 0 {
		return execution.ProviderUsage{}
	}
	return execution.ProviderUsage{Reported: true, CompletionTokens: &tokens, ModelMs: &modelMs, ModelCalls: calls}
}
