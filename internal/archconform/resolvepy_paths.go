package archconform

import (
	"path"
	"strconv"
	"strings"
)

type pyPathChange struct {
	dir     string
	line    int
	prepend bool
	opaque  bool
}

func (s *Snapshot) pyReadSphinx(files []string) error {
	s.py.sphinx = make(map[string][]pyPathChange, len(files))
	for start := 0; start < len(files); start += ReadChunk {
		chunk := files[start:min(start+ReadChunk, len(files))]
		texts, err := s.readSources(chunk)
		if err != nil {
			return err
		}
		for _, file := range chunk {
			if changes := s.pyLiteralPaths(file, texts[file], true); len(changes) > 0 {
				s.py.sphinx[path.Dir(file)] = changes
			}
		}
	}
	return nil
}

func (s *Snapshot) pySphinxPaths(file string, p *pyProject) ([]pyPathChange, bool) {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if changes := s.py.sphinx[dir]; len(changes) > 0 {
			return changes, file != path.Join(dir, "conf.py")
		}
		if dir == p.dir || dir == "." || len(s.py.sphinx) == 0 {
			return nil, false
		}
	}
}

func (s *Snapshot) pyLiteralPaths(file, text string, sphinx bool) []pyPathChange {
	if !pyHasPathCalls(text) {
		return nil
	}
	text, problem := pySourceText(file, text)
	if problem != nil {
		return nil
	}
	tokens, imports, why := pyParseImports(text)
	if why != "" {
		return nil
	}
	return s.pyScanLiteralPaths(file, text, tokens, imports, sphinx)
}

func pyHasPathCalls(text string) bool {
	return strings.Contains(text, "path") && (strings.Contains(text, "insert") || strings.Contains(text, "append"))
}

func (s *Snapshot) pyScanLiteralPaths(file, text string, tokens []pyToken, imports []pyImportStmt, sphinx bool) []pyPathChange {
	facts := pyScanModule(text, tokens, imports)
	if sphinx && len(facts.bindings["extensions"]) == 0 {
		return nil
	}
	p, _ := s.pyContext(file)
	bindings := map[string]string{}
	values := map[string]pyLiteralPath{}
	if len(facts.bindings["__file__"]) == 0 && len(facts.bindings["*"]) == 0 {
		values["__file__"] = pyLiteralPath{dir: file, anchored: true}
	}
	if len(facts.bindings["str"]) == 0 && len(facts.bindings["*"]) == 0 {
		bindings["str"] = "str"
	}
	var changes []pyPathChange
	for _, stmt := range facts.statements {
		if imp := stmt.imported; imp != nil {
			if imp.level == 0 {
				for _, alias := range imp.names {
					name := alias.binding()
					if name == "*" || len(facts.bindings[name]) != 1 || len(facts.bindings["*"]) != 0 {
						continue
					}
					if imp.from {
						bindings[name] = imp.module + "." + alias.name
					} else {
						first, _, _ := strings.Cut(alias.name, ".")
						if pyBuiltin[first] || pyStdlib[first] {
							bindings[name] = first
							if alias.as != "" {
								bindings[name] = alias.name
							}
						}
					}
				}
			}
			continue
		}
		if stmt.op == '=' && len(stmt.targets) > 0 {
			value := pyEvalPath(text, tokens, stmt.value, bindings, values, 0)
			for _, name := range stmt.targets {
				if len(facts.bindings[name]) == 1 {
					values[name] = value
				}
			}
			continue
		}
		fn, list, ok := pyCall(tokens, stmt.span)
		if !ok {
			continue
		}
		name := pyQualifiedName(text, tokens, fn, bindings)
		if name != "sys.path.insert" && name != "sys.path.append" {
			continue
		}
		change := pyPathChange{line: tokens[stmt.span.start].line, prepend: name == "sys.path.insert", opaque: true}
		args, ok := pyPositionalArgs(tokens, list)
		var arg pyArgument
		switch {
		case ok && name == "sys.path.insert" && len(args) == 2:
			index := args[0].unwrapped(tokens)
			if index.end-index.start == 1 && tokens[index.start].kind == pyNumber {
				if integer, err := strconv.ParseUint(tokens[index.start].text(text), 0, 64); err == nil {
					change.prepend = integer == 0
					arg = args[1]
				}
			}
		case ok && name == "sys.path.append" && len(args) == 1:
			arg = args[0]
		}
		if !arg.empty() {
			value := pyEvalPath(text, tokens, arg, bindings, values, 0)
			if sphinx && !value.anchored {
				value.dir = pyRepositoryPath(path.Dir(file), value.dir)
			}
			if value.pathObject {
				// The import machinery reads string entries from sys.path.
				continue
			}
			if (value.anchored || sphinx) && s.py.dirs[value.dir] && s.py.owners[value.dir] == p.dir {
				change.dir, change.opaque = value.dir, false
			} else if value.dir != "" && (value.anchored || sphinx) {
				// A literal outside the tracked Python directories contributes
				// no repository search path.
				continue
			}
		}
		changes = append(changes, change)
	}
	return changes
}

