package archconform

import "strings"

type pyBinding struct {
	at       int
	explicit bool
}

type pyModuleStmt struct {
	span     pyArgument
	imported *pyImportStmt
	value    pyArgument
	targets  []string
	op       byte
}

type pyModuleFacts struct {
	statements []pyModuleStmt // unconditional statements in source order
	bindings   map[string][]pyBinding
}

type pyBindingScope struct {
	width   int
	globals map[string]bool
	writes  map[string][]pyBinding
}

func (s *pyBindingScope) add(name string, binding pyBinding) {
	if s.writes == nil {
		s.writes = map[string][]pyBinding{}
	}
	s.writes[name] = append(s.writes[name], binding)
}

func (a pyAlias) binding() string {
	if a.as != "" {
		return a.as
	}
	name, _, _ := strings.Cut(a.name, ".")
	return name
}

func pyWordAt(src string, tokens []pyToken, i int) string {
	if i < len(tokens) && tokens[i].kind == pyWord {
		return tokens[i].text(src)
	}
	return ""
}

// pyParts splits a span on separators at its own delimiter depth. An empty
// part before a separator is visible to callers, while a trailing separator
// ends the list.
func pyParts(tokens []pyToken, span pyArgument, separator byte) func(func(pyArgument) bool) {
	return func(yield func(pyArgument) bool) {
		for i := span.start; i < span.end; i = pyNext(tokens, i) {
			if tokens[i].kind == separator {
				if !yield(pyArgument{span.start, i}) {
					return
				}
				span.start = i + 1
			}
		}
		if span.start < span.end {
			yield(span)
		}
	}
}

func pyFindToken(tokens []pyToken, span pyArgument, kind byte) int {
	for i := span.start; i < span.end; i = pyNext(tokens, i) {
		if tokens[i].kind == kind {
			return i
		}
	}
	return span.end
}

// pyScanModule follows module-level suites, treating their bindings as
// possible writes. Function and class scopes contribute only writes to
// names declared global within that scope.
func pyScanModule(src string, tokens []pyToken, imports []pyImportStmt) pyModuleFacts {
	facts := pyModuleFacts{bindings: map[string][]pyBinding{}}
	scopes := []pyBindingScope{{width: -1, writes: facts.bindings}}
	closeScope := func() {
		scope := scopes[len(scopes)-1]
		for name := range scope.globals {
			facts.bindings[name] = append(facts.bindings[name], scope.writes[name]...)
		}
		scopes = scopes[:len(scopes)-1]
	}
	importAt := 0
	record := func(span pyArgument, top, header bool) {
		if span.empty() {
			return
		}
		scope := &scopes[len(scopes)-1]
		if pyWordAt(src, tokens, span.start) == "global" {
			if len(scopes) > 1 {
				for i := span.start + 1; i < span.end; i++ {
					if name := pyWordAt(src, tokens, i); name != "" {
						if scope.globals == nil {
							scope.globals = map[string]bool{}
						}
						scope.globals[name] = true
					}
				}
			}
			return
		}
		for importAt < len(imports) && imports[importAt].at < span.start {
			importAt++
		}
		var imported *pyImportStmt
		if importAt < len(imports) && imports[importAt].at < span.end {
			imported = &imports[importAt]
		}
		stmt := pyInspectStatement(src, tokens, span, imported, header, func(name string, at int, explicit bool) {
			scope.add(name, pyBinding{at, top && explicit})
		})
		if top {
			facts.statements = append(facts.statements, stmt)
		}
	}
	offset := pySourceStart(src)
	for start := 0; start < len(tokens); {
		end := pyLineEnd(tokens, start)
		if start < end {
			width, _ := pyIndentation(src[offset:tokens[start].start])
			for width <= scopes[len(scopes)-1].width {
				closeScope()
			}
			body := start
			if colon := pySuiteColon(src, tokens, start, end); colon >= 0 {
				head := start
				if pyWordAt(src, tokens, head) == "async" {
					head++
				}
				switch pyWordAt(src, tokens, head) {
				case "def", "class":
					if name := pyWordAt(src, tokens, head+1); name != "" {
						scope := &scopes[len(scopes)-1]
						scope.add(name, pyBinding{start, width == 0})
					}
					scopes = append(scopes, pyBindingScope{width: width})
				default:
					record(pyArgument{head, colon}, false, true)
				}
				body = colon + 1
			}
			for span := range pyParts(tokens, pyArgument{body, end}, ';') {
				record(span, width == 0 && body == start, false)
			}
		}
		if end < len(tokens) {
			offset = tokens[end].end
		}
		start = end + 1
	}
	for len(scopes) > 1 {
		closeScope()
	}
	return facts
}

