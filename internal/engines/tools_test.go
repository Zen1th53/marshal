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
	s, failed := h.OpenTelling(context.Background(), Order{Engine: "claude", Folder: t.TempDir(), Tools: []ToolServer{
		{Name: "memory", Command: here, Args: []string{"tools", "a b"}, Env: []string{"A=1", "B=x=y"}},
		{Name: "gone", Command: "/nowhere/server"},
		{Name: "architecture", Command: here},
	}}, nil)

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
