// Package codexconfig reads the TOML of Codex's configuration, as far as Marshal
// has to know what the owner set there. It never writes a file. What it does not
// understand is an error and never a guess.
package codexconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Bare is a value without quotes that is neither true nor false: a number or a
// date.
type Bare string

// Parse returns the tables and values of a document. A value is a string, a bool,
// a Bare, a []any or a map[string]any.
func Parse(text string) (map[string]any, error) {
	p := &parser{s: strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")}
	root := map[string]any{}
	if !utf8.ValidString(text) {
		return nil, errors.New("not UTF-8")
	}
	at := root
	for {
		p.blank(true)
		if p.i == len(p.s) {
			return root, nil
		}
		var err error
		if p.take("[") {
			at, err = p.table(root)
		} else {
			err = p.pair(at)
		}
		if err == nil {
			p.blank(false)
			if p.i < len(p.s) && !p.take("\n") {
				err = errors.New("more than one value")
			}
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", 1+strings.Count(p.s[:min(p.i, len(p.s))], "\n"), err)
		}
	}
}

// Format writes a value in one line, as a launch option takes it.
func Format(value any) string {
	switch v := value.(type) {
	case []any:
		list := make([]string, len(v))
		for i := range v {
			list[i] = Format(v[i])
		}
		return "[" + strings.Join(list, ",") + "]"
	case map[string]any:
		var list []string
		for _, key := range slices.Sorted(maps.Keys(v)) {
			list = append(list, Format(key)+"="+Format(v[key]))
		}
		return "{" + strings.Join(list, ",") + "}"
	case string:
		quoted, _ := json.Marshal(v) // also a TOML string
		// JSON leaves this one as it is, and TOML does not allow it.
		return strings.ReplaceAll(string(quoted), "\x7f", `\u007f`)
	}
	return fmt.Sprint(value)
}

type parser struct {
	s string
	i int
}

func (p *parser) take(word string) bool {
	if !strings.HasPrefix(p.s[p.i:], word) {
		return false
	}
	p.i += len(word)
	return true
}

// blank skips spaces and comments, and with lines also the ends of lines.
func (p *parser) blank(lines bool) {
	for p.i < len(p.s) {
		switch c := p.s[p.i]; {
		case c == ' ', c == '\t', c == '\n' && lines:
			p.i++
		case c == '#':
			if end := strings.IndexByte(p.s[p.i:], '\n'); end >= 0 {
				p.i += end
			} else {
				p.i = len(p.s)
			}
		default:
			return
		}
	}
}

func (p *parser) table(root map[string]any) (map[string]any, error) {
	list := p.take("[")
	path, err := p.key()
	if err != nil {
		return nil, err
	}
	if !p.take("]") || list && !p.take("]") {
		return nil, errors.New("a table without its end")
	}
	last := path[len(path)-1]
	at, err := inside(root, path[:len(path)-1])
	if err != nil {
		return nil, err
	}
	if !list {
		return inside(at, []string{last})
	}
	tables, ok := at[last].([]any)
	if at[last] != nil && !ok {
		return nil, fmt.Errorf("%q is set twice", last)
	}
	next := map[string]any{}
	at[last] = append(tables, next)
	return next, nil
}

// inside goes down into the tables of path and makes the missing ones.
func inside(at map[string]any, path []string) (map[string]any, error) {
	for _, name := range path {
		if list, ok := at[name].([]any); ok && len(list) > 0 {
			if last, ok := list[len(list)-1].(map[string]any); ok {
				at = last
				continue
			}
		}
		switch next := at[name].(type) {
		case nil:
			made := map[string]any{}
			at[name] = made
			at = made
		case map[string]any:
			at = next
		default:
			return nil, fmt.Errorf("%q is not a table", name)
		}
	}
	return at, nil
}

func (p *parser) pair(at map[string]any) error {
	path, err := p.key()
	if err != nil {
		return err
	}
	if !p.take("=") {
		return errors.New("a name without a value")
	}
	p.blank(false)
	value, err := p.value()
	if err != nil {
		return err
	}
	if at, err = inside(at, path[:len(path)-1]); err != nil {
		return err
	}
	last := path[len(path)-1]
	if _, twice := at[last]; twice {
		return fmt.Errorf("%q is set twice", last)
	}
	at[last] = value
	return nil
}

// key reads a dotted name and the spaces around it.
func (p *parser) key() (path []string, err error) {
	for {
		p.blank(false)
		var part string
		if p.i < len(p.s) && (p.s[p.i] == '"' || p.s[p.i] == '\'') {
			if part, err = p.text(); err != nil {
				return nil, err
			}
		} else if part = p.word(func(c byte) bool { return c == '_' || c == '-' }); part == "" {
			return nil, errors.New("no name")
		}
		path = append(path, part)
		p.blank(false)
		if !p.take(".") {
			return path, nil
		}
	}
}

func (p *parser) word(also func(byte) bool) string {
	start := p.i
	for p.i < len(p.s) {
		c := p.s[p.i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && !also(c) {
			break
		}
		p.i++
	}
	return p.s[start:p.i]
}

func (p *parser) value() (any, error) {
	switch {
	case p.i == len(p.s):
		return nil, errors.New("no value")
	case p.s[p.i] == '"', p.s[p.i] == '\'':
		return p.text()
	case p.take("["):
		list := []any{}
		for {
			p.blank(true)
			if p.take("]") {
				return list, nil
			}
			v, err := p.value()
			if err != nil {
				return nil, err
			}
			list = append(list, v)
			p.blank(true)
			if !p.take(",") && !strings.HasPrefix(p.s[p.i:], "]") {
				return nil, errors.New("a list without its end")
			}
		}
	case p.take("{"):
		table := map[string]any{}
		for {
			p.blank(true)
			if p.take("}") {
				return table, nil
			}
			if err := p.pair(table); err != nil {
				return nil, err
			}
			p.blank(true)
			if !p.take(",") && !strings.HasPrefix(p.s[p.i:], "}") {
				return nil, errors.New("a table without its end")
			}
		}
	}
	switch word := p.word(func(c byte) bool { return strings.IndexByte("_-+.:", c) >= 0 }); {
	case word == "":
		return nil, errors.New("no value")
	case word == "true", word == "false":
		return word == "true", nil
	case strings.IndexByte("0123456789+-in", word[0]) < 0:
		return nil, errors.New("a word without quotes")
	default:
		return Bare(word), nil
	}
}

// text reads a string in one of the four forms.
func (p *parser) text() (string, error) {
	quote := p.s[p.i : p.i+1]
	long := p.take(strings.Repeat(quote, 3))
	if long {
		quote = strings.Repeat(quote, 3)
		p.take("\n")
	} else {
		p.i++
	}
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case p.take(quote):
			// Up to two more quotes belong to the text of the long form.
			for n := 0; long && n < 2 && p.take(quote[:1]); n++ {
				b.WriteByte(quote[0])
			}
			return b.String(), nil
		case c == '\n' && !long:
			return "", errors.New("a string without its end")
		case c == '\\' && quote[0] == '"':
			p.i++
			if err := p.escape(&b, long); err != nil {
				return "", err
			}
		default:
			b.WriteByte(c)
			p.i++
		}
	}
	return "", errors.New("a string without its end")
}

var escapes = map[byte]string{'b': "\b", 't': "\t", 'n': "\n", 'f': "\f", 'r': "\r", 'e': "\x1b", '"': `"`, '\\': `\`}

func (p *parser) escape(b *strings.Builder, long bool) error {
	if p.i == len(p.s) {
		return errors.New("a string without its end")
	}
	c := p.s[p.i]
	if long && (c == ' ' || c == '\t' || c == '\n') {
		rest := strings.TrimLeft(p.s[p.i:], " \t")
		if !strings.HasPrefix(rest, "\n") {
			return errors.New("an unknown escape")
		}
		p.i = len(p.s) - len(strings.TrimLeft(rest, " \t\n"))
		return nil
	}
	p.i++
	if text, ok := escapes[c]; ok {
		b.WriteString(text)
		return nil
	}
	digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[c]
	if digits == 0 || p.i+digits > len(p.s) {
		return errors.New("an unknown escape")
	}
	n, err := strconv.ParseUint(p.s[p.i:p.i+digits], 16, 32)
	if err != nil || !utf8.ValidRune(rune(n)) {
		return errors.New("an unknown escape")
	}
	p.i += digits
	b.WriteRune(rune(n))
	return nil
}
