package archconform

import "strings"

type pyAlias struct {
	name string
	as   string
}

type pyImportStmt struct {
	at, line int
	module   string
	level    int
	from     bool
	names    []pyAlias
}

type pyStatementReader struct {
	src    string
	tokens []pyToken
	at     int
}

func (r *pyStatementReader) kind() byte {
	if r.at >= len(r.tokens) {
		return 0
	}
	return r.tokens[r.at].kind
}

func (r *pyStatementReader) word() string {
	if r.kind() != pyWord {
		return ""
	}
	return r.tokens[r.at].text(r.src)
}

func (r *pyStatementReader) dotted() (string, bool) {
	first := r.word()
	if first == "" || pyKeyword[first] {
		return "", false
	}
	r.at++
	if r.kind() != '.' {
		return first, true
	}
	var name strings.Builder
	name.WriteString(first)
	for r.kind() == '.' {
		r.at++
		word := r.word()
		if word == "" || pyKeyword[word] {
			return "", false
		}
		name.WriteByte('.')
		name.WriteString(word)
		r.at++
	}
	return name.String(), true
}

func (r *pyStatementReader) statement() (pyImportStmt, bool) {
	stmt := pyImportStmt{at: r.at, line: r.tokens[r.at].line, from: r.word() == "from"}
	r.at++
	grouped := false
	if stmt.from {
		for r.kind() == '.' {
			stmt.level++
			r.at++
		}
		if stmt.level == 0 || r.word() != "import" {
			var ok bool
			stmt.module, ok = r.dotted()
			if !ok {
				return stmt, false
			}
		}
		if r.word() != "import" {
			return stmt, false
		}
		r.at++
		if r.kind() == '*' {
			stmt.names = []pyAlias{{name: "*"}}
			r.at++
			return stmt, r.end()
		}
		if r.kind() == '(' {
			grouped = true
			r.at++
		}
	}
	for {
		var a pyAlias
		if stmt.from {
			a.name = r.word()
			if a.name == "" || pyKeyword[a.name] {
				return stmt, false
			}
			r.at++
		} else {
			var ok bool
			a.name, ok = r.dotted()
			if !ok {
				return stmt, false
			}
		}
		if r.word() == "as" {
			r.at++
			a.as = r.word()
			if a.as == "" || pyKeyword[a.as] {
				return stmt, false
			}
			r.at++
		}
		stmt.names = append(stmt.names, a)
		if r.kind() != ',' {
			break
		}
		r.at++
		if grouped && r.kind() == ')' {
			break
		}
	}
	if grouped {
		if r.kind() != ')' {
			return stmt, false
		}
		r.at++
	}
	return stmt, r.end()
}

func (r *pyStatementReader) end() bool {
	return r.kind() == 0 || r.kind() == '\n' || r.kind() == ';'
}

var pyKeyword = pyNameSet("False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield")

func pyImportStatements(src string, tokens []pyToken) ([]pyImportStmt, string) {
	r := pyStatementReader{src: src, tokens: tokens}
	var out []pyImportStmt
	start := true
	for r.at < len(tokens) {
		token := tokens[r.at]
		if start && r.word() == "lazy" && r.at+1 < len(tokens) {
			next := tokens[r.at+1].text(src)
			if next == "from" || next == "import" {
				r.at++
			}
		}
		if start && (r.word() == "import" || r.word() == "from") {
			stmt, ok := r.statement()
			if !ok {
				return nil, "invalid Python import statement"
			}
			out = append(out, stmt)
			start = false
			continue
		}
		start = token.kind == '\n' || token.kind == ';' || token.kind == ':'
		if token.match != 0 {
			r.at = token.match
		}
		r.at++
	}
	return out, ""
}

func (stmt pyImportStmt) imported() (names []string, star bool) {
	for _, a := range stmt.names {
		if a.name == "*" {
			star = true
		} else {
			names = append(names, a.name)
		}
	}
	return
}

// pyParseImports validates the file before returning any import statements.
func pyParseImports(src string) ([]pyToken, []pyImportStmt, string) {
	tokens, why := pyLex(src)
	if why != "" {
		return nil, nil, why
	}
	statements, why := pyImportStatements(src, tokens)
	if why == "" {
		why = pyGrammarProblem(src, tokens)
	}
	return tokens, statements, why
}
