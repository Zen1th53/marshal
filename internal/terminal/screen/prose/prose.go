package prose

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Look is how words are to look.
type Look int

const (
	Plain Look = iota
	Strong
	Code
	File // the name of a file that was linked
	Web  // an address in the Web, or words that stand for it
)

// Span is words with one look.
type Span struct {
	Text    string
	Look    Look
	Address string // of Web: where a click leads
}

// Line is one line of the text.
type Line struct {
	Spans []Span
	Code  bool   // in a block of code
	Table *Table // takes the place of Spans
	Hang  int    // cells before the first word of an item of a list
	Quote bool   // it is quoted; Spans are without the mark for that
}

var (
	heading = regexp.MustCompile(`^ {0,3}#{1,6} +(.+?)(?: +#+)?$`)
	bullet  = regexp.MustCompile(`^(\s*)[-*+] +(\S)`)
	item    = regexp.MustCompile(`^\s*(?:•|\d{1,3}[.)]) +`)
	between = regexp.MustCompile(`^ {0,3}(?:(?:- *){3,}|(?:\* *){3,}|(?:_ *){3,})$`)
	quoted  = regexp.MustCompile(`^ {0,3}>(?: {0,3}>)* ?`)
	fence   = regexp.MustCompile("^\\s*(?:```|~~~)")
	// A target may hold spaces and one pair of brackets, and a title behind it.
	link     = regexp.MustCompile(`^!?\[((?:[^\[\]\n]|\[[^\[\]\n]*\])+)\]\(\s*<?((?:[^()<>\n]|\([^()\n]*\))*?)>?(?:\s+"[^"\n]*")?\s*\)`)
	halfLink = regexp.MustCompile(`^!?\[([^\[\]\n]+)\]\([^()\n]*$`) // while it is still being written
	address  = regexp.MustCompile("^https?://[^\\s<>\"`]+")
	// What a reviewer writes for Marshal to read, also while it is still being written.
	finding = regexp.MustCompile(`^[\s\-*]*Finding:\s*(high|medium|low)\s*(?:\|\s*([^|]*?)\s*(?:\|\s*(.*))?)?$`)
	place   = regexp.MustCompile(`(#.*|(:\d+)+)$`) // a line in a file
	rows    = regexp.MustCompile(`(?:#L?(\d+)(?:C\d+)?(?:-L?(\d+)(?:C\d+)?)?|:(\d+)(?::\d+)?)$`)
	number  = regexp.MustCompile(`\d+`)
)

// Lines breaks a text into its lines. Several empty lines become one.
func Lines(text string) []Line {
	var lines []Line
	code := false
	filled := func() bool {
		n := len(lines)
		return n > 0 && (lines[n-1].Spans != nil || lines[n-1].Table != nil)
	}
	all := strings.Split(strings.TrimSpace(text), "\n")
	// Repeated output can fill a long reply. Only ordinary rows are
	// independent of the previous line, fences and table boundaries.
	parsed := make(map[string]Line)
	for i := 0; i < len(all); i++ {
		row := all[i]
		if !code {
			if t, size := table(all[i:]); t != nil {
				lines = append(lines, Line{Table: t})
				i += size - 1
				continue
			}
			if previous, ok := parsed[row]; ok {
				lines = append(lines, previous)
				continue
			}
		}
		switch {
		case fence.MatchString(row):
			code = !code
		case code:
			lines = append(lines, Line{Spans: []Span{{Text: row}}, Code: true})
		case strings.TrimSpace(row) == "":
			if filled() {
				lines = append(lines, Line{})
			}
		case between.MatchString(row):
			lines = append(lines, Line{Spans: []Span{{Text: "───"}}})
		case finding.MatchString(row):
			m := finding.FindStringSubmatch(row)
			if filled() {
				lines = append(lines, Line{})
			}
			head := []Span{{Text: strings.ToUpper(m[1][:1]) + m[1][1:], Look: Strong}}
			if m[2] != "" {
				head = append(head, Span{Text: "  "}, Span{Text: m[2], Look: File})
			}
			if lines = append(lines, Line{Spans: head}); m[3] != "" {
				lines = append(lines, Line{Spans: spans(m[3], Plain)})
			}
		default:
			original := row
			look, quote := Plain, quoted.FindString(row)
			row = row[len(quote):]
			row = bullet.ReplaceAllString(row, "${1}• ${2}")
			if m := heading.FindStringSubmatch(row); m != nil {
				look, row = Strong, m[1]
			}
			lines = append(lines, Line{Spans: spans(row, look), Hang: utf8.RuneCountInString(item.FindString(row)), Quote: quote != ""})
			if len(parsed) < 256 {
				parsed[original] = lines[len(lines)-1]
			}
		}
	}
	return lines
}

