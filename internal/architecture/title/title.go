package title

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// longest is how many characters a line of a window gets.
const longest = 120

// Of says what a call of a tool does, for the user to read; "" for a tool that is
// not of this branch. The arguments may be missing or not yet complete. The ids of
// parts and commits are left out: they say nothing to a user.
func Of(tool string, arguments []byte) string {
	var with struct{ Query, Path string }
	_ = json.Unmarshal(arguments, &with) // what can be read is enough
	switch tool {
	case "project_overview":
		return "Look over the project"
	case "find_symbol":
		return named("Find in the code", with.Query)
	case "references":
		return named("Find the uses in the code", with.Query)
	case "related_files":
		return named("Look for related files", with.Path)
	case "project_search":
		return named("Search the project", with.Query)
	case "code_context":
		return named("Read the code and its uses", with.Query)
	case "code_expand":
		return named("Read the code", with.Path)
	case "tree_find":
		return "Find the place in the tree"
	case "tree_card":
		return "Read the node card"
	case "tree_branch":
		return "Look through the branch"
	case "tree_grow":
		return "Find where to grow a branch"
	case "project_map":
		return named("Look at the map", with.Path)
	case "project_map_history":
		return "Look at the history of the map"
	case "project_map_check":
		return "Compare the code with the map"
	}
	return ""
}

func named(does, what string) string {
	if what = line(what); what == "" {
		return does
	}
	title := does + ": " + what
	if utf8.RuneCountInString(title) > longest {
		title = strings.TrimSpace(string([]rune(title)[:longest-1])) + "…"
	}
	return title
}

// line puts a text on one line, without signs that a window does not show or that
// turn the text around.
func line(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	return strings.Join(strings.Fields(text), " ")
}
