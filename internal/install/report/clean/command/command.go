package command

import (
	"regexp"
	"strings"
)

// The words of a curl command line before its user option. Outside quotes a
// command ends at ; | & or a line end without a backslash. A word that is
// neither an option nor an option's value has to look like an address, so that
// a sentence about curl is not taken for a command.
const (
	gap     = `(?:[ \t]|\\\r?\n)+`
	quoted  = `(?:\\"[^"\r\n]*?\\"|"(?:[^"\\]|\\[\s\S])*"|'[^']*')`
	unit    = `(?:` + quoted + `|[^\s;|&"'\\]|\\[^\r\n])`
	option  = `-` + unit + `*(?:` + gap + `(?:` + quoted + `|[^\s;|&"'\\-]|\\[^\r\n])` + unit + `*)?`
	address = `(?:localhost|(?:[^\s;|&"'\\./:$-][^\s;|&"'\\./:$]*)?(?:` + quoted + `|[./:$])` + unit + `*)`
	before  = `\bcurl(?:` + gap + `(?:` + option + `|` + address + `))*?` + gap
	// Flags without a value can stand before u in one word, as in -sSu.
	user = `(?:-[#0-9BGIJLMNORSZafgijklnpqsv]*u(?:` + gap + `)?|--user(?:` + gap + `|=))`
	pair = `(?:\\"[^"\r\n]*:[^"\r\n]*?\\"|"(?:[^"\\\r\n]|\\.)*:(?:[^"\\\r\n]|\\.)*"|'[^'\r\n]*:[^'\r\n]*'|[^\s:'";|&]*:(?:` + quoted + `|[^\s;|&])[^\s;|&]*)`
)

var userPair = regexp.MustCompile(`(` + before + user + `)` + pair)

// Text puts removed in the place of every "name:password" that a curl command
// in the text is given. Other uses of -u stay as they are.
func Text(text, removed string) string {
	if !strings.Contains(text, "curl") {
		return text
	}
	with := "${1}" + strings.ReplaceAll(removed, "$", "$$")
	for range 8 { // one command can have several
		masked := userPair.ReplaceAllString(text, with)
		if masked == text {
			return text
		}
		text = masked
	}
	if userPair.MatchString(text) {
		return removed
	}
	return text
}