// Words is one line of text without any marks.
func Words(text string) string {
	var b strings.Builder
	for _, s := range spans(text, Plain) {
		b.WriteString(s.Text)
	}
	return b.String()
}

func spans(row string, look Look) []Span {
	var all []Span
	from := 0
	flush := func(to int) {
		if to > from {
			all = append(all, Span{Text: row[from:to], Look: look})
		}
	}
	for i := 0; i < len(row); {
		found, size := marked(row, i, look)
		if size == 0 {
			_, size = utf8.DecodeRuneInString(row[i:])
			i += size
			continue
		}
		flush(i)
		all = append(all, found...)
		i += size
		from = i
	}
	flush(len(row))
	return all
}

// marked reads what is marked at place i of a row, and tells its length there;
// 0 when nothing is.
func marked(row string, i int, look Look) ([]Span, int) {
	rest := row[i:]
	switch rest[0] {
	case '`':
		marks := len(rest) - len(strings.TrimLeft(rest, "`"))
		if end := strings.Index(rest[marks:], rest[:marks]); end > 0 {
			return []Span{{Text: rest[marks : marks+end], Look: Code}}, end + 2*marks
		}
		return []Span{{Text: rest[:marks], Look: look}}, marks
	case '[', '!':
		if m := link.FindStringSubmatch(rest); m != nil {
			return linked(Words(m[1]), strings.TrimSpace(m[2])), len(m[0])
		}
		if m := halfLink.FindStringSubmatch(rest); m != nil {
			return []Span{{Text: Words(m[1]), Look: look}}, len(m[0])
		}
	case 'h':
		if before, _ := utf8.DecodeLastRuneInString(row[:i]); i > 0 && (unicode.IsLetter(before) || unicode.IsDigit(before)) {
			return nil, 0
		}
		if a := strings.TrimRight(address.FindString(rest), ".,;:!?)*'"); a != "" {
			return []Span{{Text: a, Look: Web, Address: a}}, len(a)
		}
	case '*':
		// Only marks in pairs around words count, so names like *.go stay.
		if before, _ := utf8.DecodeLastRuneInString(row[:i]); i > 0 && !unicode.IsSpace(before) && before != '(' {
			return nil, 0
		}
		marks := "*"
		if strings.HasPrefix(rest, "**") {
			marks = "**"
		}
		inner := rest[len(marks):]
		end := strings.Index(inner, marks)
		if end <= 0 || strings.TrimSpace(inner[:end]) != inner[:end] || marks == "*" && strings.Contains(inner[:end], "*") {
			return nil, 0
		}
		size := end + 2*len(marks)
		if after, _ := utf8.DecodeRuneInString(rest[size:]); size < len(rest) && !unicode.IsSpace(after) && !strings.ContainsRune(").,;:!?", after) {
			return nil, 0
		}
		if marks == "**" {
			look = Strong
		}
		return spans(inner[:end], look), size
	}
	return nil, 0
}

// linked is a link as it is read: a file by its name, a page with its address,
// so that nobody is led elsewhere than the words say.
func linked(words, target string) []Span {
	if a := address.FindString(target); a != "" {
		shown := []Span{{Text: words, Look: Web, Address: a}}
		_, short, _ := strings.Cut(strings.TrimSuffix(a, "/"), "://")
		if !strings.Contains(words, short) {
			shown = append(shown, Span{Text: " (" + a + ")", Look: Web, Address: a})
		}
		return shown
	}
	shown := []Span{{Text: words, Look: File}}
	at := lineWords(words, target)
	if name := path.Base(place.ReplaceAllString(target, "")); name != "." && name != "/" && !strings.Contains(words, name) {
		return append(shown, Span{Text: " (" + name + at + ")"})
	}
	if at != "" {
		shown = append(shown, Span{Text: at})
	}
	return shown
}

// lineWords says which lines of a file a link means, "" when it does not say so or its words
// name the first one already.
func lineWords(words, target string) string {
	m := rows.FindStringSubmatch(target)
	if m == nil {
		return ""
	}
	first := m[1] + m[3]
	if slices.Contains(number.FindAllString(words, -1), first) {
		return ""
	}
	if m[2] == "" || m[2] == first {
		return ", line " + first
	}
	return ", lines " + first + " to " + m[2]
}
