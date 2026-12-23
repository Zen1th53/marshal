package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// The process of Codex starts with its own model and takes the owner's a moment
// later, over the adapter and over Marshal's own connection. Nobody changed the
// model, so no line says so. A choice that does not take is told.
func TestReopenedConversationTellsNoModelChange(t *testing.T) {
	for name, offers := range map[string]bool{"it takes the choice": true, "it does not": false} {
		t.Run(name, func(t *testing.T) {
			b := newCodexBench(t, "settings", "settings")
			root := diffTestRepo(t)
			h := serveTestHost(t, root)
			c := b.chat(h, HostLaunch{ID: "own"})
			c.over("ACP 2.17.0")
			c.chooses(control.ChooseModel{Model: "gpt-5.5"})
			c.send("one", "question one")
			c.ends("one")
			h.end()

			h = serveTestHost(t, root)
			c = b.chat(h, HostLaunch{ID: "own"})
			c.over("ACP 2.17.0")
			if model := c.State().Facts.Model.Current; model != "gpt-5.5" {
				t.Fatalf("the reopened conversation has the model %q", model)
			}
			h.end()

			own := newOwnCodex(t, b)
			own.models = []chattransport.ModelOption{{ID: "synthetic-first"}}
			if offers {
				own.models = append(own.models, chattransport.ModelOption{ID: "gpt-5.5"})
			}
			t.Cleanup(SetACPAdapters(SwitchCodexOverACP(withoutNode{b}, nil)))
			h = serveTestHost(t, root)
			c = b.chat(h, HostLaunch{ID: "own"})
			c.over("direct")
			c.until("the reason", func() bool { return strings.Contains(c.transcriptText(), noNode) })
			want := 0
			if !offers {
				want = 1
				c.until("the other model", func() bool {
					return strings.Contains(c.transcriptText(), "The model changed: gpt-5.5 → synthetic-first")
				})
			}
			if text := c.transcriptText(); strings.Count(text, "The model changed") != want {
				t.Errorf("the owner reads %s", text)
			}
		})
	}
}

// A change of one file is named by the file: the fields that Marshal put beside
// it say the same again. Everything else is still named.
func TestCardOfOneChangedFile(t *testing.T) {
	change := func(path string) map[string]string { return map[string]string{"path": path, "diff": "-a\n+b"} }
	for name, c := range map[string]struct {
		input map[string]any
		want  string
	}{
		"one file":     {map[string]any{"file_path": "/p/a.go", "changes": []any{change("/p/a.go")}, "description": "update /p/a.go", "request": 1}, "/p/a.go"},
		"a reason":     {map[string]any{"file_path": "/p/a.go", "changes": []any{change("/p/a.go")}, "request": 1, "reason": "x"}, "/p/a.go (also: changes, reason, request)"},
		"another file": {map[string]any{"file_path": "/p/a.go", "changes": []any{change("/p/b.go")}}, "/p/a.go (also: changes)"},
		"two files":    {map[string]any{"file_path": "/p/a.go", "changes": []any{change("/p/a.go"), change("/p/b.go")}}, "/p/a.go (also: changes)"},
	} {
		raw, err := json.Marshal(c.input)
		if err != nil {
			t.Fatal(err)
		}
		if got := describeToolInput(raw); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
