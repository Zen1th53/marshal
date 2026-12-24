package engines

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The tool servers reach the engine in the form of the protocol, and one that is
// not there leaves a sentence.
func TestToolServers(t *testing.T) {
	h, f := headWith(t, "claude", nil)
	here, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s, failed := h.Open(context.Background(), Order{Engine: "claude", Folder: t.TempDir(), Tools: []ToolServer{
		{Name: "memory", Command: here, Args: []string{"tools", "a b"}, Env: []string{"A=1", "B=x=y"}},
		{Name: "gone", Command: "/nowhere/server"},
		{Name: "architecture", Command: here},
	}})
	if failed != nil {
		t.Fatal(failed.Text)
	}
	got, _ := json.Marshal(f.opened["mcpServers"])
	path, _ := json.Marshal(here)
	want := `[{"args":["tools","a b"],"command":` + string(path) + `,"env":[{"name":"A","value":"1"},{"name":"B","value":"x=y"}],"name":"memory"},` +
		`{"args":[],"command":` + string(path) + `,"env":[],"name":"architecture"}]`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if notes := h.Notes(s); !slices.Equal(notes, []string{"The tools of gone are not available."}) {
		t.Errorf("notes %q", notes)
	}

	h, f = headWith(t, "claude", nil)
	s = start(t, h, "claude")
	if got, _ := json.Marshal(f.opened["mcpServers"]); string(got) != "[]" || len(h.Notes(s)) != 0 {
		t.Errorf("without servers: %s, %q", got, h.Notes(s))
	}
}

// A command as root is refused at once, and nobody is asked.
func TestNoRoot(t *testing.T) {
	var got []object
	reason, words := "end_turn", true
	play := func(f *fake, _ <-chan struct{}) object {
		got = nil
		calls := []object{
			{"toolCallId": "c1", "kind": "execute", "title": "Install", "rawInput": object{"command": "/bin/zsh -lc 'cd x && sudo make install'"}},
			{"toolCallId": "c2", "kind": "execute", "title": "su -c ls"}, // only described
		}
		if !words {
			calls = calls[:1]
		}
		for _, call := range calls {
			got = append(got, f.ask("session/request_permission", object{"toolCall": call, "options": []object{
				{"optionId": "yes", "name": "Yes", "kind": "allow_once"}, {"optionId": "never", "name": "Never", "kind": "reject_always"}, {"optionId": "no", "name": "No", "kind": "reject_once"}}}))
		}
		if words {
			f.text("agent_message_chunk", "m1", "Then without it.")
		}
		return object{"stopReason": reason}
	}
	h, _ := headWith(t, "codex", play)
	s := start(t, h, "codex")
	nobody := func(q Question) string { t.Errorf("the user was asked: %s", q.Text); return "No" }
	const refused = "Refused: Marshal does not run commands as root."
	first := []string{"activity started Run /bin/zsh -lc 'cd x && sudo make install'", "activity failed Run /bin/zsh -lc 'cd x && sudo make install'",
		"activity started " + refused, "activity failed " + refused}
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Install."}), nobody), slices.Concat(first,
		[]string{"activity started su -c ls", "activity failed su -c ls", "activity started " + refused, "activity failed " + refused,
			"text Then without it.", "finished Codex Opus 0 0"})...)
	for _, answer := range got {
		if o := answer["outcome"].(object); o["outcome"] != "selected" || o["optionId"] != "no" {
			t.Errorf("the engine got %v", o)
		}
	}

	// An engine that ends its turn at a no: it was not the user's.
	reason, words = "cancelled", false
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Install."}), nobody), slices.Concat(first,
		[]string{"failed false Marshal does not run commands as root, and Codex stopped there. What should it do instead?"})...)
}
