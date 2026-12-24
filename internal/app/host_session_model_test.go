package app

import (
	"encoding/json"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// A change of one file is named by the file: the fields that Marshal put beside
// it say the same again. Everything else is still named.
func TestCardOfOneChangedFile(t *testing.T) {
	change := func(path string) map[string]string { return map[string]string{"path": path, "diff": "-a\n+b"} }
	for name, c := range map[string]struct {
		input map[string]any
		want  string
	}{
		"one file":     {map[string]any{"file_path": "/p/a.go", "changes": []any{change("/p/a.go")}, "description": "update /p/a.go", "request": 1}, "/p/a.go"},
		"a reason":     {map[string]any{"file_path": "/p/a.go", "changes": []any{change("/p/a.go")}, "request": 1, "reason": "x"}, "/p/a.go (also: reason)"},
		"an edit":      {map[string]any{"file_path": "a.go", "old_string": "a", "new_string": "b", "replace_all": false, "changes": []any{change("/p/a.go")}}, "a.go"},
		"everywhere":   {map[string]any{"file_path": "/p/a.go", "old_string": "a", "new_string": "b", "replace_all": true, "changes": []any{change("/p/a.go")}}, "/p/a.go (everywhere in the file)"},
		"a new text":   {map[string]any{"file_path": "/p/a.go", "content": "b", "changes": []any{change("/p/a.go")}}, "/p/a.go"},
		"no input":     {map[string]any{}, "this tool takes no input"},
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

// Claude names its model in full at the start of every turn, and the owner chose
// a shorter name. That is no change either.
func TestFullNameOfTheChosenModelIsNoChange(t *testing.T) {
	inner := make(chan chattransport.Observation, 8)
	d := newHostedDriver(eventsOnly{events: inner}, 1, hostedOptions{saved: []chattransport.Choice{{Option: chattransport.OptionModel, Value: "opus"}}})
	names := []string{"synthetic-opus-1", "synthetic-opus-1", "synthetic-other"}
	for i, name := range names {
		inner <- chattransport.Observation{Generation: 1, Event: &chattransport.Event{Kind: chattransport.EventSession, SessionID: "s", Model: name}}
		o := <-d.Events()
		if want := map[bool]string{true: "", false: name}[i == 0]; o.Event.Model != want || o.Event.SessionID != "s" {
			t.Errorf("event %d names %q", i, o.Event.Model)
		}
	}
	close(inner)
}

type eventsOnly struct {
	chattransport.SessionDriver
	events chan chattransport.Observation
}

func (d eventsOnly) Events() <-chan chattransport.Observation { return d.events }
