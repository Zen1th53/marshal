package archconform

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

type pyCallable uint8

const (
	pyImportModule pyCallable = iota + 1
	pyBuiltinImport
	pyImportlibModule
	pyBuiltinsModule
)

type pyImportBinding struct {
	kind  pyCallable
	at    int
	suite int
	proof bool
}

func (s *Snapshot) pyDynamicSites(file, src string, tokens []pyToken, stmts []pyImportStmt, changes []pyPathChange, facts *FileFacts) {
	if !strings.Contains(src, "import_module") && !strings.Contains(src, "__import__") {
		return
	}
	suites := pySuites(src, tokens)
	bindings, writes := s.pyImportBindings(file, src, tokens, stmts, suites, changes)
	for i, token := range tokens {
		if token.kind != '(' || i == 0 || tokens[i-1].kind != pyWord {
			continue
		}
		if i >= 2 && tokens[i-2].kind == pyWord {
			switch tokens[i-2].text(src) {
			case "class", "def":
				continue
			}
		}
		callee := tokens[i-1].text(src)
		start, kind, proven := i-1, pyCallable(0), false
		if i >= 2 && tokens[i-2].kind == '.' {
			if i < 3 || tokens[i-3].kind != pyWord || i >= 4 && tokens[i-4].kind == '.' {
				continue
			}
			start = i - 3
			base := tokens[start].text(src)
			b := bindings[base]
			switch {
			case callee == "import_module" && (b.kind == pyImportlibModule || base == "importlib" && b.kind == 0):
				kind = pyImportModule
			case callee == "__import__" && (b.kind == pyBuiltinsModule || base == "builtins" && b.kind == 0):
				kind = pyBuiltinImport
			}
			proven = b.visible(start, suites[start]) && !writes[base]
		} else {
			b := bindings[callee]
			if b.kind == pyImportModule || b.kind == pyBuiltinImport {
				kind, proven = b.kind, b.visible(start, suites[start]) && !writes[callee]
			}
		}
		if kind != 0 {
			s.pyCallSite(file, src, tokens, i, tokens[start].line, callee, kind, proven, writes["globals"], changes, facts)
		}
	}
}

func (b pyImportBinding) visible(at, suite int) bool {
	return b.proof && at > b.at && (b.suite == 0 || b.suite == suite)
}

func (s *Snapshot) pyImportBindings(file, src string, tokens []pyToken, stmts []pyImportStmt, suites []int, changes []pyPathChange) (map[string]pyImportBinding, map[string]bool) {
	bindings := map[string]pyImportBinding{"__import__": {kind: pyBuiltinImport, at: -1, proof: true}}
	writes := map[string]bool{}
	for _, stmt := range stmts {
		for _, a := range stmt.names {
			if a.name == "*" {
				// Star imports can replace any unqualified callable or receiver.
				writes["*"] = true
				continue
			}
			name, _, _ := strings.Cut(a.name, ".")
			if a.as != "" {
				name = a.as
			}
			var kind pyCallable
			var module string
			switch {
			case !stmt.from && a.name == "importlib":
				kind, module = pyImportlibModule, "importlib"
			case !stmt.from && a.name == "builtins":
				kind, module = pyBuiltinsModule, "builtins"
			case stmt.level == 0 && stmt.module == "importlib" && a.name == "import_module":
				kind, module = pyImportModule, "importlib"
			case stmt.level == 0 && stmt.module == "builtins" && a.name == "__import__":
				kind, module = pyBuiltinImport, "builtins"
			}
			if kind == 0 {
				writes[name] = true
				continue
			}
			// Multiple imports of the same callable are harmless only if
			// one unconditional binding occurs before the call.
			previous := bindings[name]
			if previous.kind != 0 && previous.kind != kind {
				writes[name] = true
			}
			if previous.kind == 0 || !previous.proof || previous.suite != 0 {
				bindings[name] = pyImportBinding{kind: kind, at: stmt.at, suite: suites[stmt.at], proof: s.pyAbsolute(file, module, changes, stmt.line).external}
			}
		}
	}
	// Track common rebinding operations. The file can prove import identity
	// only until it introduces a potentially competing binding.
	for i, token := range tokens {
		if token.kind != pyWord {
			continue
		}
		word := token.text(src)
		if word == "def" || word == "lambda" {
			pyParameterBindings(src, tokens, i, writes)
		}
		if bindings[word].kind == 0 && word != "globals" && word != "import_module" && word != "__import__" {
			continue
		}
		var prev string
		if i > 0 {
			prev = tokens[i-1].text(src)
		}
		var next, after byte
		if i+1 < len(tokens) {
			next = tokens[i+1].kind
		}
		if i+2 < len(tokens) {
			after = tokens[i+2].kind
		}
		switch {
		case prev == "def" || prev == "class" || prev == "del" || prev == "for",
			!token.nested && next == '=' && after != '=',
			next == ':' && after == '=',
			strings.ContainsRune("+-*/%@&|^", rune(next)) && after == '=':
			writes[word] = true
			if i > 1 && prev == "." {
				writes[tokens[i-2].text(src)] = true
			}
		}
	}
	if writes["*"] {
		for name := range bindings {
			writes[name] = true
		}
	}
	return bindings, writes
}

