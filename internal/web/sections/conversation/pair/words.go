package pair

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed *.js *.css
var files embed.FS

// Files are the page files of this node.
func Files() fs.FS { return files }

// Voice is one model that answers in a conversation.
type Voice struct{ Engine, Model, Effort string } // their IDs

// Who says which of the two models a message goes to.
type Who string

// The choices. An empty Who means that only one model is chosen.
const (
	Both       Who = "both"
	OnlyLead   Who = "lead"
	OnlySecond Who = "second"
)

// Of reads the choice that a press sent.
func Of(value string) (Who, bool) {
	who := Who(value)
	return who, who == Both || who == OnlyLead || who == OnlySecond
}

var engines = map[string]string{"claude": "Claude", "codex": "Codex", "agy": "Antigravity", "antigravity": "Antigravity", "opencode": "OpenCode"}

// Name is what tells a model from the other one: its engine, or the name of the model
// when both are of one engine.
func Name(engine, model string, one bool) string {
	if one && model != "" {
		return model
	}
	if name := engines[engine]; name != "" {
		return name
	}
	if engine == "" {
		return "The engine"
	}
	return strings.ToUpper(engine[:1]) + engine[1:]
}

// NotSure is what the user reads before a model of an engine is added as the second, where
// nobody has said that the engine surely changes nothing.
func NotSure(engine string) string {
	return engine + " is told only to advise here, and Marshal refuses every change it asks for. It is not certain that it changes nothing without asking."
}

// Order is the message that passes a reply of the second on to the lead.
func Order(name, reply string) string {
	return "Act on this reply of " + name + ":\n\n" + reply
}

// Silent says which of the two fell silent, and what the other one does.
func Silent(name, other string, runs, answered bool) string {
	switch {
	case runs:
		return name + " fell silent; " + other + " goes on."
	case answered:
		return name + " fell silent; " + other + " answered."
	}
	return name + " fell silent."
}