type pyLiteralPath struct {
	dir        string
	anchored   bool
	pathObject bool
}

func pyPositionalArgs(tokens []pyToken, list pyArgument) ([]pyArgument, bool) {
	var args []pyArgument
	for arg := range pyParts(tokens, list, ',') {
		if arg.empty() || tokens[arg.start].kind == '*' ||
			arg.end-arg.start > 1 && tokens[arg.start].kind == pyWord && tokens[arg.start+1].kind == '=' &&
				!pyEquals(tokens, arg.start+1, arg.end) {
			return nil, false
		}
		args = append(args, arg)
	}
	return args, true
}

func pyEvalPath(src string, tokens []pyToken, expr pyArgument, aliases map[string]string, values map[string]pyLiteralPath, depth int) pyLiteralPath {
	expr = expr.unwrapped(tokens)
	if expr.empty() || depth >= 32 {
		return pyLiteralPath{}
	}
	eval := func(e pyArgument) pyLiteralPath { return pyEvalPath(src, tokens, e, aliases, values, depth+1) }
	join := func(parent, child pyLiteralPath) pyLiteralPath {
		if parent.dir == "" || child.dir == "" || child.anchored || path.IsAbs(child.dir) {
			return pyLiteralPath{}
		}
		return pyLiteralPath{dir: path.Join(parent.dir, child.dir), anchored: parent.anchored}
	}
	if value, ok := pyArgumentString(src, tokens, expr); ok && !path.IsAbs(value) && !strings.ContainsAny(value, "\x00\\") {
		return pyLiteralPath{dir: path.Clean(value)}
	}
	if expr.end-expr.start == 1 {
		return values[pyWordAt(src, tokens, expr.start)]
	}
	if pyFindToken(tokens, expr, '/') < expr.end {
		if tokens[expr.end-1].kind == '/' {
			return pyLiteralPath{}
		}
		var current pyLiteralPath
		for part := range pyParts(tokens, expr, '/') {
			if part.empty() {
				return pyLiteralPath{}
			}
			if part.start == expr.start {
				current = eval(part)
			} else {
				if !current.pathObject {
					return pyLiteralPath{}
				}
				current = join(current, eval(part))
				current.pathObject = true
			}
			if current.dir == "" {
				break
			}
		}
		return current
	}
	if tokens[expr.end-2].kind == '.' && pyWordAt(src, tokens, expr.end-1) == "parent" {
		if base := eval(pyArgument{expr.start, expr.end - 2}); base.dir != "" && base.pathObject {
			base.dir = path.Dir(base.dir)
			return base
		}
	}
	fn, list, ok := pyCall(tokens, expr)
	if !ok {
		return pyLiteralPath{}
	}
	args, ok := pyPositionalArgs(tokens, list)
	if !ok {
		return pyLiteralPath{}
	}
	switch pyQualifiedName(src, tokens, fn, aliases) {
	case "os.path.join":
		if len(args) > 0 {
			current := eval(args[0])
			for _, arg := range args[1:] {
				current = join(current, eval(arg))
			}
			return current
		}
	case "os.path.dirname":
		if len(args) == 1 {
			if base := eval(args[0]); base.dir != "" {
				return pyLiteralPath{dir: path.Dir(base.dir), anchored: base.anchored}
			}
		}
	case "os.path.abspath", "os.path.realpath", "os.path.normpath", "os.fspath", "str":
		if len(args) == 1 {
			value := eval(args[0])
			value.pathObject = false
			return value
		}
	case "pathlib.Path":
		if len(args) == 1 {
			value := eval(args[0])
			value.pathObject = value.dir != ""
			return value
		}
	default:
		if len(args) == 0 && fn.end-fn.start > 2 && tokens[fn.end-2].kind == '.' {
			switch pyWordAt(src, tokens, fn.end-1) {
			case "resolve", "absolute", "as_posix":
				value := eval(pyArgument{fn.start, fn.end - 2})
				if value.pathObject {
					value.pathObject = tokens[fn.end-1].text(src) != "as_posix"
					return value
				}
			}
		}
	}
	return pyLiteralPath{}
}
