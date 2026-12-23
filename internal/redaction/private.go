package redaction

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"strings"
)

var (
	sensitiveFlagName = regexp.MustCompile(`(?i)^(?:[a-z0-9]+[-_])*(?:token|email|e[-_]?mail|password|passwd|passphrase|secret|api[-_]?key|apikey|access[-_]?key|private[-_]?key|auth|credentials?|cookie|bearer)(?:[-_][a-z0-9]+)*$`)
	// An absolute home path starts the text or follows whitespace, a quote,
	// =, :, (, [ or a comma; the preceding character is part of the match and is re-emitted.
	privateHome    = regexp.MustCompile(`(?:^|[\s"'\x60=:(\[,])/(?:Users|home)/[A-Za-z0-9_.@%+~-]+`)
	privateHomeEsc = regexp.MustCompile(`(?:^|[\s"'\x60=:(\[,])\\/(?:Users|home)\\/[A-Za-z0-9_.@%+~-]+`)
	privateEmail   = regexp.MustCompile(`[\pL\pN._%+-]+@[\pL\pN-]+(?:\.[\pL\pN-]+)*\.\pL{2,}`)
)

// MaskEmails removes email addresses from owner-facing values whose other
// text must stay visible.
func MaskEmails(text string) string { return privateEmail.ReplaceAllString(text, "<email>") }

const flagMarker = "[redacted]"

// Private masks personal values in worker-originated text: values of
// sensitive command-line flags, the home folder, e-mail addresses, and every
// secret RedactAll recognises. It is idempotent: Private(Private(s)) == Private(s).
func Private(text string) string {
	home, _ := os.UserHomeDir()
	return private(text, homes{dir: strings.TrimRight(home, "/")}, 0)
}

// PrivateWithoutHome applies Private's rules without consulting the process
// environment. Standard home paths still match, even in nested JSON strings.
func PrivateWithoutHome(text string) string { return private(text, homes{}, 0) }

// SecretsAndEmails applies Private's rules except the one for home folders, for
// text that a program reads again: its paths keep their meaning. A line of JSON
// stays valid JSON.
func SecretsAndEmails(text string) string { return private(text, homes{keep: true}, 0) }

// homes says what happens to home folders: every standard one and dir are
// masked, or with keep none is.
type homes struct {
	dir  string
	keep bool
}

func private(text string, home homes, depth int) string {
	var out, block strings.Builder
	flush := func() {
		if block.Len() > 0 {
			out.WriteString(maskBlock(block.String(), home))
			block.Reset()
		}
	}
	for _, line := range strings.SplitAfter(text, "\n") {
		if t := strings.TrimSpace(line); depth < 4 && (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) && json.Valid([]byte(t)) {
			flush()
			out.WriteString(privateJSON(line, home, depth))
			continue
		}
		block.WriteString(maskFlags(line))
	}
	flush()
	return out.String()
}

