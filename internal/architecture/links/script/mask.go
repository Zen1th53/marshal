package script

import "strings"

const maskFill = ' '

func blank(b []byte, from, to int) {
	for i := from; i < to && i < len(b); i++ {
		if b[i] != '\n' {
			b[i] = maskFill
		}
	}
}

// maskCode blanks the comments and the contents of strings, templates and regular
// expressions, and keeps every offset and line break. ok is false when one of them
// never ends.
func maskCode(src string, jsx bool) (string, bool) {
	ok := true
	b := []byte(src)
	n := len(b)
	// templates holds, for each open template expression, the brace depth
	// at which its closing brace returns to the template text.
	var templates []int
	var elements []jsxFrame
	depth := 0
	prev := byte(0) // last significant code byte
	word := ""      // last identifier or keyword
	wordStart := 0
	i := 0
	scanTemplate := func(start int) int {
		// start is just after the opening backtick or the closing brace of
		// an expression; returns the index after the closing backtick, or
		// the index just after "${" with templates pushed.
		j := start
		for j < n {
			switch {
			case b[j] == '\\':
				j += 2
				continue
			case b[j] == '`':
				blank(b, start, min(j, n))
				return j + 1
			case b[j] == '$' && j+1 < n && b[j+1] == '{':
				blank(b, start, j)
				templates = append(templates, depth)
				depth++
				return j + 2
			}
			j++
		}
		blank(b, start, n)
		ok = false
		return n
	}
	for i < n {
		if top := len(elements) - 1; top >= 0 && elements[top].mode != jsxCode {
			frame := &elements[top]
			next, done, good := frame.mask(b, i, depth)
			i = next
			if done {
				elements = elements[:top]
				prev, word = ')', ""
			} else if frame.mode == jsxCode {
				depth++
				prev, word = '{', ""
			}
			ok = ok && good
			continue
		}
		c := b[i]
		switch {
		case jsx && c == '<' && prev != '!' && regexAllowed(prev, word) && jsxStarts(src, i):
			elements = append(elements, jsxFrame{mode: jsxText})
			continue
		case c == '/' && i+1 < n && b[i+1] == '/':
			j := i
			for j < n && b[j] != '\n' {
				j++
			}
			blank(b, i, j)
			i = j
			continue
		case c == '/' && i+1 < n && b[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			j := n
			if end >= 0 {
				j = i + 2 + end + 2
			} else {
				ok = false
			}
			blank(b, i, j)
			i = j
			continue
		case c == '\'' || c == '"':
			j := i + 1
			for j < n && b[j] != c && b[j] != '\n' {
				if b[j] == '\\' {
					j++
					if j+1 < n && b[j] == '\r' && b[j+1] == '\n' {
						j++
					}
				}
				j++
			}
			if j > n {
				j = n
			}
			blank(b, i+1, j)
			i = j + 1
			prev, word = c, ""
			continue
		case c == '`':
			i = scanTemplate(i + 1)
			prev, word = '`', ""
			continue
		case c == '/' && regexAllowed(prev, word):
			j, class := i+1, false
			for j < n && b[j] != '\n' {
				if b[j] == '\\' {
					j += 2
					continue
				}
				if b[j] == '[' {
					class = true
				} else if b[j] == ']' {
					class = false
				} else if b[j] == '/' && !class {
					break
				}
				j++
			}
			if j > n {
				j = n
			}
			blank(b, i+1, j)
			i = j + 1
			prev, word = '/', ""
			continue
		case c == '{':
			depth++
		case c == '}':
			depth--
			if top := len(elements) - 1; top >= 0 && elements[top].braceDepth == depth {
				elements[top].mode = elements[top].resume
				i++
				continue
			}
			if k := len(templates); k > 0 && templates[k-1] == depth {
				templates = templates[:k-1]
				i = scanTemplate(i + 1)
				prev, word = '`', ""
				continue
			}
		}
		switch {
		case isIdentByte(c):
			if !isIdentByte(prev) || i == 0 || !isIdentByte(b[i-1]) {
				wordStart = i
			}
			word = src[wordStart : i+1]
			prev = c
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
		default:
			prev, word = c, ""
		}
		i++
	}
	return string(b), ok && len(templates) == 0 && len(elements) == 0
}

func isIdentByte(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// regexAllowed reports whether a "/" after prev (and the word ending there)
// starts a regular expression literal rather than a division.
func regexAllowed(prev byte, word string) bool {
	if word != "" && isIdentByte(prev) {
		switch word {
		case "return", "typeof", "instanceof", "in", "of", "new", "delete", "void", "throw", "case", "do", "else", "yield", "await":
			return true
		}
		return false
	}
	return prev == 0 || strings.IndexByte("(,=:[!&|?{};+-*%<>~^", prev) >= 0
}

// maskScripts leaves only the text inside the <script> elements of a component.
func maskScripts(src string) (string, []site, bool) {
	ok := true
	b := []byte(src)
	blankAll := func(from, to int) { blank(b, from, to) }
	// Only ASCII letters are lowered, so every offset found in lower is the
	// same offset in src: strings.ToLower can change a character's length.
	lower := asciiLower(src)
	var sources []site
	pos := 0
	for {
		open := strings.Index(lower[pos:], "<script")
		if open < 0 {
			blankAll(pos, len(b))
			break
		}
		open += pos
		if start := strings.Index(lower[pos:open], "<!--"); start >= 0 {
			start += pos + 4
			end := strings.Index(lower[start:], "-->")
			if end < 0 {
				blankAll(pos, len(b))
				break
			}
			blankAll(pos, start+end+3)
			pos = start + end + 3
			continue
		}
		if next := open + len("<script"); next < len(src) && !space(src[next]) && src[next] != '>' {
			blankAll(pos, next)
			pos = next
			continue
		}
		tagEnd := strings.IndexByte(lower[open:], '>')
		if tagEnd < 0 {
			blankAll(pos, len(b))
			break
		}
		bodyStart := open + tagEnd + 1
		if match := scriptSource.FindStringSubmatch(src[open:bodyStart]); match != nil {
			for _, spec := range match[1:] {
				if spec != "" {
					sources = append(sources, site{line: 1 + strings.Count(src[:open], "\n"), spec: spec})
				}
			}
		}
		blankAll(pos, bodyStart)
		if strings.HasSuffix(src[open:bodyStart], "/>") {
			pos = bodyStart
			continue
		}
		closeAt := strings.Index(lower[bodyStart:], "</script")
		bodyEnd := len(b)
		if closeAt >= 0 {
			bodyEnd = bodyStart + closeAt
		}
		masked, scriptOK := maskCode(src[bodyStart:bodyEnd], false)
		copy(b[bodyStart:bodyEnd], masked)
		ok = ok && scriptOK
		pos = bodyEnd
		if closeAt < 0 {
			break
		}
	}
	return string(b), sources, ok
}

// asciiLower lowers ASCII letters only and keeps every byte where it was.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
