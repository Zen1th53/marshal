package archconform

import (
	"path"
	"strings"
)

type pyPackageExports struct {
	names      map[string]bool // possible bindings other than imports of the same child
	explicit   map[string]int  // unconditional value bindings in the initializer
	loaded     map[string]int  // first unconditional import that installs a child
	stars      []pyStarImport
	all        pyExportList
	getattr    bool // a missing attribute can be supplied by __getattr__
	opaque     bool // runtime code can change existing attributes
	pathOpaque bool // the initializer may alter the search path for children
}

type pyExportSource struct {
	level  int
	module string
}

type pyStarImport struct {
	source pyExportSource
	target string
	line   int
}

type pyExportList struct {
	set     bool
	opaque  bool
	names   []string
	sources []pyExportSource
	targets []string
}

// Index the initializers and any modules whose star exports they use.
func (s *Snapshot) pyReadPackageExports(initializers []string) error {
	s.py.exports = make(map[string]pyPackageExports, len(initializers))
	seen := make(map[string]bool, len(initializers))
	for _, file := range initializers {
		seen[file] = true
	}
	for start := 0; start < len(initializers); {
		end := min(start+ReadChunk, len(initializers))
		chunk := initializers[start:end]
		texts, err := s.readSources(chunk)
		if err != nil {
			return err
		}
		for _, file := range chunk {
			text, ok := texts[file]
			if !ok {
				continue
			}
			exports := s.pyInitializerExports(file, text)
			resolve := func(ref pyExportSource, line int) string {
				var module pyModule
				if ref.level == 0 {
					module = s.pyAbsolute(file, ref.module, nil, line)
				} else {
					module = s.pyRelative(file, ref.level, ref.module)
				}
				target := module.target
				if target != "" && !seen[target] && s.scope.Holds(target) {
					seen[target] = true
					initializers = append(initializers, target)
				}
				return target
			}
			for i := range exports.stars {
				star := &exports.stars[i]
				star.target = resolve(star.source, star.line)
			}
			for _, source := range exports.all.sources {
				exports.all.targets = append(exports.all.targets, resolve(source, 0))
			}
			s.py.exports[file] = exports
		}
		start = end
	}
	return nil
}

