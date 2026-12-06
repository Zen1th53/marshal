package archconform

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

type pyTOMLTable struct {
	fields map[string]any
	kind   byte
}

const (
	pyTOMLImplicit byte = iota
	pyTOMLHeader
	pyTOMLDotted
	pyTOMLInline
)

type pyTOMLArrayTables struct{ entries []any }

type pyTOMLOpaque struct{}

type pyTOMLParser struct {
	src string
	at  int
}

func newPyTOMLTable(kind byte) *pyTOMLTable {
	return &pyTOMLTable{fields: map[string]any{}, kind: kind}
}

// pyParseTOML retains the structure and the literal types used by packaging
// metadata. Other scalars are opaque so a caller can distinguish unsupported
// evidence from an absent key.
func pyParseTOML(src string) (*pyTOMLTable, bool) {
	if !utf8.ValidString(src) {
		return nil, false
	}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	for i := 0; i < len(src); i++ {
		if c := src[i]; c < 0x20 && c != '\t' && c != '\n' || c == 0x7f {
			return nil, false
		}
	}
	p := pyTOMLParser{src: src}
	root := newPyTOMLTable(pyTOMLHeader)
	current := root
	for p.space(true); p.at < len(p.src); p.space(true) {
		if p.take('[') {
			array := p.take('[')
			keys := p.keys()
			if len(keys) == 0 || !p.take(']') || array && !p.take(']') {
				return nil, false
			}
			current = root.header(keys, array)
			if current == nil {
				return nil, false
			}
		} else if !p.assignment(current, 0) {
			return nil, false
		}
		p.space(false)
		p.comment()
		if p.at < len(p.src) && !p.take('\n') {
			return nil, false
		}
	}
	return root, true
}

func (p *pyTOMLParser) peek() byte {
	if p.at == len(p.src) {
		return 0
	}
	return p.src[p.at]
}

func (p *pyTOMLParser) take(c byte) bool {
	if p.peek() != c {
		return false
	}
	p.at++
	return true
}

func (p *pyTOMLParser) space(newlines bool) {
	for {
		switch p.peek() {
		case ' ', '\t':
			p.at++
		case '\n', '#':
			if !newlines {
				return
			}
			if !p.take('\n') {
				p.comment()
			}
		default:
			return
		}
	}
}

func (p *pyTOMLParser) comment() {
	if p.peek() != '#' {
		return
	}
	n := strings.IndexByte(p.src[p.at:], '\n')
	if n == -1 {
		p.at = len(p.src)
	} else {
		p.at += n
	}
}

func (p *pyTOMLParser) keys() []string {
	var keys []string
	for {
		p.space(false)
		var key string
		if p.peek() == '"' || p.peek() == '\'' {
			var ok bool
			key, ok = p.quoted(false)
			if !ok {
				return nil
			}
		} else {
			start := p.at
			for {
				c := p.peek()
				if !(c == '_' || c == '-' || pyDigit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
					break
				}
				p.at++
			}
			if p.at == start {
				return nil
			}
			key = p.src[start:p.at]
		}
		keys = append(keys, key)
		p.space(false)
		if !p.take('.') {
			return keys
		}
	}
}

func (t *pyTOMLTable) header(keys []string, array bool) *pyTOMLTable {
	for _, key := range keys[:len(keys)-1] {
		if t.fields[key] == nil {
			t.fields[key] = newPyTOMLTable(pyTOMLImplicit)
		}
		switch child := t.fields[key].(type) {
		case *pyTOMLTable:
			if child.kind == pyTOMLInline {
				return nil
			}
			t = child
		case *pyTOMLArrayTables:
			t = child.entries[len(child.entries)-1].(*pyTOMLTable)
		default:
			return nil
		}
	}
	key := keys[len(keys)-1]
	existing := t.fields[key]
	if array {
		if existing == nil {
			existing = &pyTOMLArrayTables{}
			t.fields[key] = existing
		}
		if entries, ok := existing.(*pyTOMLArrayTables); ok {
			table := newPyTOMLTable(pyTOMLHeader)
			entries.entries = append(entries.entries, table)
			return table
		}
		return nil
	}
	if existing == nil {
		existing = newPyTOMLTable(pyTOMLImplicit)
		t.fields[key] = existing
	}
	if table, ok := existing.(*pyTOMLTable); ok && table.kind == pyTOMLImplicit {
		table.kind = pyTOMLHeader
		return table
	}
	return nil
}

func (p *pyTOMLParser) assignment(t *pyTOMLTable, depth int) bool {
	keys := p.keys()
	if len(keys) == 0 || !p.take('=') {
		return false
	}
	value, ok := p.value(depth)
	if !ok {
		return false
	}
	for _, key := range keys[:len(keys)-1] {
		if t.fields[key] == nil {
			t.fields[key] = newPyTOMLTable(pyTOMLDotted)
		}
		child, ok := t.fields[key].(*pyTOMLTable)
		if !ok || child.kind != pyTOMLDotted && child.kind != pyTOMLImplicit {
			return false
		}
		child.kind = pyTOMLDotted
		t = child
	}
	key := keys[len(keys)-1]
	if t.fields[key] != nil {
		return false
	}
	t.fields[key] = value
	return true
}

