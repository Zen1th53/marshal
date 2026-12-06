package archconform

import (
	"regexp"
	"strings"
)

// pyImportCall matches a call of the import machinery by name:
// importlib.import_module(...), import_module(...), __import__(...).
var pyImportCall = regexp.MustCompile(`\b(import_module|__import__)\s*\(`)

// pyDynamicSites records imports made by calling the import machinery. A
// call whose first argument is a string literal names its module and is
// resolved like "import <name>"; a relative name is resolved against a
// literal package argument. Any other call computes its module at run time
// and is an unknown site.
func (s *Snapshot) pyDynamicSites(file, text, masked string, facts *FileFacts) {
	if !strings.Contains(masked, "import_module") && !strings.Contains(masked, "__import__") {
		return
	}
	if strings.Contains(text, "\\\n") || strings.Contains(text, "\\\r\n") {
		// Joined lines moved their breaks: read the calls at the text's own
		// offsets.
		masked, _ = maskPython(text)
	}
	at, line := 0, 1
	for _, m := range pyImportCall.FindAllStringSubmatchIndex(masked, -1) {
		if strings.HasSuffix(strings.TrimRight(masked[:m[0]], " \t"), "def") {
			continue // the definition of a function by that name
		}
		ln := lineAt(masked, m[0], &at, &line)
		args := pyCallArgs(text, masked, m[1])
		name, literal := "", false
		if len(args) > 0 {
			name, literal = pyStringLiteral(args[0])
		}
		if !literal || name == "" {
			spec := text[m[2]:m[3]] + "(...)"
			if len(args) > 0 {
				spec = text[m[2]:m[3]] + "(" + pyShort(args[0]) + ")"
			}
			facts.Imports = append(facts.Imports, Import{Line: ln, Spec: spec, Unknown: ReasonDynamicImport})
			continue
		}
		if strings.HasPrefix(name, ".") {
			pkg, ok := "", false
			if len(args) > 1 {
				pkg, ok = pyStringLiteral(args[1])
			}
			dots := len(name) - len(strings.TrimLeft(name, "."))
			parts := strings.Split(pkg, ".")
			if !ok || pkg == "" || dots > len(parts) {
				facts.Imports = append(facts.Imports, Import{Line: ln, Spec: name, Unknown: ReasonDynamicImport})
				continue
			}
			base := strings.Join(parts[:len(parts)-dots+1], ".")
			if name = name[dots:]; name == "" {
				name = base
			} else {
				name = base + "." + name
			}
		}
		if !pyName.MatchString(name) || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
			// A literal that is no module name: Python raises at run time.
			facts.Imports = append(facts.Imports, Import{Line: ln, Spec: name, External: true})
			continue
		}
		site := Import{Line: ln, Spec: name}
		s.pyResolveAbsolute(file, name, &site)
		facts.Imports = append(facts.Imports, site)
	}
}

// pyCallArgs splits the positional and keyword arguments of the call whose
// "(" ends just before open, as source text. It returns nil when the call
// never closes.
func pyCallArgs(text, masked string, open int) []string {
	var args []string
	depth, start := 0, open
	for i := open; i < len(masked); i++ {
		switch masked[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				if a := strings.TrimSpace(text[start:i]); a != "" {
					args = append(args, a)
				}
				return args
			}
			depth--
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(text[start:i]))
				start = i + 1
			}
		}
	}
	return nil
}

// pyStringLiteral reads an argument that is one string constant: one or
// more adjacent plain or raw string literals, with no escape sequence.
// Byte strings and f-strings are not str constants.
func pyStringLiteral(arg string) (string, bool) {
	var out strings.Builder
	rest := strings.TrimSpace(arg)
	if rest == "" {
		return "", false
	}
	for rest != "" {
		i := 0
		for i < len(rest) && i < 2 && strings.ContainsRune("rRuU", rune(rest[i])) {
			i++
		}
		if i >= len(rest) || (rest[i] != '\'' && rest[i] != '"') {
			return "", false
		}
		quote := rest[i : i+1]
		if strings.HasPrefix(rest[i:], strings.Repeat(quote, 3)) {
			quote = strings.Repeat(quote, 3)
		}
		body := rest[i+len(quote):]
		end := strings.Index(body, quote)
		if end < 0 || strings.ContainsAny(body[:end], "\\\n") {
			return "", false
		}
		out.WriteString(body[:end])
		rest = strings.TrimSpace(body[end+len(quote):])
	}
	return out.String(), true
}

// pyShort is an argument as a one-line excerpt for a report.
func pyShort(arg string) string {
	arg = strings.Join(strings.Fields(arg), " ")
	if len(arg) > 60 {
		arg = arg[:57] + "..."
	}
	return arg
}
