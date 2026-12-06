package archconform

import (
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// The import readers run their patterns over a masked copy of the source:
// comments are blanked and the contents of string, template and regular
// expression literals are blanked, keeping every byte offset and line break.
// An import named only inside a comment or a string is then never matched,
// while the specifier of a real import is read back from the original text at
// the same offsets. Nothing is executed.

const maskFill = ' '

func blank(b []byte, from, to int) {
	for i := from; i < to && i < len(b); i++ {
		if b[i] != '\n' {
			b[i] = maskFill
		}
	}
}

// maskJS masks JavaScript and TypeScript source. ok is false when a block
// comment or template literal never ends: the rest of the file is then
// masked, so its imports could not all be read.
func maskJS(src string) (string, bool) { return maskJSWithJSX(src, false) }

func maskJSWithJSX(src string, jsx bool) (string, bool) {
	masked, ok, _ := maskJSRegions(src, jsx, false, false)
	return masked, ok
}

// maskJSRegions can record guessed regular expressions and unterminated
// quotes so the import readers can report any imports they may hide.
func maskJSRegions(src string, jsx, legacy, trackGuesses bool) (string, bool, [][2]int) {
	ok := true
	b := []byte(src)
	n := len(b)
	var guessed [][2]int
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
		case jsx && c == '<' && regexAllowed(prev, word) && jsxStarts(src, i):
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
			if trackGuesses && (j >= n || b[j] == '\n') {
				// A quote left open on its line pairs the line's quotes
				// wrongly (JSX text such as "Don't"), so the whole line up to
				// here is a guess.
				start := strings.LastIndexByte(src[:i], '\n') + 1
				guessed = append(guessed, [2]int{start, j})
			}
			blank(b, i+1, j)
			i = j + 1
			prev, word = c, ""
			continue
		case c == '`':
			i = scanTemplate(i + 1)
			prev, word = '`', ""
			continue
		case c == '/' && regexAllowed(prev, word) &&
			(!legacy || prev != '<' && prev != '}' && !(i+1 < n && b[i+1] == '>')):
			// The legacy scan excludes JSX closing tags and division after a brace.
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
			if trackGuesses {
				guessed = append(guessed, [2]int{i, j})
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
	return string(b), ok && len(templates) == 0 && len(elements) == 0, guessed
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

// maskScripts masks a Vue or Svelte component: only the text inside its
// <script> elements is code.
func maskScripts(src string) (string, bool) {
	masked, ok, _ := maskScriptsRegions(src, false, false)
	return masked, ok
}

// maskScriptsRegions reports guessed spans at their component offsets.
func maskScriptsRegions(src string, legacy, trackGuesses bool) (string, bool, [][2]int) {
	ok := true
	var guessed [][2]int
	b := []byte(src)
	blankAll := func(from, to int) { blank(b, from, to) }
	// Only ASCII letters are lowered, so every offset found in lower is the
	// same offset in src: strings.ToLower can change a character's length.
	lower := asciiLower(src)
	pos := 0
	for {
		open := strings.Index(lower[pos:], "<script")
		if open < 0 {
			blankAll(pos, len(b))
			break
		}
		open += pos
		tagEnd := strings.IndexByte(lower[open:], '>')
		if tagEnd < 0 {
			blankAll(pos, len(b))
			break
		}
		bodyStart := open + tagEnd + 1
		blankAll(pos, bodyStart)
		closeAt := strings.Index(lower[bodyStart:], "</script")
		bodyEnd := len(b)
		if closeAt >= 0 {
			bodyEnd = bodyStart + closeAt
		}
		masked, scriptOK, spans := maskJSRegions(src[bodyStart:bodyEnd], false, legacy, trackGuesses)
		copy(b[bodyStart:bodyEnd], masked)
		for _, s := range spans {
			guessed = append(guessed, [2]int{bodyStart + s[0], bodyStart + s[1]})
		}
		ok = ok && scriptOK
		pos = bodyEnd
		if closeAt < 0 {
			break
		}
	}
	return string(b), ok, guessed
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

// maskPython masks Python source: "#" comments and every string literal,
// including triple-quoted ones. A backslash that continues a line of code is
// blanked with its line break, so a continued statement reads as one line,
// as Python reads it; the offsets stay the same. ok is false when a
// triple-quoted string never ends.
func maskPython(src string) (string, bool) {
	return maskPythonText(src, false)
}

// maskPythonForSymbols keeps physical line numbers and blanks whole string
// tokens so the closing line of a multiline string cannot cause a dedent.
func maskPythonForSymbols(src string) (string, bool) {
	return maskPythonText(src, true)
}

func maskPythonText(src string, symbols bool) (string, bool) {
	ok := true
	b := []byte(src)
	n := len(b)
	i := 0
	for i < n {
		c := b[i]
		switch {
		case c == '#':
			j := i
			for j < n && b[j] != '\n' {
				j++
			}
			blank(b, i, j)
			i = j
		case c == '\'' || c == '"':
			if i+2 < n && b[i+1] == c && b[i+2] == c {
				quote := src[i : i+3]
				j := i + 3
				for j < n && !strings.HasPrefix(src[j:], quote) {
					if b[j] == '\\' {
						j++
					}
					j++
				}
				if j >= n {
					j, ok = n, false
				}
				if symbols {
					blank(b, i, j+3)
				} else {
					blank(b, i+3, j)
				}
				i = j + 3
				continue
			}
			j := i + 1
			for j < n && b[j] != c && b[j] != '\n' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			if j > n {
				j = n
			}
			if symbols {
				blank(b, i, j+1)
			} else {
				blank(b, i+1, j)
			}
			i = j + 1
		case !symbols && c == '\\' && i+1 < n && b[i+1] == '\n':
			b[i], b[i+1] = maskFill, maskFill
			i += 2
		case !symbols && c == '\\' && i+2 < n && b[i+1] == '\r' && b[i+2] == '\n':
			b[i], b[i+1], b[i+2] = maskFill, maskFill, maskFill
			i += 3
		default:
			i++
		}
	}
	return string(b), ok
}

// goImports reads a Go file's import paths with the Go parser, which never
// mistakes a comment or a string for an import. ok is false when the import
// section does not parse; the paths read before the error are still returned.
func goImports(file, text string) (specs []string, ok bool) {
	f, err := parser.ParseFile(token.NewFileSet(), file, text, parser.ImportsOnly|parser.SkipObjectResolution)
	if f != nil {
		for _, spec := range f.Imports {
			if p, unquoteErr := strconv.Unquote(spec.Path.Value); unquoteErr == nil {
				specs = append(specs, p)
			}
		}
	}
	return specs, err == nil
}