func (p *pyTOMLParser) value(depth int) (any, bool) {
	if depth == 32 {
		return nil, false
	}
	p.space(false)
	switch p.peek() {
	case '"', '\'':
		return p.quoted(true)
	case '[':
		p.at++
		entries := []any{}
		for p.space(true); !p.take(']'); p.space(true) {
			entry, ok := p.value(depth + 1)
			if !ok {
				return nil, false
			}
			entries = append(entries, entry)
			p.space(true)
			if !p.take(',') {
				return entries, p.take(']')
			}
		}
		return entries, true
	case '{':
		p.at++
		table := newPyTOMLTable(pyTOMLInline)
		for p.space(true); !p.take('}'); p.space(true) {
			if !p.assignment(table, depth+1) {
				return nil, false
			}
			p.space(true)
			if !p.take(',') {
				return table, p.take('}')
			}
		}
		return table, true
	default:
		// A date-time can contain a space. Keep an unsupported scalar
		// together up to its enclosing value or statement delimiter.
		end := strings.IndexAny(p.src[p.at:], ",]}#\n")
		if end < 0 {
			end = len(p.src) - p.at
		}
		raw := strings.TrimRight(p.src[p.at:p.at+end], " \t")
		p.at += end
		switch raw {
		case "":
			return nil, false
		case "true":
			return true, true
		case "false":
			return false, true
		default:
			// An unmatched opener cannot be skipped as a scalar.
			return pyTOMLOpaque{}, !strings.ContainsAny(raw, "[{\"'")
		}
	}
}

func (p *pyTOMLParser) quoted(multiline bool) (string, bool) {
	quote := p.peek()
	p.at++
	triple := multiline && p.peek() == quote && p.at+1 < len(p.src) && p.src[p.at+1] == quote
	if triple {
		p.at += 2
		p.take('\n')
	}
	var out strings.Builder
	start := p.at
	for p.at < len(p.src) {
		c := p.peek()
		switch {
		case c == quote:
			if !triple {
				out.WriteString(p.src[start:p.at])
				p.at++
				return out.String(), true
			}
			count := 1
			for count < 6 && p.at+count < len(p.src) && p.src[p.at+count] == quote {
				count++
			}
			if count >= 3 {
				out.WriteString(p.src[start : p.at+count-3])
				p.at += count
				return out.String(), count <= 5
			}
			p.at += count
		case c == '\\' && quote == '"':
			out.WriteString(p.src[start:p.at])
			p.at++
			if !p.escape(&out, triple) {
				return "", false
			}
			start = p.at
		case c < 0x20 && c != '\t' && !(triple && c == '\n') || c == 0x7f:
			return "", false
		default:
			p.at++
		}
	}
	return "", false
}

func (p *pyTOMLParser) escape(out *strings.Builder, multiline bool) bool {
	c := p.peek()
	if c == 0 {
		return false
	}
	if multiline && (c == ' ' || c == '\t' || c == '\n') {
		p.space(false)
		if !p.take('\n') {
			return false
		}
		for p.peek() == ' ' || p.peek() == '\t' || p.peek() == '\n' {
			p.at++
		}
		return true
	}
	p.at++
	switch c {
	case '"', '\\':
		out.WriteByte(c)
	case 'b':
		out.WriteByte('\b')
	case 't':
		out.WriteByte('\t')
	case 'n':
		out.WriteByte('\n')
	case 'f':
		out.WriteByte('\f')
	case 'r':
		out.WriteByte('\r')
	case 'e':
		out.WriteByte(0x1b)
	case 'x', 'u', 'U':
		width := 2
		if c == 'u' {
			width = 4
		} else if c == 'U' {
			width = 8
		}
		if p.at+width > len(p.src) {
			return false
		}
		digits := p.src[p.at : p.at+width]
		value, err := strconv.ParseUint(digits, 16, 32)
		if err != nil || value > utf8.MaxRune || !utf8.ValidRune(rune(value)) {
			return false
		}
		out.WriteRune(rune(value))
		p.at += width
	default:
		return false
	}
	return true
}

// lookup distinguishes an absent path from a scalar where a table was
// expected. Only the resolver's requested paths are checked for type.
func (t *pyTOMLTable) lookup(keys ...string) any {
	var value any = t
	for _, key := range keys {
		table, ok := value.(*pyTOMLTable)
		if !ok {
			return pyTOMLOpaque{}
		}
		value = table.fields[key]
		if value == nil {
			break
		}
	}
	return value
}

type pyTOMLView struct {
	raw    any
	opaque bool
}

func (v *pyTOMLView) get(key string) any {
	if v.raw == nil {
		return nil
	}
	if table, ok := v.raw.(*pyTOMLTable); ok {
		return table.fields[key]
	}
	v.opaque = true
	return nil
}

func (v *pyTOMLView) table(key string) map[string]any {
	raw := v.get(key)
	if t, ok := raw.(*pyTOMLTable); ok {
		return t.fields
	}
	v.opaque = v.opaque || raw != nil
	return nil
}

func (v *pyTOMLView) string(key string) string {
	raw := v.get(key)
	if s, ok := raw.(string); ok {
		return s
	}
	v.opaque = v.opaque || raw != nil
	return ""
}

func (v *pyTOMLView) array(key string) []any {
	raw := v.get(key)
	switch entries := raw.(type) {
	case []any:
		return entries
	case *pyTOMLArrayTables:
		return entries.entries
	}
	v.opaque = v.opaque || raw != nil
	return nil
}

func (v *pyTOMLView) strings(key string) []string {
	strings, ok := pyTOMLStrings(v.array(key))
	v.opaque = v.opaque || !ok
	return strings
}

func pyTOMLStrings(entries []any) ([]string, bool) {
	var values []string
	for _, entry := range entries {
		value, ok := entry.(string)
		if !ok {
			return nil, false
		}
		values = append(values, value)
	}
	return values, true
}
