package archconform

import (
	"path"
	"slices"
	"strings"

	"github.com/tamnd/gopapy/v2/parser2"
	"github.com/tamnd/gopapy/v2/symbols2"
)

// A literal __all__ can still be read when the symbol parser does not
// understand unrelated syntax elsewhere in the module.
func pyLiteralExportList(text string, tokens []pyToken, suites []int) pyExportList {
	var list pyExportList
	for i, tok := range tokens {
		if tok.kind != pyWord || tok.text(text) != "__all__" {
			continue
		}
		if list.set || suites[i] != 0 || tok.nested || i+2 >= len(tokens) || tokens[i+1].kind != '=' {
			return pyExportList{set: true, opaque: true}
		}
		start := i + 2
		end := tokens[start].match + 1
		if end <= start || end < len(tokens) && tokens[end].kind != '\n' && tokens[end].kind != ';' {
			return pyExportList{set: true, opaque: true}
		}
		names, ok := pyArgumentFromlist(text, tokens, pyArgument{start, end})
		list = pyExportList{set: true, opaque: !ok, names: names}
	}
	return list
}

func pyReadExportList(module *parser2.Module, scope *symbols2.Scope) pyExportList {
	if binding := scope.Symbols["__all__"]; binding == nil || !binding.Has(symbols2.FlagBound) {
		return pyExportList{}
	}
	refs := map[string]pyExportSource{}
	result := pyExportList{set: true}
	writes := 0
	for _, stmt := range module.Body {
		switch n := stmt.(type) {
		case *parser2.ImportFrom:
			for _, a := range n.Names {
				if a.Name != "__all__" {
					continue
				}
				name := pySetupBindingName(a)
				ref := pyExportSource{n.Level, n.Module}
				if binding := scope.Symbols[name]; binding != nil && len(binding.BindSites) == 1 {
					refs[name] = ref
				}
				if name == "__all__" {
					result = pyExportList{set: true, sources: []pyExportSource{ref}}
					writes++
				}
			}
		case *parser2.Assign:
			for _, target := range n.Targets {
				if name, ok := target.(*parser2.Name); ok && name.Id == "__all__" {
					result = pyExportList{set: true}
					result.opaque = !pyExportListValue(n.Value, refs, &result, 0)
					writes++
				}
			}
		case *parser2.AugAssign:
			if name, ok := n.Target.(*parser2.Name); ok && name.Id == "__all__" {
				result.opaque = result.opaque || n.Op != "Add" || !pyExportListValue(n.Value, refs, &result, 0)
				writes++
			}
		case *parser2.ExprStmt:
			if call, ok := n.Value.(*parser2.Call); ok {
				if attr, ok := call.Func.(*parser2.Attribute); ok {
					if name, ok := attr.Value.(*parser2.Name); ok && name.Id == "__all__" {
						result.opaque = true
					}
				}
			}
		}
	}
	result.opaque = result.opaque || writes == 0 || len(scope.Symbols["__all__"].BindSites) != writes
	return result
}

func pyExportListValue(expr parser2.Expr, refs map[string]pyExportSource, list *pyExportList, depth int) bool {
	if depth >= 32 {
		return false
	}
	var entries []parser2.Expr
	switch e := expr.(type) {
	case *parser2.List:
		entries = e.Elts
	case *parser2.Tuple:
		entries = e.Elts
	case *parser2.BinOp:
		return e.Op == "Add" && pyExportListValue(e.Left, refs, list, depth+1) && pyExportListValue(e.Right, refs, list, depth+1)
	case *parser2.Name:
		ref, ok := refs[e.Id]
		if ok {
			list.sources = append(list.sources, ref)
		}
		return ok
	default:
		return false
	}
	for _, entry := range entries {
		name, ok := pySetupString(entry)
		if !ok {
			return false
		}
		list.names = append(list.names, name)
	}
	return true
}

func (s *Snapshot) pyStarMayExport(file, name string, depth int, requireAll bool) bool {
	e, read := s.py.exports[file]
	if !read || e.opaque || depth >= 32 {
		return true
	}
	if e.all.set {
		if e.all.opaque {
			// A computed export list still cannot obtain a missing ordinary
			// module attribute unless the module has dynamic exports.
			if e.fallback || e.getattr || e.names[name] || e.loaded[name] != 0 ||
				path.Base(file) == "__init__.py" && (s.py.dirs[path.Join(path.Dir(file), name)] || s.isFile[path.Join(path.Dir(file), name)+".py"]) {
				return true
			}
			for _, star := range e.stars {
				if s.pyStarMayExport(star.target, name, depth+1, false) {
					return true
				}
			}
			return false
		}
		if slices.Contains(e.all.names, name) {
			return true
		}
		for _, source := range e.all.targets {
			if s.pyStarMayExport(source, name, depth+1, true) {
				return true
			}
		}
		return false
	}
	if requireAll || e.fallback {
		return true
	}
	if strings.HasPrefix(name, "_") {
		return false
	}
	if e.names[name] || e.loaded[name] != 0 {
		return true
	}
	for _, star := range e.stars {
		if s.pyStarMayExport(star.target, name, depth+1, false) {
			return true
		}
	}
	return false
}