func pyInspectStatement(src string, tokens []pyToken, span pyArgument, imported *pyImportStmt, header bool, bind func(string, int, bool)) pyModuleStmt {
	stmt := pyModuleStmt{span: span, imported: imported}
	if imported != nil {
		for _, alias := range imported.names {
			bind(alias.binding(), imported.at, alias.name != "*")
		}
		return stmt
	}
	start, end := span.start, span.end
	possible := func(target pyArgument) {
		pyTargetNames(src, tokens, target, func(name string) { bind(name, start, false) })
	}
	switch pyWordAt(src, tokens, start) {
	case "for":
		for i := start + 1; i < end; i = pyNext(tokens, i) {
			if pyWordAt(src, tokens, i) == "in" {
				possible(pyArgument{start + 1, i})
				break
			}
		}
	case "with", "except":
		args := pyArgument{start + 1, end}.unwrapped(tokens)
		for arg := range pyParts(tokens, args, ',') {
			for i := arg.start; i+1 < arg.end; i = pyNext(tokens, i) {
				if pyWordAt(src, tokens, i) == "as" {
					possible(pyArgument{i + 1, arg.end})
					break
				}
			}
		}
	case "case":
		if !header {
			break
		}
		// Names in a pattern capture values except dotted references,
		// class names, attribute selectors and the wildcard.
		patternEnd := end
		for i := start + 1; i < end; i = pyNext(tokens, i) {
			if pyWordAt(src, tokens, i) == "if" {
				patternEnd = i
				break
			}
		}
		for i := start + 1; i < patternEnd; i++ {
			name := pyWordAt(src, tokens, i)
			if name == "" || name == "_" || pyKeyword[name] || tokens[i-1].kind == '.' {
				continue
			}
			if i+1 == patternEnd || !strings.ContainsRune(".(=:", rune(tokens[i+1].kind)) {
				bind(name, start, false)
			}
		}
	case "del":
		possible(pyArgument{start + 1, end})
	case "type":
		if name := pyWordAt(src, tokens, start+1); name != "" && start+2 < end &&
			(tokens[start+2].kind == '=' || tokens[start+2].kind == '[' && pyNext(tokens, start+2) < end &&
				tokens[pyNext(tokens, start+2)].kind == '=') {
			bind(name, start, true)
			return stmt
		}
	}
	// Inspect named expressions at any delimiter depth. Keyword
	// arguments and comparisons do not bind names.
	for i := start; i+2 < end; i++ {
		if tokens[i].kind == pyWord && tokens[i+1].kind == ':' && tokens[i+2].kind == '=' &&
			tokens[i+1].end == tokens[i+2].start {
			bind(tokens[i].text(src), start, false)
		}
	}
	targetStart := start
	for i := start; i < end; i = pyNext(tokens, i) {
		targetEnd, op := pyAssignment(tokens, i, span)
		if op == 0 || targetEnd <= targetStart {
			continue
		}
		target := pyArgument{targetStart, targetEnd}
		if op == '=' && targetStart == start {
			target.end = pyFindToken(tokens, target, ':')
		}
		target = target.unwrapped(tokens)
		if target.end-target.start == 1 && tokens[target.start].kind == pyWord && !pyKeyword[tokens[target.start].text(src)] {
			name := tokens[target.start].text(src)
			bind(name, start, op == '=')
			stmt.targets = append(stmt.targets, name)
		} else {
			possible(target)
		}
		stmt.value, stmt.op = pyArgument{i + 1, end}, op
		if op != '=' {
			return stmt
		}
		targetStart = i + 1
	}
	if stmt.op == 0 {
		if colon := pyFindToken(tokens, span, ':'); colon < end {
			target := pyArgument{start, colon}.unwrapped(tokens)
			if name := pyWordAt(src, tokens, target.start); target.end-target.start == 1 && name != "" && !pyKeyword[name] {
				bind(name, start, false) // annotation without a value
			}
		}
	}
	return stmt
}

