package codexrpc_test

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func TestForkBeforeAMessage(t *testing.T) {
	c := newCodex()
	turn := func(id, message string) object {
		return object{"id": id, "items": []object{{"type": "reasoning"}, {"type": "userMessage", "clientId": message}}}
	}
	c.play = func(p *codexProcess, m message) bool {
		if m.Method != "thread/turns/list" {
			return false
		}
		p.write(object{"id": m.ID, "result": object{"data": []object{turn("turn-1", "one"), turn("turn-2", "two"), turn("turn-3", "three")}}})
		return true
	}
	d := startTurn(t, c)
	c.current().complete("completed", nil)
	expect(t, d, "one result | new-thread")
	ref := chattransport.SessionRef{ID: "new-thread"}
	if copied, err := d.ForkBefore(testContext(t), ref, "three"); err != nil || copied.ID != "copy-of-new-thread" {
		t.Fatalf("%v %v", copied, err)
	}
	if got := c.sent("thread/fork"); len(got) != 1 || got[0] != `{"approvalsReviewer":"user","cwd":"/project","excludeTurns":true,"lastTurnId":"turn-2","threadId":"new-thread"}` {
		t.Fatalf("sent %s", got)
	}
	for _, message := range []string{"one", "unknown"} {
		if _, err := d.ForkBefore(testContext(t), ref, message); !errors.Is(err, chattransport.ErrRefused) {
			t.Errorf("%s: %v", message, err)
		}
	}
	if got := c.sent("thread/fork"); len(got) != 1 {
		t.Fatalf("a refusal made a copy: %s", got)
	}
}