func pyParameterBindings(src string, tokens []pyToken, at int, writes map[string]bool) {
	start, end := at+1, len(tokens)
	if tokens[at].text(src) == "def" {
		start++ // skip the function name
		if start < end && tokens[start].kind == '[' {
			start = tokens[start].match + 1
		}
		if start >= end || tokens[start].kind != '(' {
			return
		}
		end = tokens[start].match
		start++
	}
	expect := true
	for i := start; i < end; i++ {
		token := tokens[i]
		if end == len(tokens) && (token.kind == ':' || token.kind == '\n') {
			return
		}
		if expect && token.kind == pyWord {
			writes[token.text(src)] = true
			expect = false
		}
		if token.kind == ',' {
			expect = true
		}
		if token.match != 0 {
			i = token.match
		}
	}
}

// pySuites associates tokens with their lexical suite. Conditional and
// nested imports only prove a binding for later calls in the same suite.
func pySuites(src string, tokens []pyToken) []int {
	type indent struct{ width, id int }
	stack := []indent{{}}
	suites := make([]int, len(tokens))
	newLine, id, next := true, 0, 0
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.kind == '\n' {
			newLine = true
			continue
		}
		if newLine {
			j := t.start
			for j > 0 && (src[j-1] == ' ' || src[j-1] == '\t' || src[j-1] == '\f') {
				j--
			}
			width := 0
			for ; j < t.start; j++ {
				switch src[j] {
				case '\t':
					width = (width/8 + 1) * 8
				case '\f':
					width = 0
				default:
					width++
				}
			}
			for stack[len(stack)-1].width > width {
				stack = stack[:len(stack)-1]
			}
			if stack[len(stack)-1].width < width {
				next++
				stack = append(stack, indent{width, next})
			}
			id = stack[len(stack)-1].id
			newLine = false
		}
		end := i
		if t.match != 0 {
			end = t.match
		}
		for j := i; j <= end; j++ {
			suites[j] = id
		}
		i = end
		if t.kind == ':' {
			next++
			id = next
		}
	}
	return suites
}

type pyArgument struct{ start, end int }

func (a pyArgument) empty() bool { return a.start == a.end }

var pyImportModuleParams = []string{"name", "package"}
var pyBuiltinImportParams = []string{"name", "globals", "locals", "fromlist", "level"}

