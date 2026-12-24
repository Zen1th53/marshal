package script

import "strings"

type jsxMode uint8

const (
	jsxText jsxMode = iota
	jsxTag
	jsxCode
)

// A frame represents JSX entered from JavaScript code. A JSX expression
// container can return to a tag or to child text. JSX entered inside that
// container gets its own frame.
type jsxFrame struct {
	mode, resume jsxMode
	braceDepth   int
	tags         []string
	tag          string
	closing      bool
	typeDepth    int
}

func jsxNameEnd(s string, i int) int {
	for i < len(s) && (isIdentByte(s[i]) || s[i] == '.' || s[i] == ':' || s[i] == '-') {
		i++
	}
	return i
}

func jsxStarts(s string, i int) bool {
	start := skipSpace(s, i+1)
	if start >= len(s) {
		return false
	}
	if s[start] == '>' {
		return true
	}
	if !isIdentByte(s[start]) || s[start] >= '0' && s[start] <= '9' {
		return false
	}
	end := jsxNameEnd(s, start)
	next := skipSpace(s, end)
	if next == len(s) || s[next] == ',' || s[next] == '=' {
		return false
	}
	// TSX generic arrow functions use a trailing comma, a constraint,
	// or a default to distinguish the type parameters from JSX.
	if s[next] == '>' {
		// A generic function type inside a parenthesized type assertion
		// starts with a type parameter followed by a parameter annotation.
		before := previous(s, i)
		if before >= 0 && s[before] == '(' {
			prior := previous(s, before)
			args := skipSpace(s, next+1)
			if prior >= 0 && previousWord(s, prior) == "as" && args < len(s) && s[args] == '(' {
				arg := skipSpace(s, args+1)
				colon := skipSpace(s, wordEnd(s, arg))
				if colon < len(s) && colon > arg && s[colon] == ':' {
					return false
				}
			}
		}
	}
	if strings.HasPrefix(s[next:], "extends") && wordEnd(s, next)-next == len("extends") {
		after := skipSpace(s, next+len("extends"))
		if after < len(s) && (isIdentByte(s[after]) || s[after] == '{') {
			return false
		}
	}
	return true
}

func (f *jsxFrame) mask(b []byte, i, depth int) (next int, done, ok bool) {
	if f.mode == jsxText {
		switch b[i] {
		case '<':
			start := i + 1
			f.closing = start < len(b) && b[start] == '/'
			if f.closing {
				start++
			}
			for start < len(b) && space(b[start]) {
				start++
			}
			end := start
			for end < len(b) && (isIdentByte(b[end]) || b[end] == '.' || b[end] == ':' || b[end] == '-') {
				end++
			}
			if end == len(b) || end == start && b[end] != '>' {
				blank(b, i, len(b))
				return len(b), false, false
			}
			f.tag = string(b[start:end])
			f.mode, f.typeDepth = jsxTag, 0
			blank(b, i, end)
			return end, false, true
		case '{':
			f.enterCode(depth)
			return i + 1, false, true
		default:
			end := i + 1
			for end < len(b) && b[end] != '<' && b[end] != '{' {
				end++
			}
			blank(b, i, end)
			return end, false, true
		}
	}

	switch c := b[i]; {
	case c == '/' && i+1 < len(b) && b[i+1] == '/':
		end := i
		for end < len(b) && b[end] != '\n' {
			end++
		}
		blank(b, i, end)
		return end, false, true
	case c == '/' && i+1 < len(b) && b[i+1] == '*':
		end := i + 2
		for end+1 < len(b) && (b[end] != '*' || b[end+1] != '/') {
			end++
		}
		ok := end+1 < len(b)
		next := min(end+2, len(b))
		blank(b, i, next)
		return next, false, ok
	case c == '{':
		f.enterCode(depth)
		return i + 1, false, true
	case quote(c):
		end := i + 1
		for end < len(b) && b[end] != c {
			end++
		}
		blank(b, i, end+1)
		return end + 1, false, end < len(b)
	case c == '<':
		f.typeDepth++
	case c == '>' && f.typeDepth > 0:
		f.typeDepth--
	case c == '>':
		selfClosing := i > 0 && b[i-1] == '/'
		if selfClosing {
			blank(b, i-1, i)
		}
		blank(b, i, i+1)
		f.mode = jsxText
		if f.closing {
			last := len(f.tags) - 1
			if last < 0 || f.tags[last] != f.tag {
				blank(b, i+1, len(b))
				return len(b), false, false
			}
			f.tags = f.tags[:last]
		} else if !selfClosing {
			f.tags = append(f.tags, f.tag)
		}
		return i + 1, len(f.tags) == 0, true
	case c == '/' && i+1 < len(b) && b[i+1] == '>':
		// Keep the slash until the closing bracket can identify it.
		return i + 1, false, true
	}
	blank(b, i, i+1)
	return i + 1, false, true
}

func (f *jsxFrame) enterCode(depth int) {
	f.resume, f.mode, f.braceDepth = f.mode, jsxCode, depth
}
