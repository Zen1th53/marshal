package app

import (
	"encoding/json"
	"strings"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// namesOperatorFolder reports a request for the folder with the owner's
// credential, with which any program answers Marshal's questions as the owner.
// It reads words: a command that puts the name together while it runs, or a
// program that opens the file by itself, is not seen here. In the governed
// edition the operating system closes the folder.
func namesOperatorFolder(ask hostAskDetails, input json.RawMessage) bool {
	names := func(text string) bool {
		return strings.Contains(strings.ToLower(text), workerlaunch.OperatorFolder)
	}
	var value any
	read := json.Unmarshal(input, &value) == nil
	commands := ask.commands
	if ask.summed && read {
		commands = nil // it is part of the input, and may be a sentence
	}
	for _, command := range commands {
		// The shell takes these away.
		if names(strings.NewReplacer("\\\n", "", "\\", "", `"`, "", "'", "").Replace(command)) {
			return true
		}
	}
	for _, file := range ask.files {
		if names(file) {
			return true
		}
	}
	// What else an edit has is the text of the file.
	return read && !ask.edits && anyPathIn(value, names)
}

// anyPathIn asks about each value that can be a path as a whole, whatever the
// tool calls it.
func anyPathIn(value any, is func(string) bool) bool {
	switch value := value.(type) {
	case map[string]any:
		for _, inner := range value {
			if anyPathIn(inner, is) {
				return true
			}
		}
	case []any:
		for _, inner := range value {
			if anyPathIn(inner, is) {
				return true
			}
		}
	case string:
		text := strings.TrimSpace(value)
		whole := !strings.ContainsAny(text, " \t\r\n") || !strings.Contains(text, "\n") && (strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~/") || strings.HasPrefix(text, "file:"))
		return whole && is(text)
	}
	return false
}
