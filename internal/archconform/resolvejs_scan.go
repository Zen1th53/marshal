package archconform

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const ReasonJSRequireResolvePaths = "js_require_resolve_paths_unverified"

func jsMask(ext, text string) (string, bool, [][2]int) {
	if ext == ".vue" || ext == ".svelte" {
		return maskScriptsRegions(text, false, true)
	}
	return maskJSRegions(text, ext == ".tsx" || ext == ".jsx", false, true)
}

func jsSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v'
}

func skipSpace(s string, i int) int {
	for i < len(s) && jsSpace(s[i]) {
		i++
	}
	return i
}

func jsPrevious(s string, i int) int {
	for i--; i >= 0 && jsSpace(s[i]); i-- {
	}
	return i
}

func jsWordEnd(s string, i int) int {
	for i < len(s) && isIdentByte(s[i]) {
		i++
	}
	return i
}

func jsQuote(c byte) bool       { return c == '\'' || c == '"' }
func jsStringStart(c byte) bool { return jsQuote(c) || c == '`' }

// A direct import type on the right of a type alias uses the file's
// module format. In an expression, even typeof import() is a runtime call.
var jsTypeAlias = regexp.MustCompile(`^type\s+[\w$]+\s*=\s*(?:typeof\s+)?import\s*\(`)

// jsScanSites uses byte offsets shared by the source and its masked copy.
// The scanner records each site's request mode and visits nested calls in
// source order. The callback is shared by extraction and the legacy check.
func jsScanSites(file, text, masked string, visit func(Import, jsSiteMode, string)) {
	declarations := strings.HasSuffix(file, ".d.ts") || strings.HasSuffix(file, ".d.mts") || strings.HasSuffix(file, ".d.cts")
	var parens []int
	typeImport := -1
	at, line := 0, 1
	for i := 0; i < len(masked); {
		if !isIdentByte(masked[i]) {
			i++
			continue
		}
		start := i
		i = jsWordEnd(masked, i)
		name := masked[start:i]
		if name == "type" {
			if alias := jsTypeAlias.FindString(masked[start:]); alias != "" {
				typeImport = start + strings.LastIndex(alias, "import")
			}
		}
		if name != "import" && name != "export" && name != "require" {
			continue
		}
		prev := jsPrevious(masked, start)
		if prev >= 0 && masked[prev] == '.' {
			continue
		}
		next := skipSpace(masked, i)
		mode := jsStatic
		requireResolve := false
		switch name {
		case "require":
			mode = jsRequireCall
			if next < len(masked) && masked[next] == '.' {
				member := skipSpace(masked, next+1)
				end := jsWordEnd(masked, member)
				if masked[member:end] != "resolve" {
					continue
				}
				requireResolve = true
				next = skipSpace(masked, end)
			}
		case "import":
			if next < len(masked) && masked[next] == '(' {
				mode = jsImportCall
				if start == typeImport {
					mode = jsImportType
				}
			}
		}
		if mode == jsStatic {
			specStart := jsStaticSpecifier(masked, name, next)
			if specStart < 0 {
				continue
			}
			site := Import{Line: lineAt(text, start, &at, &line)}
			spec, end, literal := jsReadString(text, specStart)
			if literal {
				site.Spec = spec
				visit(site, mode, masked[start:specStart])
				i = end
			} else {
				site.Spec = jsArgumentPreview(text, specStart, end)
				site.Unknown = ReasonDynamicImport
				visit(site, mode, "")
			}
			continue
		}
		if next >= len(masked) || masked[next] != '(' || prev >= 0 && jsPreviousWord(masked, prev) == "function" {
			continue
		}
		if parens == nil {
			parens = jsParentheses(masked)
		}
		close := parens[next]
		if close == 0 {
			close = len(masked)
		}
		arg := min(skipSpace(masked, next+1), close)
		if !requireResolve && jsMethodDeclaration(masked, prev, arg, close, declarations && mode == jsRequireCall) {
			continue
		}
		site := Import{Line: lineAt(text, start, &at, &line)}
		if arg < close && jsStringStart(masked[arg]) {
			spec, end, literal := jsReadString(text, arg)
			after := skipSpace(masked, end)
			if literal && (after == close || after < close && masked[after] == ',') {
				site.Spec = spec
				if requireResolve && after < close && skipSpace(masked, after+1) < close {
					site.Unknown = ReasonJSRequireResolvePaths
				}
				visit(site, mode, "")
				i = end
				continue
			}
		}
		site.Spec, site.Unknown = jsArgumentPreview(text, arg, close), ReasonDynamicImport
		visit(site, mode, "")
	}
}

func jsPreviousWord(s string, end int) string {
	start := end + 1
	for start > 0 && isIdentByte(s[start-1]) {
		start--
	}
	return s[start : end+1]
}

func jsStaticSpecifier(s, name string, start int) int {
	if start == len(s) {
		return -1
	}
	if name == "import" && jsQuote(s[start]) {
		return start
	}
	if name == "export" && s[start] != '{' && s[start] != '*' && s[start:jsWordEnd(s, start)] != "type" {
		return -1
	}
	depth := 0
	for i := start; i < len(s); {
		switch c := s[i]; {
		case jsSpace(c) || c == ',' || c == '*':
			i++
		case c == '{' && depth == 0:
			depth++
			i++
		case c == '}' && depth == 1:
			depth--
			i++
		case jsQuote(c) && depth == 1:
			i++
			for i < len(s) && s[i] != c && s[i] != '\n' {
				i++
			}
			if i < len(s) {
				i++
			}
		case isIdentByte(c):
			end := jsWordEnd(s, i)
			token := s[i:end]
			if depth == 0 {
				if token == "import" || token == "export" {
					return -1
				}
				if token == "from" {
					next := skipSpace(s, end)
					if next < len(s) && jsQuote(s[next]) {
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

func jsParentheses(masked string) []int {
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

func jsMethodDeclaration(s string, prev, arg, close int, declarationFile bool) bool {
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
	paramEnd := skipSpace(s, jsWordEnd(s, arg))
	return paramEnd < close && s[paramEnd] == ':'
}

func jsArgumentPreview(text string, start, end int) string {
	end = min(end, start+80)
	return strings.Clone(strings.Join(strings.Fields(text[start:end]), " "))
}

// jsReadString decodes JavaScript string escapes without evaluating the
// expression. Templates with interpolations and unsupported escape forms
// are reported as computed or otherwise undecidable by the caller.
func jsReadString(s string, start int) (string, int, bool) {
	quote := s[start]
	var value strings.Builder
	chunk := start + 1
	for i := chunk; i < len(s); i++ {
		switch {
		case s[i] == quote:
			if chunk == start+1 {
				return strings.Clone(s[chunk:i]), i + 1, true
			}
			value.WriteString(s[chunk:i])
			return value.String(), i + 1, true
		case quote == '`' && strings.HasPrefix(s[i:], "${"):
			return "", i + 2, false
		case (s[i] == '\n' || s[i] == '\r') && quote != '`':
			return "", i, false
		case s[i] == '\\':
			value.WriteString(s[chunk:i])
			r, end, ok := jsEscape(s, i+1)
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

// jsEscape returns -1 for a physical line continuation.
func jsEscape(s string, i int) (rune, int, bool) {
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
		r, end, ok := jsHexEscape(s, i)
		if utf16.IsSurrogate(r) {
			if !strings.HasPrefix(s[end:], "\\u") {
				return 0, end, false
			}
			low, finish, pairOK := jsHexEscape(s, end+1)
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

func jsHexEscape(s string, i int) (rune, int, bool) {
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
