package webboard

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The terminal's title and the page count the same questions: a frame that asks
// nothing of the owner is a sign of waiting on neither.
func TestTerminalAndPageAgreeOnWhatWaits(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	kind := func(k vm.AttentionKind) vm.Console { return vm.Console{Attention: &vm.Attention{Kind: k}} }
	cases := []struct {
		name    string
		board   vm.Board
		console vm.Console
		waits   bool
	}{
		{"nothing", vm.Board{}, vm.Console{}, false},
		{"a card", vm.Board{}, kind(vm.AttentionDecision), true},
		{"a chat that says nothing waits", vm.Board{NowLine: vm.NowLine{ChatPrompt: "Nothing."}}, kind(vm.AttentionChat), false},
		{"a chat with a question", vm.Board{NowLine: vm.NowLine{ChatPrompt: "Which port?", FromYou: "nothing"}}, kind(vm.AttentionChat), true},
		{"a chat without words of its own", vm.Board{NowLine: vm.NowLine{FromYou: "nothing"}}, kind(vm.AttentionChat), false},
		{"an owner step", vm.Board{NowLine: vm.NowLine{FromYou: "accept the plan"}}, kind(vm.AttentionOwner), true},
		{"an owner step that is over", vm.Board{NowLine: vm.NowLine{FromYou: " nothing "}}, kind(vm.AttentionOwner), false},
		{"an owner step without words", vm.Board{}, kind(vm.AttentionOwner), false},
		{"words of what it waits for", vm.Board{Waiting: &vm.Waiting{Label: "your answer"}}, kind(vm.AttentionOwner), true},
		{"an empty inbox", vm.Board{Inbox: vm.Inbox{Next: "nothing"}}, kind(vm.AttentionInbox), false},
		{"an inbox line", vm.Board{Inbox: vm.Inbox{Next: "nothing", Lines: []string{"order-1 waits for your merge"}}}, kind(vm.AttentionInbox), true},
	}
	frames := make([]map[string]any, len(cases))
	for i, c := range cases {
		f := FromBoard(c.board)
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &frames[i]); err != nil {
			t.Fatal(err)
		}
		frames[i]["console"] = map[string]any{}
		if a := c.console.Attention; a != nil {
			frames[i]["console"] = map[string]any{"attention": map[string]any{"kind": a.Kind}}
		}
	}
	input, err := json.Marshal(frames)
	if err != nil {
		t.Fatal(err)
	}
	const script = `
const fs = require("node:fs"), page = fs.readFileSync("page/app.js", "utf8");
const source = page.slice(page.indexOf("function withoutEmptyAttention"), page.indexOf("function setupShown"));
const shown = new Function("attentionModule", source.slice(0, source.lastIndexOf("}") + 1) + "\nreturn withoutEmptyAttention;")(null);
console.log(JSON.stringify(JSON.parse(fs.readFileSync(0, "utf8")).map(f => !!shown(f).console.attention)));`
	cmd := nodeCommand(t, node, "-e", script)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var page []bool
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(out))), &page); err != nil || len(page) != len(cases) {
		t.Fatalf("the page answered %s: %v", out, err)
	}
	for i, c := range cases {
		if got := vm.OwnerAttention(c.board, c.console) != nil; got != c.waits || page[i] != c.waits {
			t.Errorf("%s: the terminal says %v, the page %v, want %v", c.name, got, page[i], c.waits)
		}
	}
}
