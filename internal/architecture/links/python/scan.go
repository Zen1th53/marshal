package python

import (
	"regexp"
	"strings"
)

// site is one place where a file names another module.
type site struct {
	line     int
	level    int      // how many dots are before the name
	module   string   // may be "" after dots
	names    []string // of "from module import names"; nil for "import module"
	computed bool
}

var (
	importing = regexp.MustCompile(`^(?:.*:)?\s*import\s+(.+)$`)
	from      = regexp.MustCompile(`^(?:.*:)?\s*from\b\s*([.\s]*)([\p{L}\p{N}_.]*)\s*\bimport\b\s*(.*)$`)
	loading   = regexp.MustCompile(`(?:\bimport_module|\b__import__)\s*\(`)
	literal   = regexp.MustCompile(`^["']([\p{L}\p{N}_.]+)["']\s*[,)]`)
	dotted    = regexp.MustCompile(`^[\p{L}\p{N}_.]+`)
)

// sites reads what a file names. whole is false when a text in it never ends.
func sites(text string) (out []site, whole bool) {
	masked, whole := mask(text)
	line, begin, depth := 1, 0, 0
	first := 1 // the line on which the statement begins
	statement := func(end int) {
		s := strings.Join(strings.Fields(strings.NewReplacer("\\\n", " ", "\\\r\n", " ", "(", " ( ", ")", " ) ").Replace(masked[begin:end])), " ")
		if !strings.Contains(s, "import") {
			return
		}
		if m := from.FindStringSubmatch(s); m != nil {
			one := site{line: first, level: strings.Count(m[1], "."), module: strings.Trim(m[2], "."), names: []string{}}
			one.level += len(m[2]) - len(strings.TrimLeft(m[2], "."))
			for part := range strings.SplitSeq(strings.Trim(m[3], "() "), ",") {
				if name, _, _ := strings.Cut(strings.TrimSpace(part), " "); name != "" {
					one.names = append(one.names, name)
				}
			}
			out = append(out, one)
		} else if m := importing.FindStringSubmatch(s); m != nil {
			for part := range strings.SplitSeq(m[1], ",") {
				if name := dotted.FindString(strings.TrimSpace(part)); name != "" {
					out = append(out, site{line: first, module: name})
				}
			}
		}
	}
	for i := 0; i < len(masked); i++ {
		switch c := masked[i]; c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth = max(0, depth-1)
		case '\n', ';':
			joined := c == '\n' && strings.HasSuffix(strings.TrimSuffix(masked[begin:i], "\r"), "\\")
			if depth == 0 && !joined {
				statement(i)
				begin = i + 1
			}
			if c == '\n' {
				line++
			}
			if depth == 0 && !joined {
				first = line
			}
		}
	}
	statement(len(masked))
	for _, m := range loading.FindAllStringIndex(masked, -1) {
		before := strings.TrimRight(masked[:m[0]], " \t")
		if strings.HasSuffix(before, "def") {
			continue
		}
		at := site{line: 1 + strings.Count(masked[:m[0]], "\n"), computed: true}
		if name := literal.FindStringSubmatch(strings.TrimLeft(text[m[1]:], " \t\r\n")); name != nil && !strings.HasPrefix(name[1], ".") {
			at.module, at.computed = name[1], false
		}
		out = append(out, at)
	}
	return out, whole
}

// mask blanks comments and texts, and keeps every offset and line break.
func mask(src string) (string, bool) {
	b := []byte(src)
	blank := func(from, to int) {
		for i := from; i < min(to, len(b)); i++ {
			if b[i] != '\n' && b[i] != '\r' {
				b[i] = ' '
			}
		}
	}
	whole := true
	for i := 0; i < len(src); {
		c := src[i]
		if c == '#' {
			end := i
			for end < len(src) && src[end] != '\n' {
				end++
			}
			blank(i, end)
			i = end
			continue
		}
		if c != '"' && c != '\'' {
			i++
			continue
		}
		mark, long := src[i:i+1], false
		if strings.HasPrefix(src[i:], strings.Repeat(mark, 3)) {
			mark, long = src[i:i+3], true
		}
		end := i + len(mark)
		for end < len(src) && !strings.HasPrefix(src[end:], mark) && (long || src[end] != '\n') {
			if src[end] == '\\' {
				end++
			}
			end++
		}
		whole = whole && (!long || end < len(src))
		if end < len(src) && src[end] == '\n' {
			blank(i, end) // a text that is not closed ends with its line
			i = end
			continue
		}
		// A long text may lie in a statement by itself; its lines are no statements.
		for j := i; j < min(end, len(b)); j++ {
			if b[j] == '\n' {
				b[j] = '\v'
			}
		}
		blank(i, end+len(mark))
		for j := i; j < min(end, len(b)); j++ {
			if src[j] == '\n' {
				b[j] = '\n'
			}
		}
		i = end + len(mark)
	}
	return string(b), whole
}
