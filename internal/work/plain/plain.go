package plain

import (
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Folder is a folder whose files are named relative to the project.
type Folder struct {
	Path string // absolute
	Up   string // the way from the project's folder to it: "", or "../" once or more
	Name string // what stands for the folder itself
}

// Folders are the names of one folder with the project in it: top is the whole of
// it, and sub, with slashes, the project's folder there, mostly empty. project is
// the folder of the user's own project, whose name stands for the project itself.
func Folders(top, sub, project string) []Folder {
	sub = strings.Trim(sub, "/")
	name := filepath.Base(project)
	list := []Folder{{Path: filepath.Join(top, filepath.FromSlash(sub)), Name: name}}
	if sub != "" {
		up := strings.Repeat("../", strings.Count(sub, "/")+1)
		list = append(list, Folder{Path: top, Up: up, Name: strings.TrimSuffix(up, "/")})
	}
	for _, f := range list {
		// An engine may name a folder by the place a link leads to.
		if real, err := filepath.EvalSymlinks(f.Path); err == nil && real != f.Path {
			f.Path = real
			list = append(list, f)
		}
	}
	return list
}

var (
	fence   = regexp.MustCompile("^\\s*(?:```+|~~~+)[^`]*$")
	heading = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)(?:\s+#+)?\s*$`)
	bullet  = regexp.MustCompile(`^(\s*)\*\s+`)
	lines   = regexp.MustCompile(`#L(\d+)(?:C\d+)?(?:-L?(\d+)(?:C\d+)?)?$`)
	place   = regexp.MustCompile(`:\d+(?:[:-]\d+)*$`)
	title   = regexp.MustCompile(`\s+"[^"]*"$`)
	scheme  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]+:`)
)

// Text takes the marks of Markdown away and names files relative to the project.
// Code keeps its characters. A mark that may be meant as it stands is left.
func Text(s string, folders []Folder) string {
	folders = slices.Clone(folders)
	slices.SortStableFunc(folders, func(a, b Folder) int { return len(b.Path) - len(a.Path) })
	var out []string
	code, empty := false, true
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if fence.MatchString(line) {
			code = !code
			continue
		}
		if !code {
			if m := heading.FindStringSubmatch(line); m != nil {
				line = m[1]
			}
			line = inline(bullet.ReplaceAllString(line, "$1- "), folders)
		}
		line = strings.TrimRightFunc(relative(line, folders), unicode.IsSpace)
		if line == "" && empty {
			continue // one empty line is enough
		}
		empty = line == ""
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// inline takes the marks inside one line away.
func inline(s string, folders []Folder) string {
	var out strings.Builder
	for i := 0; i < len(s); {
		before, _ := utf8.DecodeLastRuneInString(s[:i])
		if i == 0 {
			before = ' '
		}
		rest := s[i:]
		switch {
		case rest[0] == '`':
			n := len(rest) - len(strings.TrimLeft(rest, "`"))
			if end := closing(rest[n:], n); end >= 0 {
				out.WriteString(strings.TrimSpace(rest[n : n+end]))
				i += n + end + n
				continue
			}
			out.WriteString(rest[:n])
			i += n
			continue
		case rest[0] == '[' || strings.HasPrefix(rest, "!["):
			if text, n := link(rest, before, folders); n > 0 {
				out.WriteString(text)
				i += n
				continue
			}
		case rest[0] == '*':
			n := len(rest) - len(strings.TrimLeft(rest, "*"))
			if end := stressed(rest, n, before); end >= 0 {
				out.WriteString(inline(rest[n:end], folders))
				i = i + end + n
				continue
			}
			out.WriteString(rest[:n])
			i += n
			continue
		}
		_, n := utf8.DecodeRuneInString(rest)
		out.WriteString(rest[:n])
		i += n
	}
	return out.String()
}

// closing finds the run of exactly n backticks that ends a piece of code.
func closing(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
		if run == n {
			return i
		}
		i += run
	}
	return -1
}