// privateJSON masks each string literal of a valid JSON line, keeping the
// rest of the bytes, so the line stays valid and unchanged when nothing is masked.
func privateJSON(line string, home homes, depth int) string {
	var b strings.Builder
	var stack []byte // open containers; the value after a flag is masked only in '['
	pending := false // the next value belongs to a sensitive key or flag
	for i := 0; i < len(line); {
		if line[i] != '"' {
			switch c := line[i]; c {
			case '[', '{':
				stack = append(stack, c)
			case ']', '}':
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			}
			if !isSpace(line[i]) && line[i] != ',' && line[i] != ':' {
				pending = false
			}
			b.WriteByte(line[i])
			i++
			continue
		}
		j := i + 1
		for j < len(line) && line[j] != '"' {
			if line[j] == '\\' {
				j++
			}
			j++
		}
		j = min(j+1, len(line))
		lit := line[i:j]
		i = j
		var dec string
		if json.Unmarshal([]byte(lit), &dec) != nil {
			b.WriteString(lit)
			continue
		}
		inArray := len(stack) > 0 && stack[len(stack)-1] == '['
		isKey := strings.HasPrefix(strings.TrimLeft(line[j:], " \t\r\n"), ":")
		var m string
		if pending && !isKey && (!inArray || !strings.HasPrefix(dec, "--")) {
			m = maskedValue(dec)
		} else {
			m = private(dec, home, depth+1)
		}
		pending = inArray && isSensitiveFlag(dec) || isKey && keyNamePattern.MatchString(dec)
		if m == dec {
			b.WriteString(lit)
			continue
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(m)
		b.WriteString(strings.TrimSuffix(buf.String(), "\n"))
	}
	return b.String()
}

// isSensitiveFlag reports whether s is exactly a sensitive flag name (-x or --x, no value).
func isSensitiveFlag(s string) bool {
	name := strings.TrimLeft(s, "-")
	d := len(s) - len(name)
	return (d == 2 || d == 1 && len(name) >= 2) && sensitiveFlagName.MatchString(name)
}

func maskBlock(block string, home homes) string {
	// Scrub URL credentials before the email matcher can mask their host
	// and leave the credential prefix behind.
	block = RedactAll(block)
	if home.keep {
		return MaskEmails(block)
	}
	if home.dir != "" {
		block = maskExactHome(block, home.dir)
		block = maskExactHome(block, strings.ReplaceAll(home.dir, "/", `\/`))
	}
	homeRepl := func(m string) string {
		if name := m[strings.LastIndex(m, "/")+1:]; name == "." || name == ".." {
			return m
		}
		if m[0] != '/' && m[0] != '\\' {
			return m[:1] + "~"
		}
		return "~"
	}
	block = privateHomeEsc.ReplaceAllStringFunc(block, homeRepl)
	block = privateHome.ReplaceAllStringFunc(block, homeRepl)
	block = MaskEmails(block)
	return block
}

func maskExactHome(s, home string) string {
	var b strings.Builder
	for {
		k := strings.Index(s, home)
		if k < 0 {
			break
		}
		b.WriteString(s[:k])
		s = s[k+len(home):]
		if s == "" || !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.-", rune(s[0])) {
			b.WriteByte('~')
		} else {
			b.WriteString(home)
		}
	}
	b.WriteString(s)
	return b.String()
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// maskFlags replaces the values of sensitive flags on one line.
func maskFlags(line string) string {
	term := ""
	if body, ok := strings.CutSuffix(line, "\n"); ok {
		line, term = body, "\n"
		if body, ok := strings.CutSuffix(line, "\r"); ok {
			line, term = body, "\r\n"
		}
	}
	var b strings.Builder
	var open byte
	for i := 0; i < len(line); {
		c := line[i]
		if open != 0 {
			if open == '"' && c == '\\' && i+1 < len(line) {
				b.WriteString(line[i : i+2])
				i += 2
				continue
			}
			if c == open {
				open = 0
			}
		} else if c == '"' || c == '`' || (c == '\'' && (i == 0 || isSpace(line[i-1]) || strings.IndexByte("([{=,:;", line[i-1]) >= 0)) {
			open = c
			b.WriteByte(c)
			i++
			continue
		}
		if c != '-' || (i > 0 && !isSpace(line[i-1]) && strings.IndexByte("\"'`([{=,:;|&", line[i-1]) < 0) {
			b.WriteByte(c)
			i++
			continue
		}
		n := i + 1
		if n < len(line) && line[n] == '-' {
			n++
		}
		j := n
		for j < len(line) && (line[j] == '_' || line[j] == '-' || line[j] >= '0' && line[j] <= '9' || line[j]|0x20 >= 'a' && line[j]|0x20 <= 'z') {
			j++
		}
		if j == n || (n == i+1 && j-n < 2) || !sensitiveFlagName.MatchString(line[n:j]) {
			b.WriteString(line[i:n])
			i = n
			continue
		}
		tight := open != 0 && i > 0 && line[i-1] == open
		if j < len(line) && line[j] == '=' {
			e := flagValueEnd(line, j+1, open, tight)
			b.WriteString(line[i : j+1])
			b.WriteString(maskedValue(line[j+1 : e]))
			i = e
			continue
		}
		k := j
		if open != 0 && k < len(line) && line[k] == open {
			k++
			open = 0
		}
		if tight && k > j {
			// A cut or invalid JSON array: ["--token","VALUE" masks the next string.
			if s, e, ok := nextArrayString(line, i-1, k); ok {
				b.WriteString(line[i:s])
				b.WriteString(maskedValue(line[s:e]))
				i, open = e, '"'
				continue
			}
		}
		m := k
		for m < len(line) && (line[m] == ' ' || line[m] == '\t') {
			m++
		}
		if m == k || m == len(line) || strings.HasPrefix(line[m:], "--") {
			b.WriteString(line[i:k])
			i = k
			continue
		}
		e := flagValueEnd(line, m, open, false)
		b.WriteString(line[i:m])
		b.WriteString(maskedValue(line[m:e]))
		i = e
	}
	return b.String() + term
}

// nextArrayString finds the string element after the flag string that opened
// at q and closed before k. The flag must itself be an array element (after
// '[' or ','), never an object value. It returns the bounds of the next
// string's content, which must not start with "--".
func nextArrayString(line string, q, k int) (int, int, bool) {
	p := q
	for p > 0 && isSpace(line[p-1]) {
		p--
	}
	if p == 0 || (line[p-1] != '[' && line[p-1] != ',') {
		return 0, 0, false
	}
	for k < len(line) && isSpace(line[k]) {
		k++
	}
	if k >= len(line) || line[k] != ',' {
		return 0, 0, false
	}
	for k++; k < len(line) && isSpace(line[k]); k++ {
	}
	if k+1 >= len(line) || line[k] != '"' || strings.HasPrefix(line[k+1:], "--") {
		return 0, 0, false
	}
	s := k + 1
	e := s
	for e < len(line) && line[e] != '"' {
		if line[e] == '\\' {
			e++
		}
		e++
	}
	return s, min(e, len(line)), true
}

func maskedValue(v string) string {
	if v == "" || strings.HasPrefix(v, "[REDACTED") || v == flagMarker {
		return v
	}
	return flagMarker
}

// flagValueEnd returns the index where the flag value that starts at i ends.
func flagValueEnd(s string, i int, open byte, tight bool) int {
	var q byte
	for i < len(s) {
		c := s[i]
		if q != 0 {
			if q == '"' && c == '\\' {
				i += 2
				continue
			}
			if c == q {
				q = 0
			}
			i++
			continue
		}
		switch {
		case c == '\\':
			i += 2
			continue
		case open == '\'' && strings.HasPrefix(s[i:], `'\''`):
			i += 4
			continue
		case open != 0 && c == open:
			return i
		case !tight && (isSpace(c) || strings.IndexByte(")}>|;&", c) >= 0):
			return i
		case c == '"' || c == '\'':
			q = c
		}
		i++
	}
	return len(s)
}
