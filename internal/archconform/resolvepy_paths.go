package archconform

import (
	"path"
	"strings"

	"github.com/tamnd/gopapy/v2/parser2"
	"github.com/tamnd/gopapy/v2/symbols2"
)

type pyPathChange struct {
	dir     string
	line    int
	prepend bool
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
	if !strings.Contains(text, "path") || !strings.Contains(text, ".insert") && !strings.Contains(text, ".append") {
		return nil
	}
	module, err := parser2.ParseFile("", pyNormalizedText(text))
	if err != nil {
		return nil
	}
	symbols := symbols2.Build(module).Root.Symbols
	if sphinx && symbols["extensions"] == nil {
		return nil
	}
	p, _ := s.pyContext(file)
	bindings := map[string]string{}
	values := map[string]pyLiteralPath{}
	unique := func(name string) bool { return symbols[name] != nil && len(symbols[name].BindSites) == 1 }
	if binding := symbols["__file__"]; binding == nil || !binding.Has(symbols2.FlagBound) {
		values["__file__"] = pyLiteralPath{file, true}
	}
	if binding := symbols["str"]; binding == nil || !binding.Has(symbols2.FlagBound) {
		bindings["str"] = "str"
	}
	var changes []pyPathChange
	for _, statement := range module.Body {
		switch stmt := statement.(type) {
		case *parser2.Import:
			for _, alias := range stmt.Names {
				name, _, _ := strings.Cut(alias.Name, ".")
				module := name
				if alias.Asname != "" {
					name, module = alias.Asname, alias.Name
				}
				first, _, _ := strings.Cut(module, ".")
				if unique(name) && (pyBuiltin[first] || pyStdlib[first]) {
					bindings[name] = module
				}
			}
		case *parser2.ImportFrom:
			if stmt.Level != 0 {
				continue
			}
			for _, alias := range stmt.Names {
				name := pySetupBindingName(alias)
				if unique(name) {
					bindings[name] = stmt.Module + "." + alias.Name
				}
			}
		case *parser2.Assign:
			value := pyEvalPath(stmt.Value, bindings, values, 0)
			for _, target := range stmt.Targets {
				if name, ok := target.(*parser2.Name); ok && unique(name.Id) {
					values[name.Id] = value
				}
			}
		case *parser2.ExprStmt:
			call, ok := stmt.Value.(*parser2.Call)
			if !ok || len(call.Keywords) != 0 {
				continue
			}
			fn := pyQualifiedPathName(call.Func, bindings)
			var arg parser2.Expr
			var prepend bool
			switch {
			case fn == "sys.path.insert" && len(call.Args) == 2:
				index, ok := call.Args[0].(*parser2.Constant)
				if !ok || index.Kind != "int" {
					continue
				}
				prepend = index.Value == int64(0) || index.Value == 0
				arg = call.Args[1]
			case fn == "sys.path.append" && len(call.Args) == 1:
				arg = call.Args[0]
			default:
				continue
			}
			value := pyEvalPath(arg, bindings, values, 0)
			dir := value.dir
			if sphinx && !value.anchored {
				dir = pyRepositoryPath(path.Dir(file), dir)
			}
			if (value.anchored || sphinx) && s.py.dirs[dir] && s.py.owners[dir] == p.dir {
				changes = append(changes, pyPathChange{dir, stmt.P.Line, prepend})
			}
		}
	}
	return changes
}

func pyNormalizedText(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

func pyQualifiedPathName(expr parser2.Expr, aliases map[string]string) string {
	var attrs []string
	for {
		switch e := expr.(type) {
		case *parser2.Attribute:
			attrs = append(attrs, e.Attr)
			expr = e.Value
		case *parser2.Name:
			name := aliases[e.Id]
			if name == "" {
				return ""
			}
			for i := len(attrs) - 1; i >= 0; i-- {
				name += "." + attrs[i]
			}
			return name
		default:
			return ""
		}
	}
}

type pyLiteralPath struct {
	dir      string
	anchored bool
}

func pyEvalPath(expr parser2.Expr, aliases map[string]string, values map[string]pyLiteralPath, depth int) pyLiteralPath {
	if depth >= 32 {
		return pyLiteralPath{}
	}
	eval := func(e parser2.Expr) pyLiteralPath { return pyEvalPath(e, aliases, values, depth+1) }
	join := func(parent, child pyLiteralPath) pyLiteralPath {
		if parent.dir == "" || child.dir == "" || child.anchored || path.IsAbs(child.dir) {
			return pyLiteralPath{}
		}
		return pyLiteralPath{path.Join(parent.dir, child.dir), parent.anchored}
	}
	switch e := expr.(type) {
	case *parser2.Constant:
		if value, ok := pySetupString(e); ok && !path.IsAbs(value) {
			return pyLiteralPath{path.Clean(value), false}
		}
	case *parser2.Name:
		return values[e.Id]
	case *parser2.BinOp:
		if e.Op == "Div" {
			return join(eval(e.Left), eval(e.Right))
		}
	case *parser2.Attribute:
		if e.Attr == "parent" {
			if base := eval(e.Value); base.dir != "" {
				return pyLiteralPath{path.Dir(base.dir), base.anchored}
			}
		}
	case *parser2.Call:
		if len(e.Keywords) != 0 {
			break
		}
		switch pyQualifiedPathName(e.Func, aliases) {
		case "os.path.join":
			if len(e.Args) > 0 {
				current := eval(e.Args[0])
				for _, arg := range e.Args[1:] {
					current = join(current, eval(arg))
				}
				return current
			}
		case "os.path.dirname":
			if len(e.Args) == 1 {
				if base := eval(e.Args[0]); base.dir != "" {
					return pyLiteralPath{path.Dir(base.dir), base.anchored}
				}
			}
		case "os.path.abspath", "os.path.realpath", "os.path.normpath", "os.fspath", "pathlib.Path", "str":
			if len(e.Args) == 1 {
				return eval(e.Args[0])
			}
		default:
			if method, ok := e.Func.(*parser2.Attribute); ok && len(e.Args) == 0 &&
				(method.Attr == "resolve" || method.Attr == "absolute" || method.Attr == "as_posix") {
				return eval(method.Value)
			}
		}
	}
	return pyLiteralPath{}
}
