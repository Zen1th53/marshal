package script

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// site is one place where a file names another one.
type site struct {
	line     int
	spec     string // what it names, or how it begins when it is computed
	name     string // the first thing it takes from there, or ""
	computed bool
	require  bool
}

// sites reads what a file names. masked has the offsets of text.
func sites(file, text, masked string) []site {
	var out []site
	declarations := strings.HasSuffix(file, ".d.ts") || strings.HasSuffix(file, ".d.mts") || strings.HasSuffix(file, ".d.cts")
	var ends []int
	at, line := 0, 1
	lineAt := func(offset int) int {
		line += strings.Count(text[at:offset], "\n")
		at = offset
		return line
	}
	for i := 0; i < len(masked); {
		if !isIdentByte(masked[i]) {
			i++
			continue
		}
		start := i
		i = wordEnd(masked, i)
		word := masked[start:i]
		if word != "import" && word != "export" && word != "require" {
			continue
		}
		prev := previous(masked, start)
		if prev >= 0 && masked[prev] == '.' {
			continue
		}
		next := skipSpace(masked, i)
		if word != "require" && !(word == "import" && next < len(masked) && masked[next] == '(') {
			from := staticSpecifier(masked, word, next)
			if from < 0 {
				continue
			}
			if spec, end, ok := readString(text, from); ok {
				out = append(out, site{line: lineAt(start), spec: spec, name: firstName(masked[i:from])})
				i = end
			}
			continue
		}
		if word == "require" && next < len(masked) && masked[next] == '.' { // require.resolve
			member := skipSpace(masked, next+1)
			end := wordEnd(masked, member)
			if masked[member:end] != "resolve" {
				continue
			}
			next = skipSpace(masked, end)
		}
		if next >= len(masked) || masked[next] != '(' || prev >= 0 && previousWord(masked, prev) == "function" {
			continue
		}
		if ends == nil {
			ends = parentheses(masked)
		}
		close := ends[next]
		if close == 0 {
			close = len(masked)
		}
		arg := min(skipSpace(masked, next+1), close)
		if methodDeclaration(masked, prev, arg, close, declarations && word == "require") {
			continue
		}
		if arg < close && stringStart(masked[arg]) {
			spec, end, ok := readString(text, arg)
			if after := skipSpace(masked, end); ok && (after == close || after < close && masked[after] == ',') {
				out = append(out, site{line: lineAt(start), spec: spec, require: word == "require"})
				i = end
				continue
			}
		}
		if arg < close {
			if spec, ok := localConstant(text, masked, start, arg, close); ok {
				out = append(out, site{line: lineAt(start), spec: spec, require: word == "require"})
				continue
			}
			said := strings.Join(strings.Fields(text[arg:min(close, arg+60)]), " ")
			out = append(out, site{line: lineAt(start), spec: strings.ToValidUTF8(said, ""), computed: true})
		}
	}
	return out
}

// firstName is the first name that a clause such as "a, { b as c } from" lists.
func firstName(clause string) string {
	for i := 0; i < len(clause); {
		if !isIdentByte(clause[i]) {
			i++
			continue
		}
		start := i
		i = wordEnd(clause, i)
		switch word := clause[start:i]; word {
		case "type", "from", "as", "default":
		default:
			if before := previous(clause, start); before < 0 || previousWord(clause, before) != "as" {
				return word
			}
		}
	}
	return ""
}

func space(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v'
}

func skipSpace(s string, i int) int {
	for i < len(s) && space(s[i]) {
		i++
	}
	return i
}

func previous(s string, i int) int {
	for i--; i >= 0 && space(s[i]); i-- {
	}
	return i
}

func wordEnd(s string, i int) int {
	for i < len(s) && isIdentByte(s[i]) {
		i++
	}
	return i
}

func quote(c byte) bool       { return c == '\'' || c == '"' }
func stringStart(c byte) bool { return quote(c) || c == '`' }

func previousWord(s string, end int) string {
	start := end + 1
	for start > 0 && isIdentByte(s[start-1]) {
		start--
	}
	return s[start : end+1]
}

func staticSpecifier(s, name string, start int) int {
	if start == len(s) {
		return -1
	}
	if name == "import" && quote(s[start]) {
		return start
	}
	if name == "export" && s[start] != '{' && s[start] != '*' && s[start:wordEnd(s, start)] != "type" {
		return -1
	}
	depth := 0
	for i := start; i < len(s); {
		switch c := s[i]; {
		case space(c) || c == ',' || c == '*':
			i++
		case c == '{' && depth == 0:
			depth++
			i++
		case c == '}' && depth == 1:
			depth--
			i++
		case quote(c) && depth == 1:
			i++
			for i < len(s) && s[i] != c && s[i] != '\n' {
				i++
			}
			if i < len(s) {
				i++
			}
		case isIdentByte(c):
			end := wordEnd(s, i)
			token := s[i:end]
			if depth == 0 {
				if token == "import" || token == "export" {
					return -1
				}
				if token == "from" {
					next := skipSpace(s, end)
					if next < len(s) && quote(s[next]) {
						return next
					}
				}
			}
			i = end
		default:
			return -1
		}
	}
	return -1
}

func parentheses(masked string) []int {
	ends := make([]int, len(masked))
	var opens []int
	for i := range len(masked) {
		switch masked[i] {
		case '(':
			opens = append(opens, i)
		case ')':
			if n := len(opens); n > 0 {
				ends[opens[n-1]] = i
				opens = opens[:n-1]
			}
		}
	}
	return ends
}