func pyCallArguments(src string, tokens []pyToken, start int, keys []string) ([5]pyArgument, bool) {
	var args [5]pyArgument
	position, named := 0, false
	end := tokens[start].match
	for i := start + 1; i < end; {
		a := pyArgument{start: i}
		for i < end && tokens[i].kind != ',' {
			if tokens[i].match != 0 {
				i = tokens[i].match
			}
			i++
		}
		a.end = i
		i++
		if a.empty() || tokens[a.start].kind == '*' {
			return args, false
		}
		key := position
		if a.end-a.start >= 2 && tokens[a.start].kind == pyWord && tokens[a.start+1].kind == '=' &&
			(a.end-a.start == 2 || tokens[a.start+2].kind != '=') {
			named = true
			key = -1
			for k, name := range keys {
				if tokens[a.start].text(src) == name {
					key = k
					break
				}
			}
			a.start += 2
		} else {
			if named {
				return args, false
			}
			position++
		}
		if key < 0 || key >= len(keys) || !args[key].empty() || a.empty() {
			return args, false
		}
		args[key] = a
	}
	return args, true
}

func (s *Snapshot) pyCallSite(file, src string, tokens []pyToken, at, line int, callee string, kind pyCallable, proven, shadowGlobals bool, changes []pyPathChange, facts *FileFacts) {
	keys := pyImportModuleParams
	if kind == pyBuiltinImport {
		keys = pyBuiltinImportParams
	}
	args, bound := pyCallArguments(src, tokens, at, keys)
	name, literal := pyArgumentString(src, tokens, args[0])
	unknown := func() {
		spec := name
		if spec == "" {
			arg := args[0]
			if arg.empty() {
				arg = pyArgument{at + 1, tokens[at].match}
			}
			excerpt := "..."
			if !arg.empty() {
				excerpt = pyShort(src[tokens[arg.start].start:tokens[arg.end-1].end])
			}
			spec = callee + "(" + excerpt + ")"
		}
		facts.Imports = append(facts.Imports, Import{Line: line, Spec: spec, Unknown: ReasonDynamicImport})
	}
	if !proven || !bound || !literal {
		unknown()
		return
	}
	if kind == pyImportModule {
		if strings.HasPrefix(name, ".") {
			pkg, ok := pyArgumentString(src, tokens, args[1])
			absolute, resolved := pyModuleInPackage(name, pkg)
			if !ok || !resolved {
				unknown()
				return
			}
			name = absolute
		}
		if !pyModuleName(name) {
			unknown()
			return
		}
		facts.Imports = append(facts.Imports, s.pyAbsolute(file, name, changes, line).site(line, name))
		return
	}
	level, ok := pyArgumentLevel(src, tokens, args[4])
	from, listKnown := pyArgumentFromlist(src, tokens, args[3])
	if !ok || !listKnown || !pyModuleName(name) && (level == 0 || name != "") {
		unknown()
		return
	}
	var module pyModule
	if level > 0 {
		globals := args[1]
		if shadowGlobals || globals.end-globals.start != 3 || tokens[globals.start].text(src) != "globals" ||
			tokens[globals.start+1].kind != '(' || tokens[globals.start+2].kind != ')' {
			unknown()
			return
		}
		module = s.pyRelative(file, level, name)
	} else {
		module = s.pyAbsolute(file, name, changes, line)
	}
	s.pyFromModule(file, module, "", name, from, false, line, facts)
}

func pyModuleInPackage(name, pkg string) (string, bool) {
	if !pyModuleName(pkg) {
		return "", false
	}
	rest := strings.TrimLeft(name, ".")
	for i := 1; i < len(name)-len(rest); i++ {
		dot := strings.LastIndexByte(pkg, '.')
		if dot < 0 {
			return "", false
		}
		pkg = pkg[:dot]
	}
	if rest != "" {
		return pkg + "." + rest, true
	}
	return pkg, true
}

func pyModuleName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "/\\\x00\r\n") &&
		name[0] != '.' && name[len(name)-1] != '.' && !strings.Contains(name, "..")
}

