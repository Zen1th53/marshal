package archconform

import (
	"path"
	"strings"

	"github.com/tamnd/gopapy/v2/parser2"
	"github.com/tamnd/gopapy/v2/symbols2"
)

type pyPackageExports struct {
	names      map[string]bool
	opaque     bool // a star import or runtime manipulation can supply a name
	pathOpaque bool // the initializer may alter the search path for children
}

// A regular package's initializer can supply an attribute before Python's
// fromlist handling attempts to import a same-named child. Index the
// possible conflicts once per snapshot for both forms of fromlist.
func (s *Snapshot) pyReadPackageExports(initializers []string) error {
	s.py.exports = make(map[string]pyPackageExports, len(initializers))
	for start := 0; start < len(initializers); start += ReadChunk {
		chunk := initializers[start:min(start+ReadChunk, len(initializers))]
		texts, err := s.readSources(chunk)
		if err != nil {
			return err
		}
		for _, file := range chunk {
			if text, ok := texts[file]; ok {
				s.py.exports[file] = s.pyInitializerExports(path.Dir(file), text)
			}
		}
	}
	return nil
}

func (s *Snapshot) pyInitializerExports(dir, text string) pyPackageExports {
	tokens, why := pyLex(text)
	if why != "" {
		return pyPackageExports{opaque: true, pathOpaque: true}
	}
	if len(tokens) == 0 {
		return pyPackageExports{}
	}
	statements, invalidImport := pyImportStatements(text, tokens)
	if invalidImport != "" {
		return pyPackageExports{opaque: true, pathOpaque: true}
	}
	var exports pyPackageExports
	for _, stmt := range statements {
		if stmt.from && stmt.names[0].name == "*" {
			exports.opaque = true
		}
	}
	// The symbol table distinguishes module bindings from local names in
	// functions and classes. A fallback keeps unsupported syntax undecided.
	module, err := parser2.ParseFile("", strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
	if err != nil {
		exports.opaque = true
		for i, tok := range tokens {
			if tok.kind == pyWord && tok.text(text) == "__path__" && pyPathMayChange(text, tokens, i) {
				exports.pathOpaque = true
			}
		}
		return exports
	}
	root := symbols2.Build(module).Root
	selfImports := map[string]map[parser2.Pos]bool{}
	for _, stmt := range module.Body {
		from, ok := stmt.(*parser2.ImportFrom)
		if !ok || from.Level != 1 || from.Module != "" {
			continue
		}
		for _, a := range from.Names {
			if a.Asname != "" && a.Asname != a.Name {
				continue
			}
			if selfImports[a.Name] == nil {
				selfImports[a.Name] = map[parser2.Pos]bool{}
			}
			selfImports[a.Name][from.P] = true
		}
	}
	scopes := []*symbols2.Scope{root}
	for len(scopes) > 0 {
		scope := scopes[len(scopes)-1]
		scopes = append(scopes[:len(scopes)-1], scope.Children...)
		for name, binding := range scope.Symbols {
			if !binding.Has(symbols2.FlagBound) || scope != root && !binding.Has(symbols2.FlagGlobal) {
				continue
			}
			switch name {
			case "__getattr__":
				exports.opaque = true
			case "__path__":
				exports.pathOpaque = true
			}
			child := path.Join(dir, name)
			if !s.isFile[child+".py"] && !s.py.dirs[child] {
				continue
			}
			for _, at := range binding.BindSites {
				if scope != root || !selfImports[name][at] {
					if exports.names == nil {
						exports.names = map[string]bool{}
					}
					exports.names[name] = true
					break
				}
			}
		}
	}
	for i, tok := range tokens {
		if tok.kind != pyWord {
			continue
		}
		switch tok.text(text) {
		case "exec", "globals":
			if i+1 < len(tokens) && tokens[i+1].kind == '(' && (i == 0 || tokens[i-1].kind != '.') {
				exports.opaque = true
			}
		case "__path__":
			exports.pathOpaque = exports.pathOpaque || pyPathMayChange(text, tokens, i)
		}
	}
	return exports
}

func pyPathMayChange(text string, tokens []pyToken, at int) bool {
	if at+1 == len(tokens) {
		return false
	}
	next := at + 1
	switch tokens[next].kind {
	case '.':
		return true
	case ',', ')':
		return at == 0 || tokens[at-1].kind != '.'
	case '[':
		if at > 0 && tokens[at-1].text(text) == "del" {
			return true
		}
		next = tokens[next].match + 1
	}
	return next < len(tokens) && strings.ContainsRune("=:+-*/&|^", rune(tokens[next].kind))
}

func (s *Snapshot) pyMayExport(file, name string) bool {
	exports, read := s.py.exports[file]
	first, _, _ := strings.Cut(name, ".")
	return !read || exports.opaque || exports.names[first]
}
