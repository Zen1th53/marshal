package acp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

func TestSessionIsClosedBeforeTheProcess(t *testing.T) {
	c := codexIn(t, "plain").start()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(c.asked("session/close"), "sessionId"); n != 1 {
		t.Errorf("the session was closed %d times", n)
	}
	// An agent that does not offer it, or does not answer, holds nothing up for long.
	silent := acptest.Scenario{}
	if err := json.Unmarshal([]byte(`{"on":{"session/close":{"silent":true}}}`), &silent); err != nil {
		t.Fatal(err)
	}
	c = codexTalks(t, CodexOptions{}, silent).start()
	if err := c.Close(); err != nil {
		t.Error(err)
	}
}

func TestLastWordsOfADeadAdapter(t *testing.T) {
	dies := acptest.Scenario{Turns: []acptest.Turn{{Steps: []acptest.Step{{Crash: "file:///adapter/index.js:7\nTypeError: x is not a function\n    at run (index.js:7:1)\n\nNode.js v22.11.0"}}}}}
	c := codexTalks(t, CodexOptions{}, dies).start()
	c.say("1")
	last := c.until("its last words", codexKind(chattransport.EventToolResult))
	if last.Turn != "1" || !strings.Contains(last.Event.Output, "TypeError: x is not a function\n    at run") {
		t.Errorf("last words: %+v", last.Event)
	}
	if end := c.until("the end", codexKind(chattransport.EventExit)); end.Turn != "1" {
		t.Errorf("the exit: %+v", end)
	}
}