func (s *Snapshot) pyInitializerExports(file, text string) pyPackageExports {
	text, problem := pySourceText(file, text)
	if problem != nil {
		return pyPackageExports{opaque: true, pathOpaque: true}
	}
	tokens, statements, why := pyParseImports(text)
	if why != "" {
		return pyPackageExports{opaque: true, pathOpaque: true}
	}
	if len(tokens) == 0 {
		return pyPackageExports{}
	}
	var exports pyPackageExports
	dir := path.Dir(file)
	isInit := path.Base(file) == "__init__.py"
	pkg := strings.ReplaceAll(strings.TrimPrefix(dir, s.pyPackageRoot(file)+"/"), "/", ".")
	facts := pyScanModule(text, tokens, statements)
	selfImports := map[string]map[int]bool{}
	topImports := make(map[int]bool)
	for _, stmt := range facts.statements {
		if stmt.imported != nil {
			topImports[stmt.imported.at] = true
		}
	}
	addLoad := func(name string, line int) {
		if !isInit || !s.isFile[path.Join(dir, name)+".py"] && !s.py.dirs[path.Join(dir, name)] {
			return
		}
		if exports.loaded == nil {
			exports.loaded = map[string]int{}
		}
		if at := exports.loaded[name]; at == 0 || line < at {
			exports.loaded[name] = line
		}
	}
	for _, stmt := range statements {
		current := stmt.level == 1 && stmt.module == "" || stmt.level == 0 && stmt.module == pkg
		if stmt.from && stmt.names[0].name == "*" {
			exports.stars = append(exports.stars, pyStarImport{
				source: pyExportSource{stmt.level, stmt.module}, line: stmt.line,
			})
		}
		if !isInit {
			continue
		}
		unconditional := topImports[stmt.at]
		if stmt.from && current {
			for _, a := range stmt.names {
				if a.name == "*" {
					continue
				}
				if a.as == "" || a.as == a.name {
					if selfImports[a.name] == nil {
						selfImports[a.name] = map[int]bool{}
					}
					selfImports[a.name][stmt.at] = true
				}
				if unconditional {
					addLoad(a.name, stmt.line)
				}
			}
		} else if unconditional && stmt.from {
			module := stmt.module
			if stmt.level != 1 {
				module, _ = strings.CutPrefix(module, pkg+".")
				if module == stmt.module {
					continue
				}
			}
			name, _, _ := strings.Cut(module, ".")
			addLoad(name, stmt.line)
		} else if unconditional {
			for _, a := range stmt.names {
				if rest, ok := strings.CutPrefix(a.name, pkg+"."); ok {
					name, _, _ := strings.Cut(rest, ".")
					addLoad(name, stmt.line)
				}
			}
		}
	}
	for i, tok := range tokens {
		if tok.kind != pyWord {
			continue
		}
		switch tok.text(text) {
		case "exec":
			if i+1 < len(tokens) && tokens[i+1].kind == '(' && (i == 0 || tokens[i-1].kind != '.') {
				exports.opaque = true
			}
		case "globals":
			if i+3 < len(tokens) && tokens[i+1].kind == '(' && tokens[i+1].match == i+2 {
				if tokens[i+3].kind == '[' && pyPathMayChange(text, tokens, i+2) ||
					tokens[i+3].kind == '.' && i+4 < len(tokens) && pyGlobalMutation[tokens[i+4].text(text)] {
					exports.opaque = true
				}
			}
		case "__path__":
			exports.pathOpaque = exports.pathOpaque || pyPathMayChange(text, tokens, i)
		}
	}
	for name, writes := range facts.bindings {
		switch name {
		case "__getattr__":
			exports.getattr = true
		case "__path__":
			exports.pathOpaque = true
		case "*":
			continue
		}
		for _, write := range writes {
			if selfImports[name][write.at] {
				continue
			}
			if exports.names == nil {
				exports.names = map[string]bool{}
			}
			exports.names[name] = true
		}
		if isInit && len(writes) == 1 && writes[0].explicit && exports.names[name] {
			child := path.Join(dir, name)
			if s.isFile[child+".py"] || s.py.dirs[child] {
				if exports.explicit == nil {
					exports.explicit = map[string]int{}
				}
				exports.explicit[name] = tokens[writes[0].at].line
			}
		}
	}
	exports.all = pyReadExportList(text, tokens, facts)
	return exports
}

var pyGlobalMutation = pyNameSet("update setdefault clear pop popitem __setitem__ __delitem__")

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

func (s *Snapshot) pyBoundAttribute(importer, file, name string, line int, relative bool) bool {
	e := s.py.exports[file]
	at := e.explicit[name]
	if at == 0 || e.opaque || importer == file && at >= line {
		return false
	}
	// Other clients of an absolute fromlist could load the child and
	// overwrite the attribute. An initializer that already loaded it
	// before rebinding the name leaves the child cached.
	if !relative && (e.loaded[name] == 0 || e.loaded[name] >= at) {
		return false
	}
	for _, star := range e.stars {
		if star.line > at && (importer != file || star.line < line) && s.pyStarMayExport(star.target, name) {
			return false
		}
	}
	return true
}

func (s *Snapshot) pyMayShadowChild(importer, file, name string, line int) bool {
	e, read := s.py.exports[file]
	loaded := e.loaded[name] != 0 && (importer != file || e.loaded[name] < line)
	if !read || e.opaque || e.names[name] || e.getattr && !loaded {
		return true
	}
	for _, star := range e.stars {
		if (importer != file || star.line < line) && s.pyStarMayExport(star.target, name) {
			return true
		}
	}
	return false
}
