package choices

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// testCommand is how the tests of a project are run; "" leaves it to Marshal.
var testCommand = own{
	first: write(""),
	fits: func(data []byte) bool {
		var s *string
		return json.Unmarshal(data, &s) == nil && s != nil && (*s == "" || goodCommand(*s))
	},
	draw: func(data []byte, o Offered) ([]Part, string, string) {
		chosen, offered := Text(data), slices.DeleteFunc(slices.Clone(o.commands), func(c string) bool { return !goodCommand(c) })
		if chosen != "" && !slices.Contains(offered, chosen) {
			offered = append([]string{chosen}, offered...)
		}
		options := []Option{{TestCommand, foundCommand, chosen == ""}}
		for _, c := range offered {
			options = append(options, Option{commandID(c), c, c == chosen})
		}
		words := chosen
		if words == "" {
			words = foundCommand
		}
		return []Part{{Options: options}}, words, o.commandsNote
	},
	// The history says that there was a command, not which: it may hold a secret.
	words: func(data []byte) string {
		if Text(data) == "" {
			return foundCommand
		}
		return "A command that was chosen"
	},
	pick: func(ctx context.Context, a Asked, option string) ([]byte, error) {
		if option == TestCommand {
			return write(""), nil
		}
		if a.Commands != nil {
			commands, err := a.Commands(ctx)
			if err != nil {
				return nil, refuse("The test commands of this project could not be listed just now.")
			}
			for _, c := range commands {
				if option == commandID(c) && goodCommand(c) {
					return write(c), nil
				}
			}
		}
		return nil, refuse(notNow)
	},
}

const foundCommand = "What Marshal finds"

func commandID(command string) string { return TestCommand + "/" + url.PathEscape(command) }

func goodCommand(s string) bool {
	return s != "" && clean(s) && utf8.RuneCountInString(s) <= 500 && s == strings.TrimSpace(s)
}

// Command turns the user's own test command into the value for Keep. An empty one
// leaves it to Marshal again.
func Command(command string) ([]byte, error) {
	command = strings.Trim(command, " ")
	if command != "" && !goodCommand(command) {
		return nil, refuse("A test command is one line of at most 500 characters.")
	}
	return write(command), nil
}
