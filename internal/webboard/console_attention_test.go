package webboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os/exec"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// Exercise the installed wire mapping and two epochs of the same card.
// Supply the frames over stdin so action material stays out of test logs.
func TestConsoleAttention(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	b := vm.Board{
		Top:   vm.TopBar{State: "YOUR TURN", WorkMode: "auto", Inbox: 2},
		Inbox: vm.Inbox{Count: 2, Lines: []string{"plan Approve plan?", "check the requirements"}},
		Decision: &vm.Decision{
			Title: "Approve plan?", Kind: "plan", Revision: "plan:1",
			Plan: &vm.PlanPreview{ID: "P", Version: 1, Digest: "first", Tasks: []vm.PlanTask{
				{ID: "T1", Title: "Document changes", Checks: []string{"Check links"}},
			}},
			Choices: []vm.Choice{
				{ID: "from-you.decide", Value: "allow", Key: "⏎/y", Label: "approve"},
				{ID: "from-you.decide", Value: "deny", Key: "n", Label: "not now"},
			},
		},
	}
	server, source, log := startActing(t, b)
	request := func(f Frame, value string) []byte {
		body, err := json.Marshal(map[string]string{
			"action": "decide", "card": f.Act.Card, "choice": "from-you.decide", "value": value,
			"cardRevision": f.Decision.Revision, "planDigest": f.Decision.Plan.Digest,
			"token": f.Act.Tokens[ChoiceToken("from-you.decide", value)],
		})
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	f, other := boardFrame(t, server), boardFrame(t, server)
	if r, result := post(t, server, request(f, "allow"), nil); r.StatusCode != http.StatusOK || result.Status != "done" {
		t.Fatalf("first client got %d, %s", r.StatusCode, result.Status)
	}
	if r, _ := post(t, server, request(other, "deny"), nil); r.StatusCode != http.StatusConflict {
		t.Fatalf("competing client got %d", r.StatusCode)
	}
	next := boardFrame(t, server)
	changed := *b.Decision
	changed.Revision = "plan:2"
	b.Decision = &changed
	source.set(b)
	server.invalidateFrame()
	if r, _ := post(t, server, request(next, "allow"), nil); r.StatusCode != http.StatusConflict {
		t.Fatalf("stale revision got %d", r.StatusCode)
	}
	if got := log.taken(); len(got) != 1 || got[0].Value != "allow" || got[0].Digest != "first" {
		t.Fatal("expected only the first client's bound approval")
	}
	input, err := json.Marshal([]Frame{f, next})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "testdata/console-attention.cjs", "--frames")
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("attention interactions: %v\n%s", err, out)
	}
}
