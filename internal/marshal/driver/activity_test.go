package driver

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The lane follows a Codex worker through one task: a running command that goes
// silent, its to-do list, a sub-agent, a retry and another model.
func TestWorkerActivityFollowsCodex(t *testing.T) {
	start := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	var a WorkerActivity
	feed := func(at time.Duration, lines ...string) marshal.LaneActivity {
		for _, line := range lines {
			a.Line(line, start.Add(at))
		}
		return a.Now(start.Add(at))
	}
	got := feed(0, `{"type":"thread.started","thread_id":"x"}`,
		`{"type":"item.started","item":{"id":"1","type":"command_execution","command":"/bin/zsh -lc 'go test ./...'","status":"in_progress"}}`)
	if got.Doing != "running go test ./..." || !got.DoingSince.Equal(start) || got.MayWaitForInput {
		t.Fatalf("running: %+v", got)
	}
	if got = a.Now(start.Add(marshal.InputHintAfter)); !got.MayWaitForInput {
		t.Fatalf("silent: %+v", got)
	}
	got = feed(3*time.Minute, `{"type":"item.completed","item":{"id":"1","type":"command_execution","command":"x","exit_code":0}}`,
		`{"type":"item.updated","item":{"id":"2","type":"todo_list","items":[{"text":"Read","completed":true},{"text":"Write the parser test","completed":false}]}}`,
		`{"type":"item.completed","item":{"id":"3","type":"collab_tool_call","tool":"spawn_agent","agents_states":{"s1":{"status":"running"},"s2":{"status":"completed"}}}}`,
		`{"type":"item.completed","item":{"id":"4","type":"error","message":"model rerouted: gpt-a -> gpt-b (HighRiskCyberActivity)"}}`)
	if got.Doing != "" || got.MayWaitForInput || got.TodoDone != 1 || got.TodoTotal != 2 || got.TodoNow != "Write the parser test" || got.Helpers != 1 ||
		got.Notice != "Codex changed the model: gpt-a → gpt-b" {
		t.Fatalf("after: %+v", got)
	}
	if got = feed(4*time.Minute, `{"type":"error","message":"Reconnecting... 2/5"}`); got.Notice != "Codex tries again: Reconnecting... 2/5" {
		t.Fatalf("retry: %+v", got)
	}
	if got = feed(5*time.Minute, `{"type":"item.completed","item":{"id":"5","type":"file_change","changes":[{"path":"~/p/composer.go"}]}}`); got.Doing != "edited composer.go" || got.DoingSince != nil || got.Notice != "Codex changed the model: gpt-a → gpt-b" {
		t.Fatalf("went on: %+v", got)
	}
}

func TestWorkerActivityFollowsClaude(t *testing.T) {
	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	var a WorkerActivity
	a.Line(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Agent","input":{"description":"look"}},{"type":"tool_use","id":"t2","name":"TodoWrite","input":{"todos":[{"content":"A","status":"completed"},{"content":"B","status":"in_progress"}]}}]}}`, now)
	if got := a.Now(now); got.Helpers != 1 || got.TodoDone != 1 || got.TodoTotal != 2 || got.TodoNow != "B" || got.Doing != "running a sub-agent" {
		t.Fatalf("working: %+v", got)
	}
	a.Line(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`, now)
	a.Line(`{"type":"system","subtype":"api_retry","attempt":1,"max_retries":10,"retry_delay_ms":7000,"error":"rate_limit"}`, now)
	got := a.Now(now)
	if got.Helpers != 0 || got.Doing != "" || got.RetryAt == nil || !got.RetryAt.Equal(now.Add(7*time.Second)) {
		t.Fatalf("retrying: %+v", got)
	}
	if words := strings.Join(got.Words(now), "|"); words != "retrying in 7s · Claude: rate limit|1 of 2 · B" {
		t.Fatalf("words = %q", words)
	}
}

// JSON escapes can hide a value from the masking of the raw line.
func TestWorkerActivityMasksDecodedText(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	hidden := strings.Replace(secret, "_", `\u005f`, 1)
	var a WorkerActivity
	a.Line(`{"type":"item.started","item":{"id":"1","type":"command_execution","command":"curl -H 'token: `+hidden+`' x"}}`, time.Now())
	a.Line(`{"type":"item.updated","item":{"id":"2","type":"todo_list","items":[{"text":"use `+hidden+`","completed":false}]}}`, time.Now())
	a.Line(`{"type":"item.completed","item":{"id":"3","type":"error","message":"bad `+hidden+`"}}`, time.Now())
	got := a.Now(time.Now())
	if all := got.Doing + got.TodoNow + got.Notice; got.Doing == "" || got.TodoNow == "" || got.Notice == "" || strings.Contains(all, secret) {
		t.Fatalf("activity shows the secret or nothing: %+v", got)
	}
}
