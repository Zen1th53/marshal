package tools

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// longestTitle is how many characters of a title a line of a window gets.
const longestTitle = 120

// Title says what a call of a tool does, for the user to read; "" for a tool that
// is not of this server. The arguments may be missing or not yet complete.
func Title(tool string, arguments []byte) string {
	var with struct{ Question, Query, Title, Body string }
	_ = json.Unmarshal(arguments, &with) // what can be read is enough
	switch tool {
	case recallTool:
		return named("Look in memory", question(with.Question, with.Query))
	case rememberTool:
		if line(with.Title) == "" {
			return named("Remember", with.Body)
		}
		return named("Remember", with.Title)
	}
	return ""
}

func named(does, what string) string {
	if what = line(what); what == "" {
		return does
	}
	title := does + ": " + what
	if utf8.RuneCountInString(title) > longestTitle {
		title = strings.TrimSpace(string([]rune(title)[:longestTitle-1])) + "…"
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