// stressed finds the n stars that end a stressed piece which begins at the start
// of s, or -1. The stars of file patterns, sums and arguments are no such thing.
func stressed(s string, n int, before rune) int {
	if n > 3 || plainWord(before) || before == '/' || before == '.' {
		return -1
	}
	inside, after, found := strings.Cut(s[n:], strings.Repeat("*", n))
	if !found || inside == "" || strings.ContainsAny(inside[:1], " \t/.") || strings.ContainsAny(inside[len(inside)-1:], " \t/") {
		return -1
	}
	if after != "" {
		next, _ := utf8.DecodeRuneInString(after[1:])
		if after[0] == '*' || after[0] == '/' || after[0] == '.' && plainWord(next) || n == 1 && plainWord(rune(after[0])) {
			return -1
		}
	}
	return n + len(inside)
}

// link reads [text](target) at the start of s. n is its length, or 0 when there is none.
func link(s string, before rune, folders []Folder) (text string, n int) {
	if plainWord(before) || before == ')' || before == ']' {
		return "", 0
	}
	open := strings.IndexByte(s, '[')
	middle := balanced(s[open:], '[', ']')
	if middle < 0 || !strings.HasPrefix(s[open+middle+1:], "(") {
		return "", 0
	}
	start := open + middle + 1
	end := balanced(s[start:], '(', ')')
	if end < 0 {
		return "", 0
	}
	label := inline(s[open+1:open+middle], folders)
	target := title.ReplaceAllString(strings.TrimSpace(s[start+1:start+end]), "")
	target = strings.TrimSuffix(strings.TrimPrefix(target, "<"), ">")
	if !strings.ContainsAny(target, "/.#") {
		return "", 0
	}
	n = start + end + 1
	if scheme.MatchString(target) && !strings.HasPrefix(target, "file:") {
		if label == "" || label == target || strings.TrimPrefix(label, "www.") == bare(target) {
			return target, n
		}
		return label + " (" + target + ")", n
	}

	target = strings.TrimPrefix(target, "file://")
	if whole, err := url.PathUnescape(target); err == nil {
		target = whole
	}
	target, label = relative(numbered(target), folders), relative(numbered(label), folders)
	file, said := place.ReplaceAllString(target, ""), place.ReplaceAllString(label, "")
	switch {
	case said == "" || said == file || strings.HasSuffix(file, "/"+said):
		if file == target {
			return file + label[len(said):], n // only the words name the line
		}
		return target, n
	case strings.HasPrefix(target, "#"):
		return label, n
	}
	return label + " (" + target + ")", n
}

func bare(address string) string {
	_, rest, _ := strings.Cut(address, "://")
	return strings.TrimSuffix(strings.TrimPrefix(rest, "www."), "/")
}

// numbered writes the line of a file as file:12.
func numbered(s string) string {
	m := lines.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	s = strings.TrimSuffix(s, m[0]) + ":" + m[1]
	if m[2] != "" {
		s += "-" + m[2]
	}
	return s
}

// balanced returns the place of the bracket that closes the one s begins with.
func balanced(s string, open, close byte) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case open:
			depth++
		case close:
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// relative names every file below one of the folders relative to the project.
// The longest folder comes first.
func relative(s string, folders []Folder) string {
	for _, f := range folders {
		if len(f.Path) < 2 || !filepath.IsAbs(f.Path) {
			continue
		}
		var out strings.Builder
		for {
			at := strings.Index(s, f.Path)
			if at < 0 {
				break
			}
			front, rest := s[:at], s[at+len(f.Path):]
			before, _ := utf8.DecodeLastRuneInString(front)
			next, size := utf8.DecodeRuneInString(rest)
			after, _ := utf8.DecodeRuneInString(rest[size:])
			address := strings.HasSuffix(front, "file://")
			switch {
			case at > 0 && !address && (plainWord(before) || strings.ContainsRune("-/.~", before)),
				rest != "" && (inName(next) || next == '.' && inName(after)):
				out.WriteString(front + f.Path) // the piece of another path
			case next == '/' && (inName(after) || after == '.'):
				out.WriteString(strings.TrimSuffix(front, "file://") + f.Up)
				rest = rest[1:]
			default:
				out.WriteString(strings.TrimSuffix(front, "file://") + f.Name)
			}
			s = rest
		}
		s = out.String() + s
	}
	return s
}

func inName(r rune) bool { return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// plainWord leaves letters beyond ASCII out: many languages put no space before a path or a mark.
func plainWord(r rune) bool { return r < utf8.RuneSelf && inName(r) && r != '-' }
