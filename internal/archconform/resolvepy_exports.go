package archconform

import (
	"path"
	"strings"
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
	statements, invalidImport := pyImportStatements(text, tokens)
	if why != "" || invalidImport != "" {
		return pyPackageExports{opaque: true}
	}
	var exports pyPackageExports
	for _, stmt := range statements {
		if stmt.from && stmt.names[0].name == "*" {
			exports.opaque = true
		}
	}
	for _, tok := range tokens {
		if tok.kind != pyWord {
			continue
		}
		name := tok.text(text)
		switch name {
		case "__getattr__", "__dict__", "exec", "globals", "setattr":
			exports.opaque = true
		case "__path__":
			exports.pathOpaque = true
		}
		child := path.Join(dir, name)
		if s.isFile[child+".py"] || s.py.dirs[child] {
			if exports.names == nil {
				exports.names = map[string]bool{}
			}
			exports.names[name] = true
		}
	}
	return exports
}

func (s *Snapshot) pyMayExport(file, name string) bool {
	exports, read := s.py.exports[file]
	first, _, _ := strings.Cut(name, ".")
	return !read || exports.opaque || exports.names[first]
}