func methodDeclaration(s string, prev, arg, close int, declarationFile bool) bool {
	if prev < 0 || close == len(s) {
		return false
	}
	next := skipSpace(s, close+1)
	member := strings.IndexByte("{},;", s[prev]) >= 0
	if member && next < len(s) && s[next] == '{' {
		return true
	}
	if declarationFile && member && next < len(s) && (s[next] == ':' || s[next] == ';') {
		return true
	}
	// A colon immediately after the parameter identifier belongs to a
	// TypeScript parameter annotation. A colon after the call may be a ternary.
	paramEnd := skipSpace(s, wordEnd(s, arg))
	return paramEnd < close && s[paramEnd] == ':'
}

// readString decodes JavaScript string escapes without evaluating the
// expression. Templates with interpolations and unsupported escape forms
// are reported as computed or otherwise undecidable by the caller.
func readString(s string, start int) (string, int, bool) {
	mark := s[start]
	var value strings.Builder
	chunk := start + 1
	for i := chunk; i < len(s); i++ {
		switch {
		case s[i] == mark:
			if chunk == start+1 {
				return strings.Clone(s[chunk:i]), i + 1, true
			}
			value.WriteString(s[chunk:i])
			return value.String(), i + 1, true
		case mark == '`' && strings.HasPrefix(s[i:], "${"):
			return "", i + 2, false
		case (s[i] == '\n' || s[i] == '\r') && mark != '`':
			return "", i, false
		case s[i] == '\\':
			value.WriteString(s[chunk:i])
			r, end, ok := escape(s, i+1)
			if !ok {
				return "", end, false
			}
			if r >= 0 {
				value.WriteRune(r)
			}
			i, chunk = end-1, end
		}
	}
	return "", len(s), false
}

// escape returns -1 for a physical line continuation.
func escape(s string, i int) (rune, int, bool) {
	if i == len(s) {
		return 0, i, false
	}
	switch s[i] {
	case '\r':
		i++
		if i < len(s) && s[i] == '\n' {
			i++
		}
		return -1, i, true
	case '\n':
		return -1, i + 1, true
	case 'n', 'r', 't', 'v', 'b', 'f':
		escaped := strings.IndexByte("nrtvbf", s[i])
		return rune("\n\r\t\v\b\f"[escaped]), i + 1, true
	case 'x', 'u':
		r, end, ok := hexEscape(s, i)
		if utf16.IsSurrogate(r) {
			if !strings.HasPrefix(s[end:], "\\u") {
				return 0, end, false
			}
			low, finish, pairOK := hexEscape(s, end+1)
			r, end, ok = utf16.DecodeRune(r, low), finish, ok && pairOK
			ok = ok && r != utf8.RuneError
		}
		return r, end, ok
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return 0, i + 1, false
	default:
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '\u2028' || r == '\u2029' {
			r = -1
		}
		return r, i + size, true
	}
}

func hexEscape(s string, i int) (rune, int, bool) {
	width := 4
	if s[i] == 'x' {
		width = 2
	}
	hex := i + 1
	end := hex + width
	finish := end
	if s[i] == 'u' && hex < len(s) && s[hex] == '{' {
		hex++
		digits := 0
		for end = hex; end < len(s) && s[end] != '}' && digits < 7; end++ {
			digits++
		}
		finish = end + 1
		if end == len(s) || s[end] != '}' {
			return 0, min(finish, len(s)), false
		}
	}
	if end > len(s) {
		return 0, len(s), false
	}
	n, err := strconv.ParseUint(s[hex:end], 16, 32)
	if err != nil || n > utf8.MaxRune {
		return 0, finish, false
	}
	return rune(n), finish, true
}

var assignment = regexp.MustCompile(`^(?:const\s+(?:[\w$]+|\{[\w$:,\s]+\})\s*=\s*)?(?:await)?$`)
var declaration = regexp.MustCompile(`^\s*const\s+([\w$]+)\s*=`)

// localConstant accepts an adjacent const declaration made of string literals.
// Stay in the same statement list without crossing a scope or a parameter list.
func localConstant(text, masked string, start, arg, close int) (string, bool) {
	end := wordEnd(masked, arg)
	if end == arg || skipSpace(masked, end) != close {
		return "", false
	}
	line := strings.LastIndexByte(masked[:start], '\n') + 1
	prefix := strings.TrimSpace(masked[line:start])
	if line == 0 || !assignment.MatchString(prefix) {
		return "", false
	}
	prev := strings.LastIndexByte(masked[:line-1], '\n') + 1
	decl := masked[prev:line]
	match := declaration.FindStringSubmatchIndex(decl)
	if match == nil || decl[match[2]:match[3]] != masked[arg:end] {
		return "", false
	}
	i := match[1] - 1
	var value strings.Builder
	for {
		i = skipSpace(decl, i+1)
		if i >= len(decl) || !stringStart(decl[i]) {
			return "", false
		}
		part, next, ok := readString(text[prev:line], i)
		if !ok {
			return "", false
		}
		value.WriteString(part)
		i = skipSpace(decl, next)
		if i == len(decl) || decl[i] == ';' && skipSpace(decl, i+1) == len(decl) {
			return value.String(), true
		}
		if decl[i] != '+' {
			return "", false
		}
	}
}
