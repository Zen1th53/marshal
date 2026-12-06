package archconform

import "strings"

// pyGrammarProblem checks logical line indentation and obvious incomplete
// assignments. Expression grammar and compiler-only checks are outside the
// import scanner's scope.
func pyGrammarProblem(src string, tokens []pyToken) string {
	type indent struct{ width, alternate int }
	var storage [100]indent
	stack := storage[:1]
	wantIndent := false
	offset := pySourceStart(src)
	for start := 0; start < len(tokens); {
		end := pyLineEnd(tokens, start)
		if start < end {
			width, alternate := pyIndentation(src[offset:tokens[start].start])
			current := indent{width, alternate}
			top := stack[len(stack)-1]
			switch {
			case current.width > top.width:
				if !wantIndent || len(stack) == len(storage) {
					return "unexpected Python indentation"
				}
				if current.alternate <= top.alternate {
					return "inconsistent Python indentation"
				}
				stack = append(stack, current)
			case wantIndent:
				return "expected an indented Python suite"
			default:
				for stack[len(stack)-1].width > current.width {
					stack = stack[:len(stack)-1]
				}
				if current != stack[len(stack)-1] {
					return "inconsistent Python indentation"
				}
			}
			colon := pySuiteColon(src, tokens, start, end)
			wantIndent = colon == end-1
			for i := start; i < end; i = pyNext(tokens, i) {
				if tokens[i].kind == '=' && i+1 < end && tokens[i+1].kind == pyWord && tokens[i+1].text(src) == "if" {
					return "invalid Python assignment"
				}
			}
		}
		if end < len(tokens) {
			offset = tokens[end].end
		}
		start = end + 1
	}
	if wantIndent {
		return "expected an indented Python suite"
	}
	return ""
}

func pySourceStart(src string) int {
	if strings.HasPrefix(src, "\xef\xbb\xbf") {
		return 3
	}
	return 0
}

func pyNext(tokens []pyToken, at int) int {
	return max(at, tokens[at].match) + 1
}

func pyLineEnd(tokens []pyToken, start int) int {
	i := start
	for i < len(tokens) && tokens[i].kind != '\n' {
		i = pyNext(tokens, i)
	}
	return i
}

// Only whitespace before the first nonzero indentation on a leading explicit
// continuation sets the width. Tabs also need the one-column comparison used
// by Python to detect ambiguous mixing of tabs and spaces.
func pyIndentation(prefix string) (width, alternate int) {
	for i := 0; i < len(prefix); i++ {
		switch prefix[i] {
		case ' ':
			width++
			alternate++
		case '\t':
			width = (width/8 + 1) * 8
			alternate++
		case '\f':
			width, alternate = 0, 0
		case '\\':
			if width > 0 {
				return width, alternate
			}
		}
	}
	return width, alternate
}

// pySuiteColon finds the header's colon without treating a lambda's colon or
// an annotation on a variable named match or case as a suite boundary.
func pySuiteColon(src string, tokens []pyToken, start, end int) int {
	if start >= end || tokens[start].kind != pyWord {
		return -1
	}
	first := tokens[start].text(src)
	if first == "async" {
		start++
		if start == end || tokens[start].kind != pyWord {
			return -1
		}
		first = tokens[start].text(src)
	}
	switch first {
	case "case", "match":
		if start+1 == end || tokens[start+1].kind == ':' {
			return -1
		}
	case "if", "elif", "else", "for", "while", "try", "except", "finally", "with", "def", "class":
	default:
		return -1
	}
	lambdas := 0
	for i := start + 1; i < end; i = pyNext(tokens, i) {
		switch tokens[i].kind {
		case ';':
			return -1
		case pyWord:
			if tokens[i].text(src) == "lambda" {
				lambdas++
			}
		case ':':
			if i+1 < end && tokens[i+1].kind == '=' && tokens[i].end == tokens[i+1].start {
				continue // assignment expression
			}
			if lambdas == 0 {
				if first == "match" && i != end-1 {
					return -1
				}
				return i
			}
			lambdas--
		}
	}
	return -1
}
