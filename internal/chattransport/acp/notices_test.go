package acp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func TestNoticesRetriesAndCompaction(t *testing.T) {
	a := newAgent(canBoth)
	s := opened(t, a, Options{Name: "Codex", Notices: true, ModelNotice: "Model rerouted", Retrying: "codex"})
	var hello struct {
		Can struct {
			Session map[string]json.RawMessage `json:"session"`
		} `json:"clientCapabilities"`
	}
	_ = json.Unmarshal([]byte(a.params(t, "initialize")), &hello)
	if string(hello.Can.Session["notices"]) != "{}" || string(hello.Can.Session["compaction"]) != "{}" {
		t.Errorf("offered: %v", hello.Can.Session)
	}
	send(t, s, "m1")
	p := a.current()
	eventually(t, "no prompt", func() bool { return p.id() != "" })
	retry := func(why string, again bool) {
		p.update(object{"sessionUpdate": "session_info_update", "_meta": object{"codex": object{"error": object{"message": why, "willRetry": again}}}})
	}
	retry("Overloaded", true)
	retry("Overloaded", true)
	retry("It is over", false)
	p.update(object{"sessionUpdate": "notice", "severity": "warning", "title": "Low disk", "description": "Free some\nspace."})
	p.update(object{"sessionUpdate": "notice", "severity": "info", "title": "Model rerouted", "description": "Switched from a to b (busy)."})
	for _, c := range []struct{ id, status string }{{"c1", "in_progress"}, {"c1", "completed"}, {"c1", "completed"}, {"c2", "in_progress"}, {"c2", "failed"}, {"c3", "completed"}} {
		p.update(object{"sessionUpdate": "compaction_update", "compactionId": c.id, "status": c.status})
	}
	p.update(object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": "end"}})
	var got []string
	for {
		o := next(t, s)
		if o.Event == nil || o.Turn != "m1" {
			continue
		}
		e := o.Event
		if e.Kind == chattransport.EventTextDelta {
			break
		}
		got = append(got, strings.TrimSpace(strings.Join([]string{string(e.Kind), e.Note, e.ToolID, e.Text}, " ")))
	}
	want := []string{
		"error retry  synthetic tries again: Overloaded",
		"error warning  synthetic warns: Low disk: Free some space.",
		"error model  synthetic: Model rerouted: Switched from a to b (busy).",
		"tool_use compacted c1", "tool_result  c1",
		"tool_use compacted c2", "tool_result  c2 failed",
		"error compacted  synthetic shortened the conversation",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
