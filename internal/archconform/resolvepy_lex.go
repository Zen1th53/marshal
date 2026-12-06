package archconform

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	pyWord byte = iota + 128
	pyString
	pyNumber
	pyInterpolated
	pyStringEnd
)

const pyMaxNesting = 200 // CPython's lexical delimiter limit

type pyToken struct {
	start, end int
	line       int
	match      int // index of the closing token for an opening delimiter
	kind       byte
	nested     bool
}

func (t pyToken) text(src string) string { return src[t.start:t.end] }

type pyLexer struct {
	src    string
	at     int
	line   int
	tokens []pyToken
	stack  []int
}

// pyLex reads the tokens relevant to import extraction and checks lexical
// errors before issuing any sites. Delimiter pairs let callers skip an
// entire nested expression without scanning it again.
func pyLex(src string) ([]pyToken, string) {
	l := pyLexer{src: src, at: pySourceStart(src), line: 1}
	if strings.IndexByte(src, 0) >= 0 {
		return nil, "Python source contains a null byte"
	}
	if !utf8.ValidString(src) {
		return nil, "Python source is not UTF-8"
	}
	if problem := l.code(false, false); problem != "" {
		return nil, problem
	}
	return l.tokens, ""
}

func (l *pyLexer) token(kind byte, start, line int) int {
	i := len(l.tokens)
	l.tokens = append(l.tokens, pyToken{kind: kind, start: start, end: l.at, line: line, nested: len(l.stack) != 0})
	return i
}

func (l *pyLexer) newline() bool {
	if l.at >= len(l.src) || l.src[l.at] != '\n' && l.src[l.at] != '\r' {
		return false
	}
	if l.src[l.at] == '\r' && l.at+1 < len(l.src) && l.src[l.at+1] == '\n' {
		l.at++
	}
	l.at++
	l.line++
	return true
}

func (l *pyLexer) comment() {
	n := strings.IndexAny(l.src[l.at:], "\r\n")
	if n < 0 {
		l.at = len(l.src)
	} else {
		l.at += n
	}
}

func (l *pyLexer) code(field, rawFormat bool) string {
	base := len(l.stack)
	for l.at < len(l.src) {
		start, line := l.at, l.line
		c := l.src[l.at]
		switch {
		case l.newline():
			if !field && len(l.stack) == 0 {
				l.token('\n', start, line)
			}
		case c == ' ' || c == '\t' || c == '\f':
			l.at++
		case c == '#':
			l.comment()
		case c == '\\':
			l.at++
			if !l.newline() || l.at == len(l.src) {
				return "invalid Python line continuation"
			}
		case c == '(' || c == '[' || c == '{':
			if len(l.stack) >= pyMaxNesting {
				return "too many nested Python delimiters"
			}
			l.at++
			l.stack = append(l.stack, l.token(c, start, line))
		case c == ')' || c == ']' || c == '}':
			if field && len(l.stack) == base && c == '}' {
				return ""
			}
			if len(l.stack) == base {
				return "unmatched Python closing delimiter"
			}
			open := l.stack[len(l.stack)-1]
			left := l.tokens[open].kind
			if left == '(' && c != ')' || left == '[' && c != ']' || left == '{' && c != '}' {
				return "mismatched Python delimiters"
			}
			l.stack = l.stack[:len(l.stack)-1]
			l.at++
			close := l.token(c, start, line)
			l.tokens[open].match = close
		case field && len(l.stack) == base && c == ':':
			l.at++
			return l.format(rawFormat)
		case c == '\'' || c == '"':
			if why := l.quoted(start, line, ""); why != "" {
				return why
			}
		case pyDigit(c) || c == '.' && l.at+1 < len(l.src) && pyDigit(l.src[l.at+1]):
			end, valid := pyNumberEnd(l.src, l.at)
			if !valid {
				return "an invalid Python number literal"
			}
			l.at = end
			l.token(pyNumber, start, line)
		case pyNameByte(c):
			end := pyWordEnd(l.src, l.at)
			if end == l.at {
				return "invalid Python identifier"
			}
			l.at = end
			if l.at < len(l.src) && (l.src[l.at] == '\'' || l.src[l.at] == '"') && pyStringPrefix(l.src[start:l.at]) {
				if why := l.quoted(start, line, strings.ToLower(l.src[start:l.at])); why != "" {
					return why
				}
			} else {
				l.token(pyWord, start, line)
			}
		default:
			if !strings.ContainsRune(".,:;+*/%<>=!&|^~@-", rune(c)) {
				return "invalid character in Python source"
			}
			l.at++
			l.token(c, start, line)
		}
	}
	if field || len(l.stack) != base {
		return "unclosed Python delimiter"
	}
	return ""
}

