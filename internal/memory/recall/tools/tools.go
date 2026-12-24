package tools

import (
	"context"
	"encoding/json"
	"strings"
)

const (
	recallTool   = "memory_recall"
	rememberTool = "memory_remember"
)

// Guide tells an engine when to use the two tools. An engine may show its model
// the descriptions of tools late or not at all, so this is said on its own too.
const Guide = "This project has a memory that outlasts conversations. " +
	"When the user asks you to remember something, or states a lasting decision, preference or rule, call memory_remember before you answer: " +
	"only the tool saves it, saying that you will remember it does not. The note then waits in Marshal until the user decides whether it is kept. " +
	"Before you answer a question about the project's past, and before you start on a task, call memory_recall."

// property is one argument of a tool.
type property struct {
	Type  string   `json:"type"`
	About string   `json:"description"`
	Enum  []string `json:"enum,omitempty"`
}

// The arguments of the two tools. A model mostly writes them in the order in which
// they stand here, and a window shows the title as soon as it is there, so the title
// comes first.
type (
	recallArguments struct {
		Question property `json:"question"`
	}
	rememberArguments struct {
		Title    property `json:"title"`
		Body     property `json:"body"`
		Kind     property `json:"kind"`
		Replaces property `json:"replaces"`
	}
)

func (s Server) list() []map[string]any {
	text := func(about string) property { return property{Type: "string", About: about} }
	kind := text("What sort of note this is.")
	kind.Enum = s.Kinds
	return []map[string]any{
		{
			"name":  recallTool,
			"title": Title(recallTool, nil),
			"description": "Call this before you answer a question about this project's past, about what was decided, agreed or preferred, and before you start on a task. " +
				"It finds what the project remembers from earlier conversations: decisions, facts, preferences and warnings that the user confirmed.",
			"inputSchema": schema(recallArguments{
				Question: text("The task or question, with the words that a fitting note would use."),
			}, "question"),
			"annotations": map[string]any{"title": Title(recallTool, nil), "readOnlyHint": true, "openWorldHint": false},
		},
		{
			"name":  rememberTool,
			"title": Title(rememberTool, nil),
			"description": "Call this whenever the user asks you to remember, note or keep something in mind, and whenever the user states a lasting decision, preference or rule, also in passing. " +
				"Do it before you answer: without this call nothing is saved, whatever you say. " +
				"It proposes a note for later conversations, and Marshal asks the user whether to keep it, so you need not ask first. " +
				"Propose what will still be true and useful later, and state the thing itself in full sentences.",
			"inputSchema": schema(rememberArguments{
				Title: text("One line that says what the note is about, at most 120 characters. The user reads it, so write it in the language of the user's message."),
				Body:  text("The note, at most 2000 characters, in the same language."),
				Kind:  kind,
				Replaces: text("Only when this note corrects or outdates one that is kept: the title of that one, exactly as memory_recall gives it. " +
					"When the user keeps this one, it takes the place of that one."),
			}, "title", "body", "kind"),
			"annotations": map[string]any{"title": Title(rememberTool, nil), "readOnlyHint": false, "destructiveHint": false,
				"idempotentHint": true, "openWorldHint": false},
		},
	}
}

func schema(properties any, required ...string) map[string]any {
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
	title := Title(asked.Name, asked.Arguments)
	if title == "" {
		return nil, &failure{invalidParams, "unknown tool " + asked.Name}
	}
	var with struct{ Question, Title, Body, Kind, Replaces string }
	if len(asked.Arguments) > 0 {
		if err := json.Unmarshal(asked.Arguments, &with); err != nil {
			return result(title, "The arguments cannot be read; each of them is a text.", true), nil
		}
	}
	if err := ctx.Err(); err != nil {
		return result(title, "The call was stopped.", true), nil
	}

	var text string
	var err error
	if asked.Name == rememberTool {
		text, err = s.Remember(with.Title, with.Body, with.Kind, with.Replaces)
	} else if strings.TrimSpace(with.Question) == "" {
		return result(title, "The question is empty.", true), nil
	} else {
		text, err = s.Recall(with.Question)
	}
	if err != nil {
		return result(title, err.Error(), true), nil
	}
	return result(title, text, false), nil
}

// titleKey is where a result carries the title of its call for a window. It is not
// in structuredContent, because an engine may give its model that instead of the text.
const titleKey = "marshal/title"

func result(title, text string, failed bool) map[string]any {
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": text}},
		"isError": failed,
		"_meta":   map[string]string{titleKey: title},
	}
}
