package tools

import (
	"context"
	"encoding/json"
	"strings"
)

func (s Server) list() []map[string]any {
	text := func(about string) map[string]any {
		return map[string]any{"type": "string", "description": about}
	}
	kind := text("What sort of note this is.")
	kind["enum"] = s.Kinds
	return []map[string]any{
		{
			"name": "memory_recall",
			"description": "Finds what this project remembers from earlier conversations: decisions, facts, preferences and warnings that the user confirmed. " +
				"Use it before you start on a task.",
			"inputSchema": schema(map[string]any{
				"question": text("The task or question, with the words that a fitting note would use."),
			}, "question"),
			"annotations": map[string]any{"readOnlyHint": true},
		},
		{
			"name": "memory_remember",
			"description": "Proposes a note for later conversations. It is only a proposal: the user keeps or drops it. " +
				"Propose what will still be true and useful later, and state the thing itself in full sentences.",
			"inputSchema": schema(map[string]any{
				"title": text("One line that says what the note is about, at most 120 characters."),
				"body":  text("The note, at most 2000 characters."),
				"kind":  kind,
			}, "title", "body", "kind"),
			"annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false},
		},
	}
}

func schema(properties map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "object", "properties": properties, "required": required}
}

// call runs one tool. What went wrong in a tool is a result that the engine can
// read, not an error of the protocol.
func (s Server) call(ctx context.Context, params json.RawMessage) (any, *failure) {
	var asked struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &asked); err != nil {
		return nil, &failure{invalidParams, "the call cannot be read"}
	}
	if asked.Name != "memory_recall" && asked.Name != "memory_remember" {
		return nil, &failure{invalidParams, "unknown tool " + asked.Name}
	}
	var with struct{ Question, Title, Body, Kind string }
	if len(asked.Arguments) > 0 {
		if err := json.Unmarshal(asked.Arguments, &with); err != nil {
			return result("The arguments cannot be read; each of them is a text.", true), nil
		}
	}
	if err := ctx.Err(); err != nil {
		return result("The call was stopped.", true), nil
	}

	var text string
	var err error
	if asked.Name == "memory_remember" {
		text, err = s.Remember(with.Title, with.Body, with.Kind)
	} else if strings.TrimSpace(with.Question) == "" {
		return result("The question is empty.", true), nil
	} else {
		text, err = s.Recall(with.Question)
	}
	if err != nil {
		return result(err.Error(), true), nil
	}
	return result(text, false), nil
}

func result(text string, failed bool) map[string]any {
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": text}},
		"isError": failed,
	}
}