func pyArgumentLevel(src string, tokens []pyToken, a pyArgument) (int, bool) {
	if a.empty() {
		return 0, true
	}
	a = a.unwrapped(tokens)
	if a.end-a.start != 1 {
		return 0, false
	}
	switch tokens[a.start].text(src) {
	case "True":
		return 1, true
	case "False":
		return 0, true
	}
	if tokens[a.start].kind != pyNumber {
		return 0, false
	}
	level, err := strconv.ParseUint(tokens[a.start].text(src), 0, 31)
	if err != nil || level > uint64(len(src)) {
		return 0, false
	}
	return int(level), true
}

func (a pyArgument) unwrapped(tokens []pyToken) pyArgument {
	for a.end-a.start > 2 && tokens[a.start].kind == '(' && tokens[a.start].match == a.end-1 {
		a.start++
		a.end--
	}
	return a
}

func pyArgumentFromlist(src string, tokens []pyToken, a pyArgument) ([]string, bool) {
	if a.empty() || a.end-a.start == 1 && tokens[a.start].text(src) == "None" {
		return nil, true
	}
	if a.end-a.start < 2 || tokens[a.start].match != a.end-1 {
		return nil, false
	}
	kind := tokens[a.start].kind
	if kind != '[' && kind != '(' {
		return nil, false
	}
	var names []string
	start := a.start + 1
	tuple := false
	for i := start; i < a.end; i++ {
		if tokens[i].kind != ',' && i != a.end-1 {
			if tokens[i].match != 0 {
				i = tokens[i].match
			}
			continue
		}
		tuple = tuple || tokens[i].kind == ','
		if start != i {
			name, ok := pyArgumentString(src, tokens, pyArgument{start, i})
			if !ok || !pyModuleName(name) || name == "*" {
				return nil, false
			}
			names = append(names, name)
		}
		start = i + 1
	}
	return names, kind != '(' || len(names) == 0 || tuple
}

func pyArgumentString(src string, tokens []pyToken, a pyArgument) (string, bool) {
	a = a.unwrapped(tokens)
	if a.empty() || tokens[a.start].kind != pyString {
		return "", false
	}
	for _, t := range tokens[a.start:a.end] {
		if t.kind != pyString {
			return "", false
		}
	}
	var out strings.Builder
	for _, t := range tokens[a.start:a.end] {
		if !pyDecodeString(t.text(src), &out) {
			return "", false
		}
	}
	return out.String(), true
}

func pyDecodeString(raw string, out *strings.Builder) bool {
	start := strings.IndexAny(raw, "\"'")
	prefix := strings.ToLower(raw[:start])
	if prefix == "b" || prefix == "rb" || prefix == "br" {
		return false
	}
	q := 1
	if strings.HasPrefix(raw[start:], strings.Repeat(raw[start:start+1], 3)) {
		q = 3
	}
	body := raw[start+q : len(raw)-q]
	if prefix == "r" || !strings.ContainsRune(body, '\\') {
		out.WriteString(body)
		return true
	}
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' {
			out.WriteByte(c)
			continue
		}
		i++
		switch body[i] {
		case '\n':
		case '\r':
			if i+1 < len(body) && body[i+1] == '\n' {
				i++
			}
		case '\\', '\'', '"':
			out.WriteByte(body[i])
		case 'x', 'u', 'U':
			width := map[byte]int{'x': 2, 'u': 4, 'U': 8}[body[i]]
			if i+width >= len(body) {
				return false
			}
			value, err := strconv.ParseUint(body[i+1:i+width+1], 16, 32)
			if err != nil || !utf8.ValidRune(rune(value)) || value > utf8.MaxRune {
				return false
			}
			out.WriteRune(rune(value))
			i += width
		default:
			return false
		}
	}
	return true
}

// Bound the original source before normalizing it so nested expressions
// cannot make diagnostic excerpts allocate repeatedly over the same text.
func pyShort(text string) string {
	const limit = 57
	suffix := ""
	if len(text) > limit {
		end := limit
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text, suffix = text[:end], "..."
	}
	return strings.Join(strings.Fields(text), " ") + suffix
}