func pyStringPrefix(s string) bool {
	if len(s) > 2 {
		return false
	}
	switch strings.ToLower(s) {
	case "r", "u", "b", "f", "t", "rb", "br", "rf", "fr", "rt", "tr":
		return true
	}
	return false
}

func (l *pyLexer) quoted(start, line int, prefix string) string {
	quote := l.src[l.at : l.at+1]
	if strings.HasPrefix(l.src[l.at:], strings.Repeat(quote, 3)) {
		quote = l.src[l.at : l.at+3]
	}
	l.at += len(quote)
	interpolated := strings.ContainsAny(prefix, "ft")
	raw := strings.Contains(prefix, "r")
	open := -1
	if interpolated {
		open = l.token(pyInterpolated, start, line)
	}
	for l.at < len(l.src) {
		c := l.src[l.at]
		switch {
		case strings.HasPrefix(l.src[l.at:], quote):
			end, endLine := l.at, l.line
			l.at += len(quote)
			if interpolated {
				close := l.token(pyStringEnd, end, endLine)
				l.tokens[open].match = close
			} else {
				l.token(pyString, start, line)
			}
			return ""
		case c == '\\':
			if why := l.stringEscape(interpolated, raw); why != "" {
				return why
			}
		case c == '\n' || c == '\r':
			if len(quote) == 1 {
				return "unclosed Python string literal"
			}
			l.newline()
		case interpolated && (c == '{' || c == '}'):
			if l.at+1 < len(l.src) && l.src[l.at+1] == c {
				l.at += 2
				continue
			}
			if c == '}' {
				return "unmatched Python format delimiter"
			}
			if why := l.field(raw); why != "" {
				return why
			}
		default:
			l.at++
		}
	}
	return "unclosed Python string literal"
}

// A Unicode name escape in interpolated text owns its braces. The
// same escape can appear in either the literal text or a format specifier.
func (l *pyLexer) stringEscape(interpolated, raw bool) string {
	l.at++ // backslash
	if l.newline() || l.at == len(l.src) {
		return ""
	}
	if interpolated && !raw && strings.HasPrefix(l.src[l.at:], "N{") {
		stop := strings.IndexAny(l.src[l.at+2:], "}\r\n")
		if stop >= 0 && l.src[l.at+2+stop] == '}' {
			l.at += stop + 3
			return ""
		}
		return "invalid Python Unicode name escape"
	}
	if !interpolated || l.src[l.at] != '{' && l.src[l.at] != '}' {
		l.at++
	}
	return ""
}

func (l *pyLexer) field(raw bool) string {
	if len(l.stack) >= pyMaxNesting {
		return "too many nested Python delimiters"
	}
	start, line := l.at, l.line
	l.at++
	open := l.token('{', start, line)
	l.stack = append(l.stack, open)
	if why := l.code(true, raw); why != "" {
		return why
	}
	start, line = l.at, l.line
	l.at++
	l.stack = l.stack[:len(l.stack)-1]
	close := l.token('}', start, line)
	l.tokens[open].match = close
	return ""
}

func (l *pyLexer) format(raw bool) string {
	for l.at < len(l.src) {
		switch l.src[l.at] {
		case '}':
			return ""
		case '\\':
			if why := l.stringEscape(true, raw); why != "" {
				return why
			}
		case '{':
			if why := l.field(raw); why != "" {
				return why
			}
		default:
			if !l.newline() {
				l.at++
			}
		}
	}
	return "unclosed Python format specifier"
}

func pyNameByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || pyDigit(c) || c >= utf8.RuneSelf
}

func pyWordEnd(src string, at int) int {
	start := at
	for at < len(src) && pyNameByte(src[at]) {
		c := src[at]
		if c < utf8.RuneSelf {
			at++
			continue
		}
		r, width := utf8.DecodeRuneInString(src[at:])
		if !unicode.In(r, unicode.L, unicode.Nl, unicode.Other_ID_Start) &&
			(at == start || !unicode.In(r, unicode.Mn, unicode.Mc, unicode.Nd, unicode.Pc, unicode.Other_ID_Continue)) {
			break
		}
		at += width
	}
	return at
}