func pyAssignment(tokens []pyToken, at int, span pyArgument) (int, byte) {
	if tokens[at].kind != '=' || at == span.start || pyEquals(tokens, at, span.end) {
		return at, 0
	}
	prev := tokens[at-1]
	if prev.end == tokens[at].start {
		switch prev.kind {
		case '=', '!', ':':
			return at, 0
		case '<', '>':
			if at-2 >= span.start && tokens[at-2].kind == prev.kind && tokens[at-2].end == prev.start {
				return at - 2, prev.kind
			}
			return at, 0
		case '/', '*':
			if at-2 >= span.start && tokens[at-2].kind == prev.kind && tokens[at-2].end == prev.start {
				return at - 2, prev.kind
			}
			return at - 1, prev.kind
		case '+', '-', '%', '@', '&', '|', '^':
			return at - 1, prev.kind
		}
	}
	return at, '='
}

func pyTargetNames(src string, tokens []pyToken, target pyArgument, add func(string)) {
	pending := []pyArgument{target}
	for len(pending) > 0 {
		a := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for !a.empty() && (tokens[a.start].kind == '*' ||
			(tokens[a.start].kind == '(' || tokens[a.start].kind == '[') && tokens[a.start].match == a.end-1) {
			if tokens[a.start].kind != '*' {
				a.end--
			}
			a.start++
		}
		for part := range pyParts(tokens, a, ',') {
			if part == a {
				if part.end-part.start == 1 {
					if name := pyWordAt(src, tokens, part.start); name != "" && !pyKeyword[name] {
						add(name)
					}
				}
			} else {
				pending = append(pending, part)
			}
		}
	}
}

// pyCall separates the outermost call's function and argument list. The
// caller checks which arguments and callees are meaningful to the resolver.
func pyCall(tokens []pyToken, a pyArgument) (fn, args pyArgument, ok bool) {
	a = a.unwrapped(tokens)
	for i := a.start; i < a.end; i = pyNext(tokens, i) {
		if i != a.start && tokens[i].kind == '(' && tokens[i].match == a.end-1 {
			return pyArgument{a.start, i}, pyArgument{i + 1, a.end - 1}, true
		}
	}
	return fn, args, false
}

// pyEquals recognizes the two adjacent tokens of an equality operator.
func pyEquals(tokens []pyToken, at, end int) bool {
	return at+1 < end && tokens[at+1].kind == '=' && tokens[at].end == tokens[at+1].start
}

func pyQualifiedName(src string, tokens []pyToken, expr pyArgument, aliases map[string]string) string {
	expr = expr.unwrapped(tokens)
	if expr.empty() {
		return ""
	}
	name := aliases[pyWordAt(src, tokens, expr.start)]
	if name == "" || (expr.end-expr.start)%2 == 0 {
		return ""
	}
	if expr.end-expr.start == 1 {
		return name
	}
	var qualified strings.Builder
	qualified.WriteString(name)
	for i := expr.start + 1; i < expr.end; i += 2 {
		attr := pyWordAt(src, tokens, i+1)
		if tokens[i].kind != '.' || attr == "" {
			return ""
		}
		qualified.WriteByte('.')
		qualified.WriteString(attr)
	}
	return qualified.String()
}
